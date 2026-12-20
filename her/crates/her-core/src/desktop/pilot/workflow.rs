//! The provider selects actions. Only the host can advance a form's state.
use super::*;
use realtime::{Action, Agent};

#[derive(Clone, Copy, PartialEq)]
enum Phase {
    Ready,
    Filled,
    Clicked,
    Confirmed,
}

impl Phase {
    fn allows(self, action: &Action) -> bool {
        match action {
            Action::Batch(_) | Action::Fill(_) => self == Self::Ready,
            Action::Click => self == Self::Filled,
            Action::Finish => self == Self::Confirmed,
            Action::Observe | Action::Handoff => true,
        }
    }
}

impl Frame {
    fn unchanged(&self, other: &Self) -> bool {
        self.labels == other.labels
            && self.title == other.title
            && self.refs.iter().all(|(alias, node)| {
                other
                    .refs
                    .get(alias)
                    .is_some_and(|n| n.native_id == node.native_id)
            })
    }

    fn observation(&self, form: &Form, state: &str) -> Value {
        json!({"state":state,"goal":form.goal,"button_label":form.button,"frame_id":self.id,"controls":self.labels})
    }
}

impl Task<'_> {
    pub(super) async fn drive(
        mut self,
        resident: &Resident,
        agent: &mut Agent<'_>,
    ) -> Result<(String, Value, Option<String>), ToolError> {
        let start = Instant::now();
        let inspect = async {
            // An explicit target is checked by snapshot() on every read. Listing
            // windows is only necessary when we must choose one.
            if self.args.window_id.is_none() {
                let found = parse_windows(
                    &call(
                        self.ctx,
                        self.server,
                        "desktop_list_windows",
                        json!({"app":self.app}),
                    )
                    .await?,
                );
                self.window = pick_window(&found, None, true, self.app)?.id.clone();
            }
            let frame = Frame::new(&self.snapshot().await?, self.args, resident)?;
            Ok::<_, ToolError>((frame, start.elapsed()))
        };
        let prepare = async {
            agent.prepare().await?;
            Ok(start.elapsed())
        };
        let ((mut frame, inspect_time), connect_time) = tokio::try_join!(inspect, prepare)?;
        let mut timing =
            json!({"inspect":inspect_time.as_millis(),"connect":connect_time.as_millis()});
        let mut phase = Phase::Ready;
        let mut field = String::new();
        let mut feedback = frame.observation(self.args, "ready");
        let mut report = String::new();
        let mut finished = false;
        let mut number = None;
        let local = handle(self.ctx)?
            .settings
            .pilot
            .as_ref()
            .is_some_and(resident_enabled);
        let mut model_ms = 0;
        let mut act_ms = 0;
        let key = (
            self.app.to_string(),
            self.window.clone(),
            self.args.button.clone(),
            self.args.value.clone(),
        );
        if resident.writes.lock().contains(&key) {
            return Err(ToolError::Failed(
                "Pilot already attempted this write. Inspect the window.".into(),
            ));
        }
        for _ in 0..8 {
            blocked_by_sensitive(self.ctx)?;
            let sent = Instant::now();
            let result = agent.next(feedback.clone()).await;
            model_ms += sent.elapsed().as_millis();
            let action = match result {
                Ok(a) => a,
                Err(_) if !report.is_empty() => break,
                Err(e) => return Err(e),
            };
            if !phase.allows(&action) {
                if matches!(phase, Phase::Clicked | Phase::Confirmed) {
                    break;
                }
                feedback["error"] = json!("Invalid action for this state. Inspect or handoff.");
                continue;
            }
            let started = Instant::now();
            match action {
                Action::Finish => {
                    finished = true;
                    break;
                }
                Action::Handoff => break,
                Action::Observe if phase == Phase::Ready => {
                    frame = Frame::new(&self.snapshot().await?, self.args, resident)?;
                    feedback = frame.observation(self.args, "ready");
                    continue;
                }
                Action::Observe if phase == Phase::Filled => {
                    let current = Frame::new(&self.snapshot().await?, self.args, resident)?;
                    if !frame.unchanged(&current) {
                        return Err(ToolError::Failed(
                            "Pilot controls changed after fill. No click.".into(),
                        ));
                    }
                    self.readback(&current.refs[&field].ref_id).await?;
                    feedback = current.observation(self.args, "filled");
                    continue;
                }
                Action::Observe => {}
                Action::Batch(ref proposal) | Action::Fill(ref proposal) => {
                    // A rejected proposal never touches the desktop. Feed back the latest refs.
                    if frame.targets(proposal, self.args).is_err() {
                        if let Some(event) = agent.trace.last_mut() {
                            event["rejected"] = json!(if frame.id == proposal.frame_id {
                                "unknown_control"
                            } else {
                                "stale_frame"
                            });
                        }
                        frame = Frame::new(&self.snapshot().await?, self.args, resident)?;
                        feedback = frame.observation(self.args, "ready");
                        feedback["error"] = json!("Select refs from this new frame.");
                        continue;
                    }
                    self.review("set_value").await?;
                    let current = Frame::new(&self.snapshot().await?, self.args, resident)?;
                    if !frame.unchanged(&current) {
                        return Err(ToolError::Failed("Pilot controls changed.".into()));
                    }
                    field = proposal.field.clone();
                    let filling = Instant::now();
                    self.fill(&current.refs[&field].ref_id).await?;
                    timing["fill"] = json!(filling.elapsed().as_millis());
                    if matches!(action, Action::Fill(_)) {
                        let filled = Frame::new(&self.snapshot().await?, self.args, resident)?;
                        if !frame.unchanged(&filled) {
                            return Err(ToolError::Failed(
                                "Pilot controls changed after fill. No click.".into(),
                            ));
                        }
                        self.readback(&filled.refs[&field].ref_id).await?;
                        phase = Phase::Filled;
                        feedback = filled.observation(self.args, "filled");
                        act_ms += started.elapsed().as_millis();
                        continue;
                    }
                    timing["click"] = json!(
                        self.commit(resident, &frame, &field, &key)
                            .await?
                            .as_millis()
                    );
                    phase = Phase::Clicked;
                }
                Action::Click => {
                    timing["click"] = json!(
                        self.commit(resident, &frame, &field, &key)
                            .await?
                            .as_millis()
                    );
                    phase = Phase::Clicked;
                }
            }
            act_ms += started.elapsed().as_millis();
            let clicked = Instant::now();
            let deadline = clicked + Duration::from_millis(DEFAULT_EXPECT_TIMEOUT_MS);
            loop {
                let data = self.snapshot().await?;
                let text = her_desktop::render_snapshot(&data);
                resident.observe(&text);
                if data["complete"] == false
                    || her_desktop::index_snapshot(&data).has_password_input
                {
                    return Err(ToolError::Failed(
                        "Sensitive or incomplete result after click. Do not repeat.".into(),
                    ));
                }
                let evidence = if local {
                    confirmation_text(&data["tree"], &self.args.expect)
                } else {
                    None
                };
                let confirmed = if local {
                    evidence.is_some()
                } else {
                    self.args.confirmed(&text)
                };
                if confirmed || Instant::now() >= deadline {
                    timing["confirm"] = json!(clicked.elapsed().as_millis());
                    if confirmed {
                        phase = Phase::Confirmed;
                    }
                    let status = if confirmed {
                        "Confirmation visible. Verify the result in the returned observation."
                    } else {
                        "Click sent but unconfirmed. Do not repeat."
                    };
                    report = format!(
                        "{status}\n{}",
                        her_desktop::wrap_app_content(self.app, &text)
                    );
                    if local && confirmed {
                        number = evidence.and_then(confirmation_number);
                        finished = true;
                    }
                    // Do not disclose the entry, expected receipt or full post-click tree.
                    feedback = json!({"state":"clicked","frame_id":data["snapshot_id"],"readback_matched":true,"confirmed":confirmed});
                    break;
                }
                tokio::time::sleep(EXPECT_POLL_INTERVAL).await;
            }
            if local {
                break;
            }
        }
        if !finished {
            report.push_str("\nPilot handed back control. Inspect before continuing. Do not repeat any attempted action.");
        }
        timing["proposal"] = json!(model_ms);
        timing["act"] = json!(act_ms);
        Ok((
            report,
            json!({"app":self.app,"window_id":self.window,"clicked":matches!(phase,Phase::Clicked|Phase::Confirmed),"confirmed":phase==Phase::Confirmed,"finished":finished,"timing_ms":timing}),
            number,
        ))
    }

    async fn fill(&self, field: &str) -> Result<(), ToolError> {
        let fill = call(
            self.ctx,
            self.server,
            "desktop_set_value",
            json!({"ref_id":field,"value":self.args.value}),
        )
        .await?;
        if fill.is_null() {
            self.review("type").await?;
            call(
                self.ctx,
                self.server,
                "desktop_type",
                json!({"ref_id":field,"text":self.args.value}),
            )
            .await?;
        }
        Ok(())
    }

    async fn readback(&self, field: &str) -> Result<(), ToolError> {
        let got = call(
            self.ctx,
            self.server,
            "desktop_get",
            json!({"ref_id":field,"property":"value"}),
        )
        .await?;
        if got.get("value").unwrap_or(&got).as_str() != Some(&self.args.value) {
            return Err(ToolError::Failed(
                "Field readback mismatch. No click.".into(),
            ));
        }
        Ok(())
    }

    async fn commit(
        &self,
        resident: &Resident,
        frame: &Frame,
        field: &str,
        key: &(String, String, String, String),
    ) -> Result<Duration, ToolError> {
        self.review("click").await?;
        let filled = Frame::new(&self.snapshot().await?, self.args, resident)?;
        if !frame.unchanged(&filled) {
            return Err(ToolError::Failed(
                "Pilot controls changed after fill. No click.".into(),
            ));
        }
        self.readback(&filled.refs[field].ref_id).await?;
        if !resident.writes.lock().insert(key.clone()) {
            return Err(ToolError::Failed(
                "Pilot already attempted this write.".into(),
            ));
        }
        let clicking = Instant::now();
        // The button was just resolved and read back. Limit the driver's
        // actionability wait for this short-lived ref. Receipt verification
        // below has its own budget and an uncertain click is never retried.
        let mut args = json!({"ref_id":filled.refs["b1"].ref_id});
        if handle(self.ctx)?
            .settings
            .pilot
            .as_ref()
            .is_some_and(|p| p.focused)
        {
            args["timeout_ms"] = json!(1200);
        }
        call(self.ctx, self.server, "desktop_click", args).await?;
        Ok(clicking.elapsed())
    }
}

// Only accept one complete, labelled decimal identifier from a non-editable
// confirmation node. Frame::new rejected that label before the click.
fn confirmation_text<'a>(tree: &'a Value, label: &str) -> Option<&'a str> {
    let mut stack = vec![tree];
    let mut result = None;
    while let Some(node) = stack.pop() {
        if let Some(children) = node["children"].as_array() {
            stack.extend(children);
        }
        if !matches!(
            node["role"].as_str(),
            Some("statictext" | "status" | "alert")
        ) {
            continue;
        }
        let text = node["value"]
            .as_str()
            .filter(|s| !s.is_empty())
            .or_else(|| node["name"].as_str())
            .unwrap_or_default()
            .trim();
        let Some(value) = text.strip_prefix(label.trim()) else {
            continue;
        };
        if label.trim().ends_with(char::is_alphanumeric) && value.starts_with(char::is_alphanumeric)
        {
            continue;
        }
        if result.replace(value).is_some() {
            return None;
        }
    }
    result
}

fn confirmation_number(suffix: &str) -> Option<String> {
    let value = suffix.trim_start_matches([' ', ':', '#']);
    (!value.is_empty() && value.len() <= 32 && value.bytes().all(|b| b.is_ascii_digit()))
        .then(|| value.to_owned())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_one_read_only_confirmation_can_supply_digits() {
        let node = json!({"role":"statictext","value":"Reference: 007"});
        assert_eq!(
            confirmation_text(&node, "Reference")
                .and_then(confirmation_number)
                .as_deref(),
            Some("007")
        );
        assert!(confirmation_text(&node, "Ref").is_none());
        assert!(confirmation_text(&json!({"children":[node,node]}), "Reference").is_none());
        assert!(
            confirmation_text(
                &json!({"role":"textfield","value":"Reference: 007"}),
                "Reference"
            )
            .is_none()
        );
        for input in ["", "7 8", "-3", "4.2", "3 and more"] {
            assert!(confirmation_number(input).is_none());
        }
    }

    #[test]
    fn feedback_cannot_skip_readback_or_repeat_an_action() {
        let batch = Action::Batch(Proposal {
            frame_id: "x".into(),
            field: "f1".into(),
            button: "b1".into(),
        });
        assert!(Phase::Ready.allows(&batch));
        assert!(!Phase::Ready.allows(&Action::Click));
        assert!(!Phase::Filled.allows(&batch));
        assert!(Phase::Filled.allows(&Action::Click));
        for phase in [Phase::Clicked, Phase::Confirmed] {
            assert!(!phase.allows(&batch));
            assert!(!phase.allows(&Action::Click));
            assert!(phase.allows(&Action::Observe));
            assert!(phase.allows(&Action::Handoff));
        }
        assert!(!Phase::Clicked.allows(&Action::Finish));
        assert!(Phase::Confirmed.allows(&Action::Finish));
    }
}

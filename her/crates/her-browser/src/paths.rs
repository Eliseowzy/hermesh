//! Site observations and explicitly named, parameterized browser tasks. Custom names are matched by origin-scoped fingerprints. Never store page strings, field values or refs.
use crate::BrowserError;
use crate::experience::{exact_origin, read_sites, update_sites};
use crate::session::Action;
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use std::io;
use std::path::Path;

const FILE: &str = "navigation-paths.json";

#[derive(Clone, Copy, PartialEq, Eq, PartialOrd, Ord, Debug, Deserialize, Serialize)]
enum Control {
    Menu,
    More,
    Tools,
    Settings,
    Preferences,
    Advanced,
    Reports,
    Analytics,
    Orders,
    Filter,
    Sort,
    Columns,
    Options,
    Details,
    Preview,
    Export,
    Download,
    Print,
    Search,
    Next,
    Custom(Fingerprint),
}

impl Control {
    fn alias(role: &str, name: &str) -> Option<Self> {
        if !matches!(role, "button" | "menuitem" | "link" | "tab") {
            return None;
        }
        Some(match name.trim().to_ascii_lowercase().as_str() {
            "menu" | "菜单" => Self::Menu,
            "more" | "more actions" | "更多" | "更多操作" => Self::More,
            "tools" | "工具" => Self::Tools,
            "settings" | "设置" => Self::Settings,
            "preferences" | "偏好设置" => Self::Preferences,
            "advanced" | "高级" => Self::Advanced,
            "reports" | "报表" | "报告" => Self::Reports,
            "analytics" | "分析" => Self::Analytics,
            "orders" | "订单" | "订单管理" => Self::Orders,
            "filter" | "filters" | "筛选" => Self::Filter,
            "sort" | "排序" => Self::Sort,
            "columns" | "列设置" => Self::Columns,
            "options" | "选项" => Self::Options,
            "details" | "详情" => Self::Details,
            "preview" | "预览" => Self::Preview,
            "export" | "导出" => Self::Export,
            "download" | "下载" => Self::Download,
            "print" | "打印" => Self::Print,
            "search" | "搜索" => Self::Search,
            "next" | "下一步" | "下一页" => Self::Next,
            _ => return None,
        })
    }
}

type Fingerprint = [u8; 16];

fn fingerprint(bytes: &[u8]) -> Fingerprint {
    let digest = ring::digest::digest(&ring::digest::SHA256, bytes);
    let mut id = [0; 16];
    id.copy_from_slice(&digest.as_ref()[..16]);
    id
}

impl Control {
    fn identify(origin: &str, item: &crate::snapshot::Item) -> Option<Self> {
        let prop = |key: &str| item.props.iter().find(|(k, _)| k == key).map(|(_, v)| v.as_str());
        if prop("disabled").is_some() {
            return None;
        }
        let name = if item.name.trim().is_empty() {
            prop("icon")?
        } else {
            &item.name
        };
        let row = prop("in").unwrap_or_default();
        if row.is_empty()
            && let Some(alias) = Self::alias(&item.role, name)
        {
            return Some(alias);
        }
        let name = name.split_whitespace().collect::<Vec<_>>().join(" ").to_lowercase();
        if name.is_empty() {
            return None;
        }
        let key = serde_json::to_vec(&(origin, &item.role, name, row)).ok()?;
        Some(Self::Custom(fingerprint(&key)))
    }

    fn label(self) -> String {
        match self {
            Self::Custom(id) => format!("#{:02x}{:02x}{:02x}", id[0], id[1], id[2]),
            _ => format!("{self:?}"),
        }
    }
}

// A bound on one continuous observation, independent of the number of saved routes.
const MAX_STEPS: usize = 64;
const MAX_ROUTES: usize = 32;

#[derive(Clone, Copy, Debug, PartialEq, Eq, Deserialize, Serialize)]
enum Operation {
    Click,
    DoubleClick,
    Hover,
    Type,
    Enter,
    Fill,
    Select,
    Check,
    Uncheck,
}

#[derive(Clone, Copy, PartialEq, Eq, Deserialize, Serialize)]
struct Step {
    target: Control,
    action: Operation,
    // Only the shape of the available controls, independent of order, refs and values.
    page: Option<Fingerprint>,
    // Hints tolerate equivalent controls. Execution additionally binds the URL, roles and states.
    #[serde(default)]
    guard: Option<Fingerprint>,
}

impl Step {
    fn label(self) -> String {
        if self.action == Operation::Click && !matches!(self.target, Control::Custom(_)) {
            self.target.label()
        } else {
            format!("{:?} {}", self.action, self.target.label())
        }
    }

    fn matches(&self, actual: &Step) -> bool {
        self.target == actual.target && self.action == actual.action && (self.page.is_none() || self.page == actual.page)
    }
}

#[derive(Deserialize, Serialize, Default)]
pub struct Site {
    pub enabled: bool,
    #[serde(default)]
    generation: u64,
    routes: Vec<Route>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    tasks: BTreeMap<String, Task>,
}

#[derive(Serialize, Deserialize)]
struct Route {
    #[serde(flatten)]
    path: PathSteps,
    result: Option<Control>,
    confirmations: u32,
    misses: u8,
}

// Keep old files readable. The next confirmed run upgrades the matching pair.
#[derive(Deserialize, Serialize)]
#[serde(untagged)]
enum PathSteps {
    Sequence { steps: Vec<Step> },
    Legacy { start: Control, next: Control },
}

impl Route {
    fn steps(&self) -> std::borrow::Cow<'_, [Step]> {
        match &self.path {
            PathSteps::Sequence { steps } => steps.as_slice().into(),
            PathSteps::Legacy { start, next } => [*start, *next]
                .map(|target| Step {
                    target,
                    action: Operation::Click,
                    page: None,
                    guard: None,
                })
                .to_vec()
                .into(),
        }
    }

    fn starts_with(&self, prefix: &[Step]) -> bool {
        let steps = self.steps();
        steps.len() >= prefix.len() && steps.iter().zip(prefix).all(|(a, b)| a.matches(b))
    }

    fn description(&self) -> String {
        self.steps()
            .iter()
            .map(|step| step.label())
            .chain(self.result.map(Control::label))
            .collect::<Vec<_>>()
            .join(" → ")
    }
}

impl Site {
    pub fn descriptions(&self) -> Vec<String> {
        self.routes
            .iter()
            .map(|r| format!("{} (×{})", r.description(), r.confirmations))
            .chain(self.tasks.iter().map(|(name, task)| task.description(name)))
            .collect()
    }
}

pub fn list(root: &Path) -> io::Result<BTreeMap<String, Site>> {
    read_sites(root, FILE)
}

pub fn set(root: &Path, site: &str, enabled: Option<bool>) -> io::Result<()> {
    let origin = exact_origin(site)?;
    // Pausing or forgetting invalidates in-flight observations even if learning
    // is enabled again before the next action report.
    let mut nonce = [0; 8];
    if enabled == Some(true) {
        use ring::rand::{SecureRandom, SystemRandom};
        SystemRandom::new()
            .fill(&mut nonce)
            .map_err(|_| io::Error::other("Cannot create a learning session"))?;
    }
    update_sites::<Site>(root, FILE, |sites| match enabled {
        Some(true) => {
            let site = sites.entry(origin).or_default();
            if !site.enabled {
                site.generation = u64::from_le_bytes(nonce);
            }
            site.enabled = true;
        }
        Some(false) => {
            if let Some(site) = sites.get_mut(&origin) {
                site.enabled = false;
            }
        }
        None => {
            sites.remove(&origin);
        }
    })
}

pub fn clear(root: &Path) -> io::Result<()> {
    update_sites::<Site>(root, FILE, BTreeMap::clear)
}

// Duplicate controls with no distinguishing context stay ambiguous.
#[derive(Default)]
pub(crate) struct Controls {
    origin: String,
    loader: String,
    visible: BTreeMap<Control, Option<(i64, String)>>,
    page: Fingerprint,
    guard: Fingerprint,
    site: Site,
    history: Vec<Step>,
}

impl Controls {
    pub fn new(root: &Path, origin: String, loader: String) -> Option<Self> {
        let site = list(root).ok()?.remove(&origin).filter(|s| s.enabled)?;
        Some(Self {
            origin,
            loader,
            site,
            ..Self::default()
        })
    }

    pub fn bind(&mut self, url: &str, items: &[crate::snapshot::Item]) {
        let shape: Vec<_> = items
            .iter()
            .filter(|i| i.interactive || matches!(i.role.as_str(), "heading" | "dialog" | "alert" | "alertdialog"))
            .map(|i| {
                (
                    &i.role,
                    &i.name,
                    i.props.iter().filter(|(k, _)| k != "selected").collect::<Vec<_>>(),
                )
            })
            .collect();
        self.guard = fingerprint(&serde_json::to_vec(&(url, shape)).expect("page shape serializes"));
    }

    pub fn add(&mut self, item: &crate::snapshot::Item, reference: &str) {
        if let (Some(key), Some(id)) = (Control::identify(&self.origin, item), item.backend) {
            self.visible
                .entry(key)
                .and_modify(|v| *v = None)
                .or_insert_with(|| Some((id, reference.to_owned())));
        }
    }

    pub fn replace(&mut self, mut fresh: Self) {
        if fresh.site.enabled {
            let keys: Vec<_> = fresh.visible.iter().map(|(k, v)| (k, v.is_some())).collect();
            fresh.page = fingerprint(&serde_json::to_vec(&keys).expect("control keys serialize"));
            if self.loader == fresh.loader
                && self.origin == fresh.origin
                && self.page == fresh.page
                && self.guard == fresh.guard
                && self.site.generation == fresh.site.generation
            {
                fresh.history = std::mem::take(&mut self.history);
            }
        }
        *self = fresh;
    }

    pub fn begin(self, loader: &str, backend: i64, action: &Action) -> Option<Transition> {
        if self.loader != loader || !self.site.enabled {
            return None;
        }
        let action = match action {
            Action::Click => Operation::Click,
            Action::DoubleClick => Operation::DoubleClick,
            Action::Hover => Operation::Hover,
            Action::Type(_) => Operation::Type,
            Action::Press(key) if key == "Enter" => Operation::Enter,
            Action::Fill(_) => Operation::Fill,
            Action::Select(_) => Operation::Select,
            Action::Check(true) => Operation::Check,
            Action::Check(false) => Operation::Uncheck,
            _ => return None,
        };
        let target = self
            .visible
            .iter()
            .find_map(|(key, value)| value.as_ref().filter(|(id, _)| *id == backend).map(|_| *key))?;
        let step = Step {
            target,
            action,
            page: Some(self.page),
            guard: Some(self.guard),
        };
        Some(Transition { before: self, step })
    }

    pub fn hint(&self, origin: &str) -> Option<String> {
        if !self.site.enabled || self.origin != origin {
            return None;
        }
        let mut notes = Vec::new();
        if self.history.is_empty() {
            notes.push("Site learning is on. Use individual browser_act calls to learn a new workflow.".into());
            for (name, task) in &self.site.tasks {
                if valid_name(name)
                    && task.parameters.iter().all(|s| valid_name(s))
                    && task.steps.first().is_some_and(|step| self.matches_step(step))
                {
                    notes.push(format!(
                        "Saved task available via browser_act replay: {}. Use only for matching user intent.",
                        task.description(name)
                    ));
                }
            }
        } else if self.history.len() >= 2 {
            let slots = self.history.iter().filter(|s| s.action.needs_input()).count();
            notes.push(format!("Observed {} steps ({slots} inputs). After verifying the task succeeded, use browser_act remember for a reusable workflow.", self.history.len()));
        }
        if let Some(hint) = self.next_hint() {
            notes.push(hint);
        }
        (!notes.is_empty()).then(|| notes.join("\n"))
    }

    fn next_hint(&self) -> Option<String> {
        let index = self.history.len();
        let mut matches = self.site.routes.iter().filter_map(|r| {
            if !r.starts_with(&self.history) {
                return None;
            }
            let steps = r.steps();
            let step = *steps.get(index)?;
            if step.page.is_some_and(|p| p != self.page) {
                return None;
            }
            if index == 0 && step.page.is_none() && steps.iter().skip(1).any(|s| self.visible.contains_key(&s.target)) {
                return None;
            }
            let (_, reference) = self.visible.get(&step.target)?.as_ref()?;
            Some((r, step, reference))
        });
        let (route, step, reference) = matches.next()?;
        let mut shared = false;
        for (_, alternative, _) in matches {
            if step.action != alternative.action || step.target != alternative.target {
                return None;
            }
            shared = true;
        }
        let description = if shared { step.label() } else { route.description() };
        Some(format!(
            "Previously observed on this site: {description}. Step {}: {:?}. Current matching ref: {reference}. Use only if relevant.",
            index + 1,
            step.action
        ))
    }
}

#[derive(Clone, PartialEq, Eq, Deserialize, Serialize)]
struct Task {
    steps: Vec<Step>,
    parameters: Vec<String>,
    end: Fingerprint,
}

fn valid_name(name: &str) -> bool {
    (1..=48).contains(&name.len())
        && name
            .split('-')
            .all(|part| !part.is_empty() && part.bytes().all(|b| b.is_ascii_lowercase()))
}

impl Operation {
    fn needs_input(self) -> bool {
        matches!(self, Self::Fill | Self::Type | Self::Select)
    }
}

impl Task {
    fn description(&self, name: &str) -> String {
        let mut params = self.parameters.iter();
        let steps = self
            .steps
            .iter()
            .map(|step| {
                if step.action.needs_input() {
                    format!("{:?}({})", step.action, params.next().map_or("?", String::as_str))
                } else {
                    step.label()
                }
            })
            .collect::<Vec<_>>();
        format!("{name}: {}", steps.join(" → "))
    }
}

/// An immutable plan for one invocation. Values only live in the bound actions.
pub struct Replay {
    origin: String,
    generation: u64,
    name: String,
    task: Task,
    actions: Vec<Action>,
}

impl Replay {
    pub fn actions(&self) -> &[Action] {
        &self.actions
    }

    fn current(&self, controls: &Controls) -> bool {
        controls.origin == self.origin
            && controls.site.enabled
            && controls.site.generation == self.generation
            && controls.site.tasks.get(&self.name) == Some(&self.task)
    }

    pub(crate) fn target(&self, controls: &Controls, index: usize) -> Result<String, BrowserError> {
        let step = self
            .task
            .steps
            .get(index)
            .ok_or_else(|| BrowserError::failed("Invalid task step."))?;
        if !self.current(controls) || !controls.matches_step(step) || controls.history != self.task.steps[..index] {
            return Err(BrowserError::failed(
                "Task, page or target changed. No further action was sent.",
            ));
        }
        Ok(controls.visible[&step.target]
            .as_ref()
            .expect("matched unique control")
            .1
            .clone())
    }

    pub(crate) fn observed(&self, controls: &Controls, index: usize) -> bool {
        self.current(controls)
            && controls.history == self.task.steps[..=index]
            && self
                .task
                .steps
                .get(index + 1)
                .map_or(controls.guard == self.task.end, |step| controls.matches_step(step))
    }
}

impl Controls {
    fn matches_step(&self, step: &Step) -> bool {
        step.guard == Some(self.guard)
            && step.page == Some(self.page)
            && self.visible.get(&step.target).is_some_and(Option::is_some)
    }

    pub(crate) fn remember(
        &mut self,
        root: &Path,
        name: &str,
        count: usize,
        parameters: Vec<String>,
    ) -> Result<(), BrowserError> {
        if !self.site.enabled || !(2..=MAX_STEPS).contains(&count) || count != self.history.len() {
            return Err(BrowserError::failed(
                "Need an enabled site and the exact observed step count for one complete task.",
            ));
        }
        if !valid_name(name)
            || parameters
                .iter()
                .enumerate()
                .any(|(i, p)| !valid_name(p) || parameters[..i].contains(p))
            || parameters.len() != self.history.iter().filter(|s| s.action.needs_input()).count()
        {
            return Err(BrowserError::failed(
                "Use short lowercase task and unique parameter names, one per fill, type or select.",
            ));
        }
        let task = Task {
            steps: self.history.clone(),
            parameters,
            end: self.guard,
        };
        let mut saved = false;
        update_sites::<Site>(root, FILE, |sites| {
            if let Some(site) = sites.get_mut(&self.origin)
                && site.enabled
                && site.generation == self.site.generation
                && (site.tasks.len() < MAX_ROUTES || site.tasks.contains_key(name))
                && site.tasks.get(name).is_none_or(|existing| existing == &task)
            {
                site.tasks.insert(name.to_owned(), task);
                saved = true;
            }
        })
        .map_err(|_| BrowserError::failed("Could not save the task."))?;
        if !saved {
            return Err(BrowserError::failed(
                "Site settings changed, task name already used, or task limit reached.",
            ));
        }
        self.history.clear();
        Ok(())
    }

    pub(crate) fn plan(&self, name: &str, mut inputs: BTreeMap<String, Vec<String>>) -> Result<Replay, BrowserError> {
        let task = self
            .site
            .tasks
            .get(name)
            .filter(|task| {
                self.site.enabled
                    && valid_name(name)
                    && (2..=MAX_STEPS).contains(&task.steps.len())
                    && self.history.is_empty()
                    && self.matches_step(&task.steps[0])
            })
            .ok_or_else(|| BrowserError::failed("No matching task at this starting page. Inspect the current page."))?;
        let invalid =
            || BrowserError::failed("Provide exactly the named task inputs, one string per fill/type or one or more per select.");
        let mut params = task.parameters.iter();
        let mut actions = Vec::with_capacity(task.steps.len());
        for step in &task.steps {
            actions.push(match step.action {
                Operation::Click => Action::Click,
                Operation::DoubleClick => Action::DoubleClick,
                Operation::Hover => Action::Hover,
                Operation::Check => Action::Check(true),
                Operation::Uncheck => Action::Check(false),
                Operation::Enter => Action::Press("Enter".into()),
                op => {
                    let mut values = inputs.remove(params.next().ok_or_else(invalid)?).ok_or_else(invalid)?;
                    match op {
                        Operation::Select if !values.is_empty() => Action::Select(values),
                        Operation::Fill if values.len() == 1 => Action::Fill(values.remove(0)),
                        Operation::Type if values.len() == 1 && !values[0].is_empty() => Action::Type(values.remove(0)),
                        _ => return Err(invalid()),
                    }
                }
            });
        }
        if !inputs.is_empty() || params.next().is_some() {
            return Err(invalid());
        }
        Ok(Replay {
            origin: self.origin.clone(),
            generation: self.site.generation,
            name: name.into(),
            task: task.clone(),
            actions,
        })
    }
}

pub(crate) struct Transition {
    before: Controls,
    step: Step,
}

impl Transition {
    pub fn finish(self, after: &mut Controls, confirmed: bool, replay: bool) -> Option<Update> {
        let mut before = self.before;
        if !after.site.enabled || before.origin != after.origin || before.site.generation != after.site.generation {
            return None;
        }
        let changed = confirmed || before.loader != after.loader || before.page != after.page;
        if !changed && self.step.action == Operation::Hover {
            after.history = before.history;
            return None;
        }
        if before.history.len() >= MAX_STEPS {
            before.history.clear();
        }
        before.history.push(self.step);
        // Never learn from an automatic run, including a partial or divergent path.
        if replay {
            if changed {
                after.history = before.history;
            }
            return None;
        }
        let mut added = after
            .visible
            .iter()
            .filter(|(k, v)| v.is_some() && !before.visible.contains_key(k));
        let result = added.next().map(|(key, _)| *key).filter(|_| added.next().is_none());
        let mut update = Update {
            origin: after.origin.clone(),
            generation: after.site.generation,
            steps: before.history,
            result,
            changed,
            missing: Vec::new(),
        };
        if changed {
            after.history.clone_from(&update.steps);
        }
        let mut prefix = false;
        for route in &after.site.routes {
            if !route.starts_with(&update.steps) {
                continue;
            }
            prefix |= route.steps().len() > update.steps.len();
            let expected = route.steps().get(update.steps.len()).map(|s| s.target).or(route.result);
            if let Some(target) = expected
                && !after.visible.get(&target).is_some_and(Option::is_some)
            {
                update.missing.push(target);
            }
        }
        // The common replay path is read-only until the last step.
        (update.steps.len() >= 2 && changed && !prefix || !update.missing.is_empty()).then_some(update)
    }
}

pub(crate) struct Update {
    origin: String,
    generation: u64,
    steps: Vec<Step>,
    result: Option<Control>,
    changed: bool,
    missing: Vec<Control>,
}

impl Update {
    pub fn save(self, root: &Path) -> io::Result<()> {
        update_sites::<Site>(root, FILE, |sites| {
            let Some(site) = sites
                .get_mut(&self.origin)
                .filter(|s| s.enabled && s.generation == self.generation)
            else {
                return;
            };
            let n = self.steps.len();
            for route in &mut site.routes {
                if route.starts_with(&self.steps) {
                    let expected = route.steps().get(n).map(|s| s.target).or(route.result);
                    if expected.is_some_and(|k| self.missing.contains(&k)) {
                        route.misses = route.misses.saturating_add(1);
                    }
                }
            }
            site.routes.retain(|r| r.misses < 2);
            if !self.changed || n < 2 {
                return;
            }
            // A replay of a known prefix must neither create a shorter route nor inflate its count.
            if site.routes.iter().any(|r| r.steps().len() > n && r.starts_with(&self.steps)) {
                return;
            }
            let mut confirmations = 1;
            site.routes.retain(|r| {
                let steps = r.steps();
                if steps.len() > n || !steps.iter().zip(&self.steps).all(|(a, b)| a.matches(b)) {
                    return true;
                }
                if steps.len() == n {
                    if r.result != self.result {
                        return true;
                    }
                    confirmations = r.confirmations.saturating_add(1);
                }
                false
            });
            if site.routes.len() >= MAX_ROUTES {
                site.routes.remove(0);
            }
            site.routes.push(Route {
                path: PathSteps::Sequence { steps: self.steps },
                result: self.result,
                confirmations,
                misses: 0,
            });
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const ORIGIN: &str = "https://studio.example";

    fn click(target: Control) -> Step {
        Step {
            target,
            action: Operation::Click,
            page: Some([1; 16]),
            guard: None,
        }
    }

    fn update(generation: u64) -> Update {
        Update {
            origin: ORIGIN.into(),
            generation,
            steps: vec![click(Control::Menu), click(Control::Reports)],
            result: Some(Control::Preview),
            changed: true,
            missing: Vec::new(),
        }
    }

    #[test]
    fn resuming_or_readding_cannot_commit_an_old_transition() {
        let temp = tempfile::tempdir().unwrap();
        let root = temp.path();
        set(root, ORIGIN, Some(true)).unwrap();
        for mode in [Some(false), None] {
            let pending = update(list(root).unwrap()[ORIGIN].generation);
            set(root, ORIGIN, mode).unwrap();
            set(root, ORIGIN, Some(true)).unwrap();
            pending.save(root).unwrap();
            assert!(list(root).unwrap()[ORIGIN].routes.is_empty());
        }
    }

    #[test]
    fn unnamed_paths_cannot_run_and_bound_tasks_require_every_input_before_dispatch() {
        let temp = tempfile::tempdir().unwrap();
        let root = temp.path();
        set(root, ORIGIN, Some(true)).unwrap();
        let mut controls = Controls::new(root, ORIGIN.into(), "loader".into()).unwrap();
        let mut step = click(Control::Search);
        step.guard = Some(controls.guard);
        step.page = Some(controls.page);
        step.action = Operation::Type;
        controls.visible.insert(Control::Search, Some((1, "e1".into())));
        controls.history = vec![step, step];
        assert!(controls.remember(root, "private value", 2, vec!["first".into(), "last".into()]).is_err());
        controls.remember(root, "search", 2, vec!["first".into(), "last".into()]).unwrap();
        assert!(controls.plan("search", BTreeMap::new()).is_err());
        controls.site = list(root).unwrap().remove(ORIGIN).unwrap();
        let mut values = BTreeMap::from([("last".into(), vec!["B".into()])]);
        assert!(controls.plan("search", values.clone()).is_err());
        values.insert("first".into(), vec!["A".into()]);
        let plan = controls.plan("search", values.clone()).unwrap();
        assert_eq!(plan.actions(), [Action::Type("A".into()), Action::Type("B".into())]);
        values.insert("extra".into(), vec!["C".into()]);
        assert!(controls.plan("search", values).is_err());
        assert!(plan.target(&controls, 1).is_err());
        assert_eq!(plan.target(&controls, 0).unwrap(), "e1");
        controls.visible.insert(Control::Search, None);
        assert!(plan.target(&controls, 0).is_err());
        controls.visible.insert(Control::Search, Some((2, "e2".into())));
        controls.bind("https://studio.example/other", &[]);
        assert!(plan.target(&controls, 0).is_err());
    }

    #[test]
    fn legacy_pair_is_upgraded_and_can_be_extended() {
        let temp = tempfile::tempdir().unwrap();
        let root = temp.path();
        let site = serde_json::json!({"enabled":true,"routes":[{"start":"Menu","next":"Reports","result":"Preview","confirmations":2,"misses":0}]});
        std::fs::write(root.join(FILE), serde_json::json!({(ORIGIN):site}).to_string()).unwrap();
        update(0).save(root).unwrap();
        assert_eq!(list(root).unwrap()[ORIGIN].descriptions(), ["Menu → Reports → Preview (×3)"]);
        let mut longer = update(0);
        longer.steps.push(click(Control::Preview));
        longer.result = Some(Control::Print);
        longer.save(root).unwrap();
        assert_eq!(
            list(root).unwrap()[ORIGIN].descriptions(),
            ["Menu → Reports → Preview → Print (×1)"]
        );
    }
}

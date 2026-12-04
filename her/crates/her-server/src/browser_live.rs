//! On-demand interactive Live View for headless built-in browser tabs on remote Linux servers:
//! `browser/live_start` starts CDP `Page.startScreencast` and streams `browser/live_frame`
//! notifications to the caller's connection; `browser/live_input` forwards mouse, wheel, and
//! keyboard events; `browser/live_stop` (or connection close) stops streaming and releases the
//! observation isolation lock.

use her_browser::session::LiveInput;
use her_protocol::api::BrowserLiveFrame;
use her_protocol::api::BrowserLiveInputEvent;
use her_protocol::api::BrowserLiveInputParams;
use her_protocol::api::BrowserLiveStartParams;
use her_protocol::api::BrowserLiveStartResult;
use her_protocol::api::BrowserLiveStopParams;
use her_protocol::api::method;
use her_rpc::RpcError;
use std::sync::Arc;
use tokio::task::JoinHandle;

use crate::conn::ConnHandle;
use crate::conn::ConnId;
use crate::server::Server;

pub(crate) struct ActiveLiveView {
    pub(crate) session_id: String,
    pub(crate) tab: String,
    pub(crate) browser: Arc<her_browser::BrowserSession>,
    pub(crate) pump: JoinHandle<()>,
}

impl Server {
    pub(crate) async fn browser_live_start(
        &self,
        conn: &ConnHandle,
        p: BrowserLiveStartParams,
    ) -> Result<BrowserLiveStartResult, RpcError> {
        // Stop any existing Live View on this connection first.
        self.stop_live_view_for_conn(conn.id).await;

        let browser = her_core::live_builtin_browser(&p.session_id, p.tab.as_deref())
            .ok_or_else(|| RpcError::invalid_request("no active built-in browser tab for this session"))?;
        let max_width = p.max_width.unwrap_or(1280);
        let max_height = p.max_height.unwrap_or(800);
        let quality = p.quality.unwrap_or(70);

        let (tab, url, title, mut rx) = browser
            .start_live_view(p.tab.as_deref(), max_width, max_height, quality)
            .await
            .map_err(|e| RpcError::internal(e.to_string()))?;

        let conn_clone = conn.clone();
        let session_id = p.session_id.clone();
        let tab_clone = tab.clone();
        let pump = tokio::spawn(async move {
            while let Some(frame) = rx.recv().await {
                if conn_clone.queue.is_closed() {
                    break;
                }
                let payload = BrowserLiveFrame {
                    session_id: session_id.clone(),
                    tab: tab_clone.clone(),
                    data: frame.data,
                    width: frame.width,
                    height: frame.height,
                    url: frame.url,
                    title: frame.title,
                };
                conn_clone.send(her_rpc::notification(method::BROWSER_LIVE_FRAME, &payload));
            }
        });

        self.0.browser_live.lock().insert(
            conn.id,
            ActiveLiveView {
                session_id: p.session_id,
                tab: tab.clone(),
                browser,
                pump,
            },
        );
        Ok(BrowserLiveStartResult { tab, url, title })
    }

    pub(crate) async fn browser_live_stop(&self, conn_id: ConnId, p: BrowserLiveStopParams) -> Result<(), RpcError> {
        let active = {
            let mut map = self.0.browser_live.lock();
            if map.get(&conn_id).is_some_and(|a| a.session_id == p.session_id) {
                map.remove(&conn_id)
            } else {
                None
            }
        };
        if let Some(active) = active {
            active.pump.abort();
            active.browser.stop_live_view(Some(&active.tab)).await;
        } else if let Some(browser) = her_core::live_builtin_browser(&p.session_id, p.tab.as_deref()) {
            browser.stop_live_view(p.tab.as_deref()).await;
        }
        Ok(())
    }

    pub(crate) async fn browser_live_input(&self, conn_id: ConnId, p: BrowserLiveInputParams) -> Result<(), RpcError> {
        let (browser, tab) = {
            let map = self.0.browser_live.lock();
            if let Some(active) = map.get(&conn_id)
                && active.session_id == p.session_id
            {
                (active.browser.clone(), p.tab.clone().unwrap_or_else(|| active.tab.clone()))
            } else {
                drop(map);
                let browser = her_core::live_builtin_browser(&p.session_id, p.tab.as_deref())
                    .ok_or_else(|| RpcError::invalid_request("no active Live View for this session"))?;
                let tab = p
                    .tab
                    .clone()
                    .or_else(|| browser.current_tab_id())
                    .ok_or_else(|| RpcError::invalid_request("no active browser tab"))?;
                (browser, tab)
            }
        };
        let event = match p.event {
            BrowserLiveInputEvent::MouseDown { x, y, button, click_count } => {
                LiveInput::MouseDown { x, y, button, click_count }
            }
            BrowserLiveInputEvent::MouseUp { x, y, button, click_count } => {
                LiveInput::MouseUp { x, y, button, click_count }
            }
            BrowserLiveInputEvent::MouseMove { x, y } => LiveInput::MouseMove { x, y },
            BrowserLiveInputEvent::Wheel { x, y, delta_x, delta_y } => LiveInput::Wheel { x, y, delta_x, delta_y },
            BrowserLiveInputEvent::KeyDown { key, code, text, modifiers } => {
                LiveInput::KeyDown { key, code, text, modifiers }
            }
            BrowserLiveInputEvent::KeyUp { key, code, modifiers } => LiveInput::KeyUp { key, code, modifiers },
            BrowserLiveInputEvent::InsertText { text } => LiveInput::InsertText { text },
        };
        browser
            .dispatch_live_input(Some(&tab), event)
            .await
            .map_err(|e| RpcError::internal(e.to_string()))
    }

    pub(crate) async fn stop_live_view_for_conn(&self, conn_id: ConnId) {
        let active = self.0.browser_live.lock().remove(&conn_id);
        if let Some(active) = active {
            active.pump.abort();
            active.browser.stop_live_view(Some(&active.tab)).await;
        }
    }

    pub(crate) fn forget_browser_live(&self, conn_id: ConnId) {
        let active = self.0.browser_live.lock().remove(&conn_id);
        if let Some(active) = active {
            active.pump.abort();
            tokio::spawn(async move {
                active.browser.stop_live_view(Some(&active.tab)).await;
            });
        }
    }
}

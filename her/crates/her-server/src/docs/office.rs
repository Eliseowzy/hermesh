//! Session-scoped replicas share the agent's existing WordStore and DeckStore.
//! No remote call takes a deck ID, alternate save destination or force flag.
use std::path::Path;
use std::sync::Arc;

use base64::{Engine as _, engine::general_purpose::STANDARD as B64};
use her_docs::deck::{DeckEntry, DeckInfo};
use her_protocol::doc::{
    OfficeOpenParams, OfficeOpened, OfficeReviewParams, OfficeStatus, OfficeSyncParams,
    OfficeSynced, OfficeTarget, OfficeUndoParams,
};
use her_protocol::docx::DocxReviewAction;
use her_rpc::RpcError;

use crate::decks::{decode, rpc_error};
use crate::server::Server;

const FORMATS: &[&str] = &["docx", "pptx"];

fn word(path: &Path) -> bool {
    path.extension()
        .is_some_and(|e| e.eq_ignore_ascii_case("docx"))
}

fn status(info: DeckInfo) -> OfficeStatus {
    OfficeStatus {
        revision: info.revision,
        dirty: info.dirty,
        conflict: info.conflict,
    }
}

fn writable(path: &Path) -> Result<(), RpcError> {
    if std::fs::metadata(path)
        .map_err(RpcError::invalid_params)?
        .permissions()
        .readonly()
    {
        return Err(RpcError::invalid_params("read-only document"));
    }
    Ok(())
}

impl Server {
    pub(crate) async fn office_history(&self, target: OfficeTarget) -> Result<her_protocol::doc::OfficeHistory, RpcError> {
        let entry = self.office_entry(&target).await?;
        self.0.decks.history(&entry).await.map_err(rpc_error)
    }

    pub(crate) async fn office_page(&self, p: her_protocol::doc::OfficePageParams) -> Result<her_protocol::doc::OfficePage, RpcError> {
        let path = self.scoped_file(&p.session_id, &p.path, FORMATS).await?;
        if p.page == 0 {
            return Err(RpcError::invalid_params("pages start at 1"));
        }
        let opened = if word(&path) {
            self.0.words.open(&path, &p.session_id, false).await
        } else {
            self.0.decks.open(&path, &p.session_id, false).await
        }.map_err(rpc_error)?;
        if opened.entry.path != path {
            return Err(RpcError::invalid_params("document path changed"));
        }
        // Both formats share the same isolated deck worker.
        self.0.decks.page(&opened.entry, p.page).await.map_err(rpc_error)
    }

    pub(crate) async fn office_open(&self, p: OfficeOpenParams) -> Result<OfficeOpened, RpcError> {
        let path = self.scoped_file(&p.session_id, &p.path, FORMATS).await?;
        writable(&path)?;
        let opened = if word(&path) {
            self.0.words.open(&path, &p.session_id, true).await
        } else {
            self.0.decks.open(&path, &p.session_id, true).await
        }
        .map_err(rpc_error)?;
        let entry = opened.entry;
        if entry.path != path || !entry.writable {
            return Err(RpcError::invalid_params("document unavailable for editing"));
        }
        let source = tokio::fs::read(entry.source())
            .await
            .map_err(|e| RpcError::internal(e.to_string()))?;
        let state = opened
            .state
            .ok_or_else(|| RpcError::internal("missing replica state"))?;
        Ok(OfficeOpened {
            epoch: entry.epoch(),
            engine: if word(&path) { her_word::ENGINE } else { her_docs::deck::ENGINE }.into(),
            source: B64.encode(source),
            state: B64.encode(state),
            status: status(entry.info()),
        })
    }

    async fn office_entry(&self, p: &OfficeTarget) -> Result<Arc<DeckEntry>, RpcError> {
        let path = self.scoped_file(&p.session_id, &p.path, FORMATS).await?;
        writable(&path)?;
        let entry = if word(&path) {
            self.0.words.by_path(&path)
        } else {
            self.0.decks.by_path(&path)
        };
        entry
            .filter(|e| {
                e.path == path && e.writable && e.held_by(&p.session_id) && e.epoch() == p.epoch
            })
            .ok_or_else(|| RpcError::invalid_params("reopen the document before editing"))
    }

    pub(crate) async fn office_sync(&self, p: OfficeSyncParams) -> Result<OfficeSynced, RpcError> {
        let entry = self.office_entry(&p.target).await?;
        let before = entry.info();
        if p.update.is_none() && Some(before.revision) == p.known_revision {
            return Ok(OfficeSynced {
                status: status(before),
                update: None,
            });
        }
        let update = p
            .update
            .as_deref()
            .map(|u| decode("update", u))
            .transpose()?
            .unwrap_or_default();
        let sv = decode("state_vector", &p.state_vector)?;
        let session = Some(p.target.session_id.as_str());
        let (revision, missing) = if word(&entry.path) {
            self.0
                .words
                .sync(&entry.deck_id, session, &update, Some(&sv))
                .await
        } else {
            self.0
                .decks
                .sync(&entry.deck_id, session, &update, Some(&sv))
                .await
        }
        .map_err(rpc_error)?;
        let mut current = status(entry.info());
        current.revision = revision;
        Ok(OfficeSynced {
            status: current,
            update: missing.map(|u| B64.encode(u)),
        })
    }

    pub(crate) async fn office_save(&self, p: OfficeTarget) -> Result<OfficeStatus, RpcError> {
        let entry = self.office_entry(&p).await?;
        let saved = if word(&entry.path) {
            self.0.words.save(&entry.deck_id, None, false).await
        } else {
            self.0.decks.save(&entry.deck_id, None, false).await
        }
        .map_err(rpc_error)?;
        Ok(status(saved))
    }

    pub(crate) async fn office_undo(&self, p: OfficeUndoParams) -> Result<OfficeStatus, RpcError> {
        let entry = self.office_entry(&p.target).await?;
        if word(&entry.path) {
            self.0.words.undo(&entry.deck_id, p.edit).await
        } else {
            self.0.decks.undo(&entry.deck_id, p.edit).await
        }
        .map_err(rpc_error)?;
        Ok(status(entry.info()))
    }

    pub(crate) async fn office_review(
        &self,
        p: OfficeReviewParams,
    ) -> Result<OfficeStatus, RpcError> {
        let entry = self.office_entry(&p.target).await?;
        if !word(&entry.path) || p.ids.is_empty() {
            return Err(RpcError::invalid_params(
                "select tracked changes in a Word document",
            ));
        }
        let action = match p.action {
            DocxReviewAction::Accept => her_word::ReviewAction::Accept,
            DocxReviewAction::Reject => her_word::ReviewAction::Reject,
        };
        self.0
            .words
            .review(&entry.deck_id, action, Some(p.ids), None)
            .await
            .map_err(rpc_error)?;
        Ok(status(entry.info()))
    }
}

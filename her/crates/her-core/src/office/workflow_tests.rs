use super::*;
use her_docs::{
    deck::{DeckLauncher, DeckStore},
    word::WordStore,
};
use std::sync::Arc;

struct Offline;
impl her_docs::word::DocxSerializer for Offline {
    fn serialize<'a>(
        &'a self,
        _: &'a Path,
        _: &'a Path,
        _: &'a Path,
        _: &'a Path,
    ) -> std::pin::Pin<Box<dyn std::future::Future<Output = Result<u64, String>> + Send + 'a>> {
        Box::pin(async { Err("no desktop".into()) })
    }
}

struct Case {
    dir: tempfile::TempDir,
    state: Arc<her_tools::SessionState>,
}
impl Case {
    fn new() -> Self {
        let dir = tempfile::tempdir().unwrap();
        let state = Arc::new(her_tools::SessionState::default());
        let decks = Arc::new(DeckStore::new(
            dir.path().join("decks"),
            DeckLauncher::Thread,
        ));
        state.insert(Arc::new(crate::word::WordsHandle {
            store: Arc::new(WordStore::new(
                dir.path().join("words"),
                &decks,
                Arc::new(Offline),
            )),
            session: "office".into(),
        }));
        state.insert(Arc::new(crate::deck::DecksHandle {
            store: decks,
            session: "office".into(),
        }));
        state.insert(Arc::new(crate::docs::DocsHandle {
            store: Arc::new(her_docs::DocStore::new(
                dir.path().join("docs"),
                her_docs::Launcher::Thread,
            )),
            view_session: "office".into(),
            opened: Box::new(|_| {}),
        }));
        Self { dir, state }
    }
    async fn run(&self, name: &str, args: Value) -> Result<Value, ToolError> {
        let ctx = ToolCtx {
            call_id: "test".into(),
            env: Arc::new(her_tools::LocalEnvironment::new(self.dir.path().into())),
            files: Arc::new(her_tools::FileTracker::new()),
            locks: Arc::new(her_tools::PathLocks::new()),
            limits: Default::default(),
            progress: her_tools::ProgressSink::noop(),
            cancel: tokio_util::sync::CancellationToken::new(),
            model_accepts_images: true,
            output_dir: self.dir.path().join("out"),
            session_state: self.state.clone(),
            authorities: Arc::from([]),
            sandbox: None,
        };
        let tool = crate::word::tools()
            .into_iter()
            .chain(crate::deck::tools())
            .chain(crate::docs::doc_tools())
            .find(|t| t.spec().name == name)
            .unwrap();
        let out = tool.execute(args, ctx).await?;
        assert!(!out.is_error, "{out:?}");
        if name == "office_visual" {
            assert_eq!(out.content.len(), 2);
        }
        Ok(out.details.unwrap_or_default())
    }
    fn file(&self, p: &str) -> PathBuf {
        self.dir.path().join(p)
    }
}

#[tokio::test]
async fn native_word_requirements_and_no_overwrite() {
    let c = Case::new();
    let mut a = json!({"path":"report.docx","blocks":[
    {"type":"title","text":"反馈 & 核对"},
    {"type":"heading","level":1,"text":"核对明细"},
    {"type":"table","columns":["工单","净分钟","达标"],"rows":[["D","95","是"]]},
    {"type":"heading","level":1,"text":"结论"},
    {"type":"paragraph","text":"预计 09:30 完成","bold":["09:30"]}
 ],"footer":"内部","requirements":{"max_pages":1,"title":"反馈 & 核对","headings":["核对明细","结论"],"table_only":"核对明细","columns":["工单","净分钟","达标"],"bold":["09:30"],"footer":"内部","facts":{"required":["预计"],"forbidden":["西门"],"calculations":[{"source":"log D","op":"elapsed_minutes","inputs":[1410,135,50],"patterns":["D\t{}\t是"]}]}}});
    let failure = c.run("docx_create", a.clone()).await.unwrap_err();
    assert!(failure.to_string().contains("115"), "{failure}");
    assert!(!c.file("report.docx").exists());
    a["blocks"][2]["rows"][0][1] = json!("115");
    c.run("docx_create", a.clone()).await.unwrap();
    let before = std::fs::read(c.file("report.docx")).unwrap();
    assert!(c.run("docx_create", a.clone()).await.is_err());
    let checked = c
        .run(
            "docx_check",
            json!({"docx":"report.docx","requirements":a["requirements"]}),
        )
        .await
        .unwrap();
    assert_eq!(checked["verification"]["status"], "passed");
    let mut copy = json!({"docx":"report.docx","path":"new.docx","after_paragraph":"核对明细","blocks":[{"type":"paragraph","text":"西门"}],"requirements":a["requirements"]});
    let reason = c
        .run("docx_insert_content", copy.clone())
        .await
        .unwrap_err()
        .to_string();
    assert!(
        reason.contains("西门") && reason.contains("table"),
        "{reason}"
    );
    copy["blocks"][0]["text"] = json!("复核");
    copy["after_paragraph"] = json!("结论");
    c.run("docx_insert_content", copy).await.unwrap();
    assert_eq!(std::fs::read(c.file("report.docx")).unwrap(), before);
    let diff = c
        .run(
            "office_visual",
            json!({"path":"new.docx","reference":"report.docx"}),
        )
        .await
        .unwrap();
    assert!(
        diff["verification"]["pixels"]["changed_pixels"]
            .as_u64()
            .unwrap()
            > 0
    );
}

#[tokio::test]
async fn staged_word_failure_preserves_original_and_draft() {
    let c = Case::new();
    let src = include_bytes!("../../../her-word/tests/fixtures/report.docx");
    std::fs::write(c.file("live.docx"), src).unwrap();
    c.run("docx_edit",json!({"docx":"live.docx","mode":"direct","edits":[{"op":"replace_text","paragraph":"10000002","find":"百分之十","replace":"一成"}]})).await.unwrap();
    let mut save = json!({"docx":"live.docx","requirements":{"facts":{"forbidden":["一成"]}}});
    assert!(c.run("docx_save", save.clone()).await.is_err());
    assert_eq!(std::fs::read(c.file("live.docx")).unwrap(), src);
    save["requirements"]["facts"] = json!({"required":["一成"]});
    c.run("docx_save", save).await.unwrap();
    assert_ne!(std::fs::read(c.file("live.docx")).unwrap(), src);
}

#[tokio::test]
async fn deck_checkpoint_resume_check_objects_and_render() {
    let c = Case::new();
    c.run("deck_compose",json!({"path":"first.deck.json","titles":["趋势","结论"],"pages":[{"slide":1,"text":"Units sold","chart":{"label":"Units","categories":["Jan","Feb"],"values":[12,18]}}]})).await.unwrap();
    let mut a = json!({"plan":"first.deck.json","path":"final.pptx"});
    assert!(c.run("deck_compose", a.clone()).await.is_err());
    assert!(!c.file("final.pptx").exists());
    a["pages"] = json!([{"slide":2,"text":"下一步","table":[["项目","状态"],["A","待确认"]],"notes":"请核实"}]);
    a["requirements"] = json!({"slide_count":2,"pages":[{"slide":1,"chart":true},{"slide":2,"table":[2,2],"notes":true}]});
    c.run("deck_compose", a.clone()).await.unwrap();
    let result = c
        .run(
            "deck_check",
            json!({"deck":"final.pptx","requirements":a["requirements"]}),
        )
        .await
        .unwrap();
    assert_eq!(result["verification"]["issues"], json!([]));
    let error = c.run("deck_save",json!({"deck":"final.pptx","path":"rejected.pptx","requirements":{"pages":[{"slide":1,"title":"其他标题","notes":true}]}})).await.unwrap_err().to_string();
    assert!(
        error.contains("title") && error.contains("notes"),
        "{error}"
    );
    assert!(!c.file("rejected.pptx").exists());
    for page in [1, 2] {
        let report = c
            .run("office_visual", json!({"path":"final.pptx","page":page}))
            .await
            .unwrap();
        assert_eq!(report["verification"]["pixels"]["uniform"], false);
    }
    let bytes = std::fs::read(c.file("final.pptx")).unwrap();
    let mut z = package::open(&bytes).unwrap();
    let mut data = vec![];
    std::io::Read::read_to_end(
        &mut z.by_name("ppt/embeddings/data1.xlsx").unwrap(),
        &mut data,
    )
    .unwrap();
    std::fs::write(c.file("input.xlsx"), data).unwrap();
    let check=c.run("sheet_check",json!({"doc":"input.xlsx","requirements":{"cells":[{"source":"February ledger","cell":"Data!B3","value":18}]}})).await.unwrap();
    assert_eq!(check["verification"]["status"], "passed");
    c.run(
        "office_visual",
        json!({"path":"input.xlsx","range":"Data!A1:B3"}),
    )
    .await
    .unwrap();
}

#[tokio::test]
async fn sheet_audit_rejects_incorrect_source_without_writing() {
    let c = Case::new();
    std::fs::write(
        c.file("source.xlsx"),
        include_bytes!("../../../her-sheet/tests/fixtures/column_row_ranges.xlsx"),
    )
    .unwrap();
    let audit = c
        .run("sheet_check", json!({"doc":"source.xlsx"}))
        .await
        .unwrap();
    assert!(audit["verification"]["formulas"].as_u64().unwrap() > 0);
    assert_eq!(audit["verification"]["stale"]["count"], 0);
    assert!(c.run("doc_save",json!({"doc":"source.xlsx","path":"new.xlsx","requirements":{"cells":[{"source":"source row 1","cell":"Missing!A1","value":10}]}})).await.is_err());
    assert!(!c.file("new.xlsx").exists());
}

#[tokio::test]
async fn footer_is_editable_without_touching_identical_body_text() {
    let c = Case::new();
    c.run("docx_create",json!({"path":"source.docx","blocks":[{"type":"paragraph","text":"原项目"}],"footer":"原项目"})).await.unwrap();
    let word = her_word::Word::open(std::fs::read(c.file("source.docx")).unwrap()).unwrap();
    let matches = word.find("原项目", 5).unwrap();
    assert_eq!(matches.len(), 2);
    let id = &matches[1].paragraph;
    assert_eq!(word.read(id, 1).unwrap().len(), 1);
    c.run("docx_edit",json!({"docx":"source.docx","mode":"direct","note":"页脚改名","edits":[{"op":"replace_text","paragraph":id,"find":"原项目","replace":"新项目"}]})).await.unwrap();
    c.run("docx_save",json!({"docx":"source.docx","path":"revised.docx","requirements":{"footer":"新项目","facts":{"required":["原项目"]}}})).await.unwrap();
}

#[tokio::test]
async fn strict_formulas_detect_stale_cache_before_publication() {
    let c = Case::new();
    let mut input = package::open(include_bytes!(
        "../../../her-sheet/tests/fixtures/column_row_ranges.xlsx"
    ))
    .unwrap();
    let part = "xl/worksheets/sheet1.xml";
    let xml = package::xml(&mut input, part)
        .unwrap()
        .replacen("SUM(E:F)</f><v>0</v>", "SUM(E:F)</f><v>900</v>", 1);
    let mut out = package::Package::new();
    out.copy_except(&mut input, part).unwrap();
    out.add(part, xml).unwrap();
    let bytes = out.finish().unwrap();
    std::fs::write(c.file("stale.xlsx"), &bytes).unwrap();
    let audit = c
        .run(
            "sheet_check",
            json!({"doc":"stale.xlsx","requirements":{"strict_formulas":true}}),
        )
        .await
        .unwrap();
    assert_eq!(audit["verification"]["stale"]["count"], 1);
    assert!(
        c.run(
            "doc_save",
            json!({"doc":"stale.xlsx","path":"new.xlsx","requirements":{"strict_formulas":true}})
        )
        .await
        .is_err()
    );
    assert!(!c.file("new.xlsx").exists());
    assert_eq!(std::fs::read(c.file("stale.xlsx")).unwrap(), bytes);
}

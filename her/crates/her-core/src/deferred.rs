//! Built-in tools kept out of the tool list: the browsers', computer use's and those for looking
//! at agents (docs/desktop/computer-use-design.md §5, bot-turn-design §5.3). Like the tools of deferred MCP servers (mcp-design
//! §7), each group takes one line of the catalog in the system prompt; `tool_search` gives the
//! definitions and the group's guidelines, and `call_tool` runs them. The tool list and the
//! prompt's prefix stay the same whether a session uses them or not.

use her_tools::Tool;
use parking_lot::Mutex;
use std::borrow::Cow;
use std::sync::Arc;

use crate::system::SystemSettings;

/// One group: a name the model searches by, a line for the catalog, and its tools.
pub(crate) struct Group {
    pub(crate) name: Cow<'static, str>,
    pub(crate) summary: String,
    /// Optional environment block for the system prompt (`mesh`).
    pub(crate) environment: Option<String>,
    /// Guidelines of the group's own, for one whose words are not the kernel's (`mesh`).
    pub(crate) guidelines: Vec<String>,
    pub(crate) tools: Vec<Arc<dyn Tool>>,
}

impl Group {
    /// Its own guidelines, then those of its tools, once each: what the base prompt says of the
    /// other tools.
    pub(crate) fn guidelines(&self) -> Vec<&str> {
        let mut lines: Vec<&str> = self.guidelines.iter().map(String::as_str).collect();
        for tool in &self.tools {
            for line in tool.guidelines() {
                if !lines.contains(line) {
                    lines.push(line);
                }
            }
        }
        lines
    }
}

/// A session's place among agents, which says what it can do about them.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum AgentRole {
    /// A main session.
    Main,
    SubAgent,
    /// Sub-agents are turned off.
    None,
}

/// A session's deferred built-in tools, as its system connectors have them now.
#[derive(Default)]
pub(crate) struct Deferred {
    pub(crate) groups: Vec<Group>,
}

/// Shared by a session and its `tool_search` and `call_tool`, replaced when the settings change.
pub(crate) type DeferredCell = Arc<Mutex<Arc<Deferred>>>;

const BROWSER: &str = "browser";
/// The one word on which tools web pages go through: said here, so it is there only while the
/// browser tools are, and computer use stays free to operate a browser app like any other.
const BROWSER_SUMMARY: &str = "Open web pages, read them and act in them: local pages, files and sites; the first choice for web pages";
const BUILTIN_DEFAULT: &str = "; new pages open in the built-in browser unless you name the user's own";
const YOURS_DEFAULT: &str = "; new pages open in the user's own browser, with their sign-ins, while it is connected, else in the built-in one, unless you name one";
const CUA: &str = "cua";
const CUA_SUMMARY: &str = "Computer use: see and operate any of the apps on this computer";
const DOC: &str = "doc";
const DOC_SUMMARY: &str = "Documents and workbooks (PDF, XLSX, XLSM): open them beside the conversation; read or search pages and cell ranges, trace or calculate formulas, and edit, verify or save workbooks. office_visual renders and compares saved Word, Excel and PPTX outputs";
const AGENTS: &str = "agents";
const AGENTS_SUMMARY: &str = "See how your agents stand, or stop them";
const SUB_AGENT_AGENTS_SUMMARY: &str = "See the other agents in this session";

impl Deferred {
    /// The groups `settings` turn on; `pool` says whether the process has browsers, `app`
    /// whether the desktop app is connected, `docs` whether it keeps documents, `agents` what this
    /// session is among agents, `connectors` whether it is Her's own conversation, which may ask
    /// the owner for a connector.
    pub(crate) fn of(settings: &SystemSettings, pool: bool, app: bool, docs: bool, agents: AgentRole, connectors: bool) -> Self {
        let mut groups = Vec::new();
        if settings.web_search.enabled {
            groups.push(Group {
                name: Cow::Borrowed(crate::web_search::GROUP),
                summary: crate::web_search::GROUP_SUMMARY.into(),
                environment: None,
                guidelines: Vec::new(),
                tools: crate::web_search::tools(&settings.web_search),
            });
        }
        let builtin = settings.browser.builtin_on(app);
        let yours = settings.browser.yours_on(app);
        if pool && (builtin || yours) {
            let both = builtin && yours;
            let mut tools = match (both, settings.browser.policy.script_enabled) {
                (false, false) => crate::browser::one_browser(),
                (false, true) => crate::browser::one_browser_with_scripts(),
                (true, false) => crate::browser::two_browsers(),
                (true, true) => crate::browser::two_browsers_with_scripts(),
            };
            if settings.browser.repl_enabled {
                tools.extend(crate::browser::repl_tools(both));
            }
            // While both are on, the line says which one a page opens in by default.
            let default = match (builtin && yours, settings.browser.default) {
                (false, _) => "",
                (true, crate::config::DefaultBrowser::Builtin) => BUILTIN_DEFAULT,
                (true, crate::config::DefaultBrowser::Yours) => YOURS_DEFAULT,
            };
            groups.push(Group {
                name: Cow::Borrowed(BROWSER),
                summary: format!("{BROWSER_SUMMARY}{default}"),
                environment: None,
                guidelines: Vec::new(),
                tools,
            });
        }
        if settings.desktop.on(app) && !settings.desktop.eager {
            groups.push(Group {
                name: Cow::Borrowed(CUA),
                summary: CUA_SUMMARY.into(),
                environment: None,
                guidelines: Vec::new(),
                tools: crate::desktop::configured_tools(&settings.desktop),
            });
        }
        if docs {
            groups.push(Group {
                name: Cow::Borrowed(DOC),
                summary: DOC_SUMMARY.into(),
                environment: None,
                guidelines: Vec::new(),
                tools: crate::docs::doc_tools(),
            });
        }
        // Presentations go where documents do: beside the conversation in the app.
        if docs {
            groups.push(Group {
                name: Cow::Borrowed(crate::deck::GROUP),
                summary: crate::deck::GROUP_SUMMARY.into(),
                environment: None,
                guidelines: Vec::new(),
                tools: crate::deck::tools(),
            });
        }
        if docs {
            groups.push(Group {
                name: Cow::Borrowed(crate::word::GROUP),
                summary: crate::word::GROUP_SUMMARY.into(),
                environment: None,
                guidelines: Vec::new(),
                tools: crate::word::tools(),
            });
        }
        match agents {
            AgentRole::Main => groups.push(Group {
                name: Cow::Borrowed(AGENTS),
                summary: AGENTS_SUMMARY.into(),
                environment: None,
                guidelines: Vec::new(),
                tools: crate::agents::deferred_agent_tools(),
            }),
            AgentRole::SubAgent => groups.push(Group {
                name: Cow::Borrowed(AGENTS),
                summary: SUB_AGENT_AGENTS_SUMMARY.into(),
                environment: None,
                guidelines: Vec::new(),
                tools: crate::agents::deferred_sub_agent_tools(),
            }),
            AgentRole::None => {}
        }
        if connectors {
            groups.push(Group {
                name: Cow::Borrowed(crate::connect::GROUP),
                summary: crate::connect::GROUP_SUMMARY.into(),
                environment: None,
                guidelines: Vec::new(),
                tools: crate::connect::tools(),
            });
        }
        Self { groups }
    }

    /// The names of the groups `of` would make, without making their tools: their definitions take
    /// time and memory that `her status` has no use for.
    pub(crate) fn names_of(settings: &SystemSettings, pool: bool, app: bool, docs: bool, agents: AgentRole, connectors: bool) -> Vec<&'static str> {
        let mut names = Vec::new();
        if settings.web_search.enabled {
            names.push(crate::web_search::GROUP);
        }
        if pool && (settings.browser.builtin_on(app) || settings.browser.yours_on(app)) {
            names.push(BROWSER);
        }
        if settings.desktop.on(app) && !settings.desktop.eager {
            names.push(CUA);
        }
        if docs {
            names.push(DOC);
            names.push(crate::deck::GROUP);
            names.push(crate::word::GROUP);
        }
        if agents != AgentRole::None {
            names.push(AGENTS);
        }
        if connectors {
            names.push(crate::connect::GROUP);
        }
        names
    }

    pub(crate) fn is_empty(&self) -> bool {
        self.groups.is_empty()
    }

    pub(crate) fn group(&self, name: &str) -> Option<&Group> {
        self.groups.iter().find(|g| g.name == name)
    }

    /// A tool by its name, and its group.
    pub(crate) fn find(&self, name: &str) -> Option<(&Group, &Arc<dyn Tool>)> {
        self.groups
            .iter()
            .find_map(|g| g.tools.iter().find(|t| t.spec().name == name).map(|t| (g, t)))
    }
}

#[cfg(test)]
mod tests {
    use super::Deferred;
    use crate::config::Config;
    use crate::system::SystemSettings;

    #[test]
    fn the_names_are_those_of_the_groups() {
        let mut config = Config::default();
        for (web, browser, desktop) in [(true, false, false), (false, true, true), (true, true, false)] {
            config.web_search.enabled = web;
            config.browser.enabled = Some(browser);
            config.desktop.enabled = Some(desktop);
            let settings = SystemSettings::of(&config);
            for (role, connectors) in [(super::AgentRole::Main, true), (super::AgentRole::None, false)] {
                let deferred = Deferred::of(&settings, true, false, true, role, connectors);
                let made: Vec<&str> = deferred.groups.iter().map(|g| g.name.as_ref()).collect();
                assert_eq!(made, Deferred::names_of(&settings, true, false, true, role, connectors));
            }
        }
    }

    /// Computer use may operate a browser app like any other: the browser's line alone says
    /// which tools web pages go through, so the word is there only while those tools are.
    #[test]
    fn computer_use_says_nothing_of_browsers() {
        let mut config = Config::default();
        config.browser.enabled = Some(true);
        config.desktop.enabled = Some(true);
        let deferred = Deferred::of(&SystemSettings::of(&config), true, false, false, super::AgentRole::None, false);
        let cua = deferred.group("cua").expect("computer use");
        assert_eq!(cua.summary, "Computer use: see and operate any of the apps on this computer");
        for line in cua.guidelines() {
            let line = line.to_lowercase();
            assert!(!line.contains("browser") && !line.contains("web page"), "{line}");
        }
        let browser = deferred.group("browser").expect("the browsers");
        assert!(browser.summary.contains("the first choice for web pages"), "{}", browser.summary);
    }

    #[test]
    fn document_catalog_advertises_workbook_support() {
        let deferred = Deferred::of(&SystemSettings::of(&Config::default()), false, false, true, super::AgentRole::None, false);
        let doc = deferred.group("doc").expect("document group");
        assert!(doc.summary.contains("XLSX"));
        assert!(doc.summary.contains("cell ranges"));
        assert!(doc.summary.contains("formulas"));
        assert!(deferred.find("doc_open").is_some());
        assert!(deferred.find("doc_read").is_some());
        assert!(deferred.find("deck_read").is_some());
    }
}

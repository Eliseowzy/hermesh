# Tools

<!-- doc-test: run -->
```bash
her tools
her tools bash
her tools --json
```

`her tools` shows what a session here would have and what the rest would need. `her tools NAME` prints a tool's description and the JSON Schema of its parameters. `--json` is the same as the protocol's `tools/list`.

| Group | Tools | Needs |
|---|---|---|
| base | `read`, `write`, `edit`, `bash` | Nothing; `tools.enabled` or `--tools` can take some away |
| agents | `spawn_agent`, `send_message`, `list_agents`, `stop_agents` | `agents.enabled` |
| web | `web_search` | Nothing: without a key, searches go to a service with a free allowance ([privacy](privacy.md)) |
| doc | `doc_open`, `doc_read`, `doc_find`, `doc_view`, `doc_edit`, `doc_save`, `sheet_calc`, `sheet_trace` | Workbooks need nothing; PDFs need the `pdf` component |
| browser | `browser_navigate`, `browser_snapshot`, `browser_act` and others | `browser.enabled = true`, and Chrome, Edge or Chromium, or `her install browser` |
| cua | `cua_apps`, `cua_snapshot`, `cua_act`, `cua_screenshot`, `cua_run`, [`cua_pilot`](#experimental-desktop-pilot) | macOS, `desktop.enabled = true` (`desktop.run = true` for `cua_run`; experimental `desktop.eager = true` loads cua tools directly without `tool_search`, `desktop.prewarm = true` warms allowed running apps' accessibility trees at turn start), `her install computer`, and system permissions for your terminal app |

Only `read`, `write`, `edit`, `bash` and the agent tools sit in the model's tool list; the rest are found through `tool_search` and run through `call_tool`, so that they cost nothing until used.

See [Browser actions and verification](browser.md) for selecting controls, checking results and handing control back.

## Experimental desktop pilot

To opt in, put this in your user configuration and set `DASHSCOPE_API_KEY` in the environment that starts Her.

```toml
[desktop]
enabled = true

[desktop.pilot]
provider = "qwen"
model = "qwen3.8-omni-flash-realtime"
```

For OpenAI Realtime, use `provider = "openai"` and `OPENAI_API_KEY`. Omit `model` to use the provider default (`gpt-realtime` for OpenAI). Remove the pilot section to disable it. A project's own configuration cannot enable or redirect the pilot. Check availability with `her tools cua_pilot --json`.

Her reads the source, decides whether a write is permitted and calculates the value. For one approved app window, the pilot sends the field goal, expected button label, frame ID and candidate controls' names, roles and short refs to the provider. Keep secrets out of the goal. Her keeps the value, screenshots and full accessibility tree out of this request. The pilot needs permission to act in the app for the session. It rechecks the grant before each change.

For example, after verifying a dispatch code, Her can call `cua_pilot` with

```json
{"app":"Google Chrome","goal":"Dispatch entry","value":"192","button":"Submit","expect":"Recorded."}
```

The realtime agent observes the controls, selects a batch or individual actions and receives readback and confirmation status on the same connection. It can observe again, finish a confirmed operation or hand control back to Her. With no confirmation, inspect the app. The resident driver verifies the exact field value before clicking, waits up to three seconds for new confirmation text and blocks another attempt with the same app, window, button and value in that session. Her receives the resulting window. Use ordinary desktop tools for other interactions and secure input cards for sign-in.

For independent operations, `then` accepts an ordered list of forms with the same fields. Every form needs its own authorization. The first uncertain operation stops the plan. By default, return to Her for any decision that depends on the result. A plan has up to 12 forms, each limited to eight action rounds and 35 seconds.

In a standalone session, Her can supply an optional `on_success` reply if all facts are already known. Only a single successful call with verified confirmations can deliver it. New input, competing text, a time budget or a failed step keeps the normal turn loop. Persistent bots continue to use `send_to_user`.

For a scoped standalone request, enable `desktop.eager` and attach a current window with `-c 'desktop.pilot.observe."com.example.Editor".window_id="w-123"'`. Only explicitly allowed apps qualify. The first model request includes the window's accessibility snapshot. Set `desktop.pilot.observe."com.example.Editor".screenshot=true` to use a window image instead. Her keeps the initial evidence with the original request in memory for follow-up decisions. A new user message, model switch or loss of that request from context ends reuse. Pilot actions still verify the current window and controls. Use one-time overrides so subsequent tasks do not inherit a window selection.

With `desktop.prewarm=true`, window warmup is limited to the attachments. For Qwen, a scoped task with an allowed action target can start the local driver and connect to DashScope while Her is deciding. This can open a provider session even if Her makes no write. Only credentials and the static session configuration are needed to prepare the connection. Sending a goal and controls requires an approved tool call. Each prepared connection is used at most once within that turn. If unavailable, the pilot connects on demand.

For a dedicated form request, add `-c desktop.pilot.focused=true` to a scoped invocation. While the initial attachments are in context, Her sees only the available `cua_pilot`, `cua_snapshot` and `cua_screenshot` definitions. This reduces the planning prompt. The normal tool registry and authorization checks still apply. The focused pilot gives the driver 1.2 seconds to resolve and click the freshly checked button. An app that needs more time may hand control back sooner. Confirmation has its own unchanged deadline. Leave this option off for work requiring other tools. Persistent bots keep their usual turn and delivery paths.

### Resident Qwen forms

Set `resident = true` under `[desktop.pilot]` with `provider = "qwen"` in the user configuration to opt in. This works with both deferred and eager tool registration. Her keeps control of the plan, window permissions, calculations, and final answer. Herbot still delivers messages through `send_to_user`.

The host finishes each form locally when a new read-only confirmation starts with the expected text. If the user explicitly asks to copy a non-secret numeric result, Her can pin both window IDs and authorize a follow-up in `then`. Set the first `expect` to the precise label before the number, for example `Reference:`. Set the next `value` to `$result` and include the same placeholder in its confirmation, for example `Saved $result`. The host accepts one matching confirmation with a single decimal identifier. Missing or ambiguous results stop the chain. Her must inspect the outcome before deciding what to do next.

The driver stays resident. Qwen sees the controls for each authorized form in sequence. The same Her session can reuse its connection for up to 30 seconds after Qwen confirms deletion of all tracked items. An incomplete history, missing acknowledgment, changed configuration or failed plan prevents reuse. An uncertain write is never retried automatically.

## Components

What most people do not need stays out of the program:

```bash
her install pdf
her install browser
her install computer
her uninstall pdf
```

Downloads are checked against a signed manifest. `her doctor` lists what is there. Without PDF support, the model hears that and can tell you or read the file another way. On Linux, PDFs need glibc; Alpine does not have it.

## MCP servers

```bash
her mcp add docs --url https://example.com/mcp
her mcp add files -- npx some-mcp-server
```

`her mcp` lists them, `get` shows one with its tools, `list --check` connects to each. `enable`, `disable`, `remove`, `login` and `logout` do what they say. `--global` (the default), `--local` and `--project` say which file.

**Approvals.** A server's tools ask before running in `manual` and `accept-edits`, unless the tool says it only reads and the server is your own; a server a project brings is not taken at its word. To trust a server completely, write this in `~/.her/config.toml` (it counts nowhere else):

```toml
[mcp_servers.docs]
approval = "never"
```

## Skills

A Skill is a folder with instructions and scripts the model reads when it needs them. `her skills` lists them; `add`, `remove`, `enable` and `disable` change them. Type `/skill:name` in a conversation to use one.

## Web search

<!-- doc-test: run -->
```bash
her web-search status
```

`her web-search set-key tavily` takes a key from standard input and tries it. `her web-search check` makes a real search.

# Permissions

Decide how much `her` may do without asking. In `auto` mode on macOS and Linux (with `bwrap`), shell commands run inside an operating-system workspace sandbox; in the other modes a command can do what you can do.

## Permission modes

| Mode | What runs without asking |
|---|---|
| `manual` (default) | Reading, and commands known to only read |
| `accept-edits` | Also file changes and simple file commands (`mkdir`, `touch`, `cp`, `mv`) inside the workspace |
| `auto` | Workspace edits and shell commands inside the workspace sandbox (writes limited to the workspace and `/tmp`, `.git` and config files read-only, external network off by default; safe local `git` commits and narrow `allow` rules exempted); outside-workspace writes, protected paths, `sudo` and escalated commands (`escalate: true`) ask |
| `bypass-permissions` | Everything, protected paths included, except deny rules, ask rules, and deleting critical paths (`/`, `$HOME`, OS top-level dirs, or the workspace). Use only in an isolated environment |

Deny and ask rules apply in every mode.

Set it for one run with `--permission-mode`, inside a conversation with `/permissions`, for good with `her config set permission_mode auto`. Nothing else saves it: run flags are for that run.

### `auto` sandbox settings

In `auto` mode, child shell commands run inside a workspace sandbox (`sandbox-exec` on macOS, `bwrap` on Linux; on systems without OS sandbox support, `auto` falls back to allowing known local build/test/git commands and asking for the rest):

```toml
[permissions.auto]
network = false                                          # false (default: localhost only) or true
trusted_domains = ["docs.example.com", "*.internal.dev"] # built-in browser act/upload allowlist
```

When a command needs external network access (such as `npm install` or `git push`) or writes outside the workspace, the model requests escalation (`escalate = true` with a `justification`), which asks for your confirmation and can save a session `allow` rule.

## Rules

```toml
[[rules]]
prefix = ["git", "push"]
decision = "ask"
reason = "Pushing is shared"

[[rules]]
prefix = ["cargo", "test"]
decision = "allow"

[[rules]]
prefix = ["mcp__mail__send"]
decision = "deny"
```

`prefix` matches a command's first words, or the full name of an MCP tool. `decision` is `allow`, `ask` or `deny`. In a conversation, answering `a` keeps a rule for the session.

## The workspace and protected paths

File changes outside the project's folder ask, whatever the mode but `bypass-permissions`; `--add-dir` adds folders. `.git`, shell profiles and her's own settings are protected: changing them asks even in `accept-edits`.

## Trusting a project

A project's `.mcp.json`, and the settings in its `.her/config.toml` that decide what runs, are ignored until you trust the project. In a conversation her asks once, showing what the servers would run. `her trust` trusts the folder; `her trust --remove` takes that back.

`AGENTS.md` and a project's Skills are always read. A repository can use them to try to influence the model, so read what you clone.

## When nobody can approve

`her exec` without a terminal cannot ask, so what would ask is refused, and the task exits 3 once it has finished. Set a mode or a rule. See [scripting](scripting.md).

## An agent running her

`her config set` and `unset` refuse settings about permissions while `AI_AGENT` is set, and say to run them in a terminal. This is one more step, not a boundary.

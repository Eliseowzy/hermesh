# Browser actions and verification

Enable `browser.enabled` and install a supported browser as described in [Tools](tools.md). Site permissions still apply. Use the normal browser tools for individual actions. The JavaScript examples below also require `browser.repl_enabled = true`.

## Choose the right control

1. Open the page with `browser_navigate`. For a visible modal, the default tree focuses on the front dialog. An explicit root or locator can still address other parts of the document.
2. Use `browser_snapshot` with a query such as an order number. Buttons with repeated labels can include nearby row or list text. An unnamed icon may have a hint such as `save`. Treat hints as clues supplied by the site.
3. Read the row, then pass its current ref to `browser_act`. If the page moved, focus changed or a different element intercepted the pointer, inspect a fresh snapshot before acting again.
4. Check the actual result, such as the requested order and its new status. A click, a successful HTTP response or a visual change alone cannot confirm a purchase. If input was sent and verification failed, check for a receipt or existing record before retrying.

Full action reports include up to five recent fetch/XHR outcomes and a pending count. These are requests started during the action window. Background activity can appear here. The summary omits URLs, headers and payloads. Page text and site-generated console messages can still contain sensitive information.

## Confirm consequential actions and hand off credentials

Outside `bypass-permissions`, site access alone does not authorize a detected checkout, payment, deletion or publication. Her inspects control labels and destinations, asks for a single confirmation (unless `bypass-permissions` is active) and checks the control again before dispatch. Use an individual `browser_act` call for this step when confirmation is required. A batch stops at a later step needing approval, and a saved task cannot replay a confirmation. Without an approver, an unapproved action is refused. Labels and URLs are hints, so a site can still attach unexpected behavior to a generic button.

Never put a password, verification code or PIN in tool arguments. Ordinary input is blocked for recognized sensitive fields. Use `ask_owner` where a secure card is available or let the owner take over the page. If neither is available, stop and explain which step needs the owner.

After a listbox action, compare the focused item with the selected value before pressing Enter. Following a write, two identical consecutive loaded snapshots on that tab can trigger a summary. Report any remaining uncertainty about persistence.

## Readiness, verification and delivery

The desktop step label uses observations in `result.details.browser_steps`. A page can be loading, waiting on data, past its wait timeout, loaded or closed. A loaded page may still change. For a dynamic price, wait for the expected update and read the item again. A write response still needs a business check. If the outcome is unknown, do not repeat the submission.

When a prompt has a time budget, Her reserves time for a final answer. A running operation can finish. Further tool calls, batch steps and script host actions stop when the reserve begins. A regular session answers in text. A persistent bot can still make one text-only `send_to_user` call with what it learned and what remains unverified.

## Observe changes from browser_js

Keep the same Page instance for a series of observations. This example assumes a page with an accessible button named Show details.

```js
const before = await page.snapshot({delta: true});
await page.visualDiff();
const action = await page.getByRole("button", {name: "Show details"}).click({observe: true});
const after = await page.snapshot({delta: true});
const visual = await page.visualDiff();
return {observation: action.observation, after, visual};
```

- `observe` requests observation permission and includes the full action report. The default response stays brief.
- The first delta request returns `kind: "full"` and a revision. For `unchanged`, keep the text and advance the revision. For `delta`, verify the saved revision matches `baseRevision`, split the saved text on newlines, apply `lines.splice(after.startLine, after.deleteCount, ...after.lines)`, then join with newlines. On mismatch, request `{delta: true, full: true}`. Changing tab, URL or scope requests a new baseline. Ordinary snapshots leave the delta baseline alone.
- `visualDiff()` uses screenshot permission. It compares the current viewport with the previous reduced RGB sample. The first call and changes to tab, URL or sample dimensions return `baseline`. Later calls return `changed` or `unchanged` and the fraction of sampled pixels whose channel values changed by more than 16. This can miss small details and pick up animations. It does not save a recording.

## Live View

While you control a tab, agent interaction with that tab is paused. Finish the interaction and hand control back before asking the agent to continue. If a connection fails during a submission, reconnect and check the page first. Closing the view does not undo input already delivered.

## Recover after an interruption

Each browser batch saves completed step count, total step count and whether the current step might have run in the session's `tool-output/browser-batch.json`. This file contains no step arguments or page contents. Success removes the file. After an interruption, take a standalone `browser_snapshot` on the affected tab. A provisional snapshot leaves the recovery note in place. Check the intended tab and the actual record before continuing. A successful step means the tool returned successfully. It does not prove a remote transaction committed.

The checkpoint does not restore a closed page or submit anything on its own. Reopen the site if necessary, inspect the result and use fresh refs for the remaining work. Individual browser actions that can submit data, saved tasks, `browser_eval` and scripts that dispatch actions through `browser_js` also use this guard. An interrupted script can leave earlier actions in effect. A loaded snapshot releases the guard so you can continue. Only the site's own records can confirm what persisted.

## Let a slow site wait longer

Site timing is off by default. Opt in separately for each exact origin, including a non-default port when needed.

```sh
her browser experience enable https://example.org
her browser experience list
her browser experience disable https://example.org
her browser experience remove https://example.org
her browser experience clear
```

For a full wait on an unchanged document, a request still pending after the normal 1.5-second request window is counted as slow. On subsequent slow actions for that origin, the browser allows up to 1.5 seconds more. Fast actions retain their usual timing. This does not change site permissions or replay actions.

The local file `$HER_HOME/browser/site-timing.json` stores the origin, enabled state, number of slow observations and how often the extra wait was sufficient. Disable retains those counts. Remove deletes the selected entry. Clear removes every entry. These commands affect the environment where the browser runs.

## Learn navigation paths for a site

In the desktop browser settings, use **Site workflows** to enable learning for a site. The equivalent CLI commands run in the environment that controls the browser.

```sh
her browser paths enable https://example.org
her browser paths list
her browser paths disable https://example.org
her browser paths remove https://example.org
her browser paths clear
```

Learning starts off for every origin. A site's scheme, host and port must match. This setting is independent of site permissions and adaptive request waits. Disable pauses learning, hints and replay while retaining saved paths. Remove deletes one site. Clear removes all sites and paths.

For example, a path can open a custom workspace, follow a link on the same site, fill out a project field, select a format, check an option, open a dialog and choose a preview. A later visit can suggest the matching ref for each step. Use the current task's inputs. Only named tasks can run automatically. Site access and action permissions still apply.

Learning follows a tab's main document across same-origin clicks, including non-sensitive modal dialogs. It uses full action reports and supports click, double-click, hover, fill, type, Enter, select, check and uncheck. An ordinary scroll between fields preserves the path if the observable controls stay the same. Explicit navigation starts a new path. Subframes, short intermediate batch reports and sensitive forms are excluded. Missing observations, pending or failed requests and console errors can interrupt a path. The appearance of a control cannot establish that a transaction succeeded.

Controls are matched by role and normalized accessible name, with an icon or row hint when available. Common names retain their existing aliases. The CLI lists each site's enabled state and readable paths. A label such as `Fill #81a08b` identifies a custom control by a short fingerprint. The full fingerprint and the set of available controls must match. With two known branches the hint can show their common next step. It stops when the choices diverge or the target is ambiguous. Two observed misses retire a path. A layout change can suppress hints until the new workflow is learned.

The file `$HER_HOME/browser/navigation-paths.json` stores the origin, enabled state, learning generation, action kinds, control identifiers, page fingerprints and counts. Custom identifiers use the first 128 bits of SHA-256 over an origin-scoped control description. Hashes may be guessable, so keep the file private. Raw custom labels, page titles, URL paths, query strings, field values and browser refs are excluded. Each origin retains up to 32 paths. One continuous observation spans up to 64 actions. Existing two-click paths remain readable and can be extended.

### Reuse a verified task

On an enabled site, perform one workflow using individual browser actions. After verifying the result, the model can name the complete sequence reported by the browser. The task name and parameter names are stored in plain text. Use generic lowercase words separated by hyphens, never names of people, credentials or input values. Give a unique parameter for each fill, type or select in order. For example, the following two calls to `browser_act` belong to separate visits.

```json
{"action":"remember","task":"preview-project","steps":7,"parameters":["project","format"]}
```

On a fresh visit to the same starting page, the model selects a saved task whose purpose and effects match the user's request. A single call runs the entire sequence with values from that request.

```json
{"action":"replay","task":"preview-project","inputs":{"project":["Spring"],"format":["PDF"]}}
```

The browser checks parameter names and arity before acting. Each fill or type needs one string. A select can take several options. The model must verify the final outcome. Page or control changes, missing permissions, ambiguous targets and unverified results stop execution. Use `browser_snapshot` to check what ran and continue only the remaining work. Never repeat an uncertain submission. Task actions cannot be nested in `browser_batch`.

Each site can hold up to 32 named tasks in addition to its hints. Named tasks also store fingerprints of URLs and control states. Even a changed query string may prevent a match. A different workflow cannot overwrite a saved name. Forgetting a site removes both its tasks and hints.

## Action timing

Full waits can skip the 150 ms navigation grace period after verified edits or a click with an observed DOM change. The browser still checks navigation and in-flight requests. A delayed script can start work after a report returns. Wait for the expected page state before submitting again or reporting success.

`browser_wait` observes text changes in the document and listens for URL and network events. It checks again periodically for visibility changes that do not mutate the DOM. Reading a frame that has just navigated can fail. That failure alone cannot satisfy a text-disappearance condition.

# Selecting, copying, replying to and annotating messages on the iPhone (2026-11-30)

Status: accepted 2026-12-01 with the owner's decisions (§8), and built (§9). Prototype:
[message-select-reply-demo.html](message-select-reply-demo.html) (it can be
used: the bar at its foot switches between a coding session and Her, between
today and the new design, and between light and dark; its side panel shows
what each sent message becomes, layer by layer).

Scope: the iPhone, both of its conversations: a coding session's page
(Claude Code, Codex and the others) and Her's. The Mac already selects with
the mouse and replies in Her ([her-reply.md](her-reply.md)); it only has to
read what the iPhone sends (§6).

## 0. Summary

1. **Select in place.** Touch and hold keeps its menu; its Select Text
   now selects the pressed paragraph right there, with the iPhone's own
   handles, loupe and edit menu. No sheet. Dragging the handles narrows or
   widens the selection within that message.
2. **The edit menu does the rest:** Reply, 批注 (a note), Copy, Select All
   (when not all is selected), then the system's Look Up, Translate and
   Share behind ›.
3. **In a coding session, a reply is always to words selected.** No
   Reply on the whole message, no swipe: the quote is what the owner
   picked, usually a sentence or a paragraph. Her keeps both kinds, drawn
   differently: a whole message is pointed at, a part is quoted (§4).
4. **批注: notes gathered while reading, sent together.** Select words,
   批注, write a note or none, read on; the words stay marked. All the notes
   go with the next message, which may have no words of its own (§4.1).
   Reply and 批注 are one list of quotes, each with an optional note.
5. **Replies and notes reach coding sessions too.** The apps send which
   messages and which words; the session's machine writes the text the
   agent reads (§5).

## 1. Today

| | Coding session | Her |
|---|---|---|
| Touch and hold the agent's words | Copy (all of it) | Reply, Copy, Select Text |
| Touch and hold the owner's words | Copy, Rewind to Here…, Fork from Here | Reply, Copy, Select Text |
| Select a part | Not possible | On a sheet (Select Text), not in the bubble |
| Reply | None | Whole message, or a part from the sheet; swipe left |
| Sent reply | — | One quote card, the same for a whole message and a part |

Why it feels broken: copying a sentence takes either a whole message
(coding session) or three steps through a sheet that hides the
conversation (Her), and nothing at all lets the owner point a coding agent
at its own earlier words.

## 2. What others do

What can be confirmed from public sources; what is my reading of an app is
marked so.

| App | Partial selection on iPhone | Reply / quote |
|---|---|---|
| Apple Messages (iOS 26) | Touch and hold, **Select**: selected in the bubble, with handles | Reply is a thread; no partial quote |
| WeChat | Touch and hold selects the text in place; handles narrow it; **引用** quotes the selected part (reported 2025) | Quote shows under the sent message, grey |
| Telegram | Selection inside the touch-and-hold preview; Reply quotes only the selected part (tracker: fixed in 10.1) | Quote bar above the composer; quoted words in the bubble |
| WhatsApp | Partial copy added in 2025 | Swipe to reply, quote card in the bubble |
| ChatGPT iOS | Touch and hold, **Select Text**, then handles (guides); quoting the selection into the composer is a web feature, unconfirmed on iOS | Web: a quote button over a selection |
| Claude iOS | Users report whole-message copy only and ask for selective copy | — |
| Grok | Touch and hold, Select Text, Add to Chat | Quote in the next message |

Two lessons:

- **The messengers moved selection into the bubble** (Messages in iOS 26,
  WeChat). A separate sheet is what the AI apps still do, and it is what
  their users complain about.
- **Everyone who quotes a part shows the words; a reply to a whole
  message only needs to say which.** Nobody we found draws the two
  differently, but they are different acts: one is "about that message",
  the other is "about these words".

Sources: Apple (iOS 26 Messages, via iDownloadBlog and MacRumors how-tos),
The Paper 2025-08-23 (WeChat quoting a part), Telegram's bug tracker
(c/1050), 9to5Mac 2025-06-17 (WhatsApp), community and issue threads for
ChatGPT and Claude. None of the AI apps document this officially.

## 3. The interaction

### 3.1 Touch and hold stays the menu; selecting is one item in it

Touch and hold keeps today's menu: the system's lifted message and its
list. Selecting a part is the menu's **Select Text**, which now selects in
place instead of opening a sheet. This is how Messages does it in iOS 26
(touch and hold, Select).

| Where | What happens |
|---|---|
| Touch and hold, Her | The system's menu, as today: **Reply**, **Copy**, **Select Text** |
| Touch and hold, coding session | **Copy**, **Select Text**; on the owner's messages then Rewind to Here… and Fork from Here, and when it was sent, as today. No Reply here |
| Reply / Copy in the menu | The whole message, in one step |
| Select Text | The menu closes and, in the message itself, the paragraph, list item or code block that was pressed is selected (a short message is one block, so all of it), with the iPhone's handles and loupe |
| Drag a handle | The selection narrows or widens, within that message only |
| Let go of a handle | The system's edit menu over the selection: **Reply** (first, tinted), **批注**, **Copy**, **Select All** (only when not all is selected), › Look Up, Translate, Share |
| Tap elsewhere, or scroll far | The selection ends |
| Swipe left | Her: replies to the whole message, as today. Coding session: nothing |

What was weighed (② was tried in the prototype, then dropped):

| | ① Menu, then Select Text in place (chosen) | ② Select inside the lifted preview |
|---|---|---|
| Like | Messages (iOS 26) | Telegram |
| Touch and hold | The system's own `contextMenu`, unchanged | A menu of our own, drawn to look like the system's |
| A part | Two steps (Select Text, then handles) | One: drag in the preview, the menu becomes Reply to Selection / Copy Selection |
| Cost | The selectable text view only | Also the whole menu: lift, blur, haptics, VoiceOver, all ours to keep right on each iOS |
| Long messages | Selected where they are, scrolled as usual | The preview is cut to a height; the rest must be scrolled inside it |

### 3.2 Rules

- A selection stays inside one message. A handle dragged past its edge
  stops at the first or last character. A quote card, a code block's
  header and a message's buttons are never part of it.
- The edit menu sits above the selection, below it when there is no room,
  and hides while the conversation scrolls.
- Copy of a **whole** message copies its Markdown source (as today); copy
  of a **part** copies the words as shown.
- Code blocks keep their own Copy button.

### 3.3 A long message: touch and hold selects at once

A message taller than half the page has no menu: its preview would be
shrunk to fit and unreadable. Touch and hold selects the pressed paragraph
where it is, and the edit menu over it reads

    回复 · 标记 · 拷贝 · 全选 · 整条消息 › · 查询 / 翻译 / 共享…

整条消息 › holds what is done to the whole message: 拷贝整条消息 always;
回复整条消息 in Her; 从此处重新开始… and 从此处分叉 on the owner's own
message of a turn in a coding session. The message is outlined faintly
while its words are selected in. The same submenu is in the edit menu of a
short message once Select Text has started the selecting. Her's swipe to
reply is unchanged.

Selecting moves nothing: the system's text view lays the words out as
SwiftUI's Text does (TextKit 1 with the font's leading left out; a
paragraph's spacing less the line spacing TextKit puts after its last
line). `testMessageQuotes` checks it within 3 pt on a long reply.

## 4. How a reply looks

In a coding session there is one kind: the quote. Words selected are
quoted, even when Select All took all of them (its title then names the
agent without "的一段"). In Her, both:

| | Reply to a whole message | Quote a part |
|---|---|---|
| Started by | Reply with all selected; swipe left | Reply with a part selected |
| Composer, above the words | ↩ **Reply to Claude Code** (tint), one grey line of the message's start, × | Tint bar, **Quoting part of Claude Code's message**, the words in “ ” on two lines in the text colour, × |
| Sent bubble, at its top | One line: ↩ **Claude Code** and the message's start, ending in … | A panel: bar, **Claude Code's words**, “the words” on up to three lines |
| Tap on it | Scrolls to the message and marks it a moment | Scrolls to the message and marks **those words** only |

The difference is weight: a whole reply is a pointer, so it is one quiet
line; a quote is content, so the words are the panel's body. Own messages:
"Reply to your message" / "Quoting part of your message".

New strings (zh): 回复 %@ (exists), 回复自己的消息, 引用 %@ 的一段,
引用自己的一段, %@ 的一段, 你的一段. 引用自己的消息 (today's) would go.

### 4.1 批注 (notes)

For reading a long answer or plan and pointing at several places in it
before answering. One list holds what the next message carries: Reply adds
to it and brings the keyboard; 批注 adds to it with a note and leaves the
owner reading.

| Where | What happens |
|---|---|
| 批注 in the edit menu | A small sheet: the words (bar, who, four lines), a field "写点意见（可不写）", 取消 and 完成. The keyboard comes up in the field |
| 完成 | The sheet goes, the selection ends, and the words keep a mark in their message (a light amber fill with an underline), so the owner sees what is noted while reading on |
| Above the composer | With one Reply and no note: the reply bar of §4. With more, or any 批注: one line, a pen, **N 条批注**, the latest note (or the words), ⌃ |
| ⌃ / a tap on that line | The list opens above the composer: each item is who, the words on two lines, the note (or 添加意见), and ×. A tap on an item opens its sheet to change the note; × takes it away |
| Send | Allowed with no words of the owner's own when there is at least one 批注. A lone Reply with no words still is not sent |
| The sent bubble | One panel per item: who, “the words” on two lines, the note under it in the bubble's text weight. More than two: the first two and **还有 N 条批注** |
| A tap on a panel | Brings its message into view and marks those words a moment |
| After sending | The marks in the messages go; the bubble is the record |

- Items keep the order they were added in. Noting the same words twice
  keeps one.
- Both pages: Her and coding sessions. Notes may point at the agent's
  messages and the owner's own, across any messages of the conversation.
- The list is the conversation's draft, as the composer's words are: it
  stays when the owner leaves the page and comes back.
- Wording, still open (the owner found 批注 / 写点意见 too heavy for "I only
  want to ask"; the prototype switches between these):

  | | 标记 (proposed) | 划线 | 批注 |
  |---|---|---|---|
  | Edit menu, sheet title | 标记 | 划线 | 批注 |
  | The field | 问一句，或说点什么（可不写） | 写想法（可不写） | 写点意见（可不写） |
  | Above the composer | %d 处标记 | %d 处划线 | %d 条批注 |
  | An item with nothing written | 加一句 | 写想法 | 添加意见 |
  | A sent bubble, folded | 还有 %d 处标记 | 还有 %d 处划线 | 还有 %d 条批注 |

  Also: 随这条消息一起发出. The section keeps 批注 as its working name.

## 5. What the agent is told

### 5.1 Where it is written: on the session's machine, once

```
iPhone / Mac                     owner's core              the session's machine (hermeshd)
DispatchMessage {                  passes it on      →      kernel engine: Run.quotes kept;
  text: the owner's words,                                  the user item keeps the words and
  quotes: [{item_id, own,                                   the quotes as fields;
            text, partial, note}] }                         the agent's input = words + block
```

- **The apps send structure, never the block.** `DispatchMessageRequest`
  gains `repeated Quote quotes`, each `{ item_id, own, text, partial,
  note }`; `Run` and the user's `TurnItem` keep them as a field. A list
  from the first version, so Reply alone and 批注 later need no second
  protocol change. The iPhone and the Mac draw the quote from
  that field; nothing parses the agent's text back.
- **One writer, the kernel engine** (`internal/kernel/engine.go`), at the
  two places a prompt goes to an agent: the start of a turn
  (`StartTurn`, where `promptToSend` is put together today) and a message
  joining a running turn (`Steer`). Every agent (Claude Code, Codex, the
  ACP ones) gets the same text through `TurnInput.Prompt`; no driver
  changes.
- **What the machine checks:** each quote names a message of the session
  that is the owner's or the agent's (whose it is comes from that item,
  not from the request), has words, and no more than 2000 characters of
  them or of its note; at most 20 quotes. The words themselves are not
  matched against the message: they are the owner's choice, as anything
  they type is.
- Why not in the app: three apps (iPhone, Mac, CLI) would each write it
  and drift; an app's offline outbox would freeze a format the machine
  could have changed; and what the app typed would be trusted as
  structure. Why not the owner's core: it does not have the session's
  messages; the machine does.
- Her: `HerSendRequest.reply` becomes a list the same way; her core writes
  one block per item (§5.4).

### 5.2 The text

The owner's words first (if any), a blank line, then the block. One quote
with no note keeps the reply's short form:

```
横屏的时候也会跟着上移吗？

[Replying to this part of your earlier message:]
> 保留现在的布局，把按钮放进 .safeAreaInset(edge: .bottom)，让它跟着键盘上移。
```

| Case | First line of the block |
|---|---|
| A part of the agent's message | `[Replying to this part of your earlier message:]` |
| All of it (Select All) | `[Replying to your earlier message:]` |
| A part of the owner's own message | `[Replying to this part of my earlier message:]` |
| All of the owner's own (Select All) | `[Replying to my earlier message:]` |

- **Words first:** a `/command` still begins the message; the session's
  title, made from the start of the first prompt, comes from the owner's
  words; and the owner's question is what the agent reads first.
- **Brackets,** as the agent already sees `[Attached file: …]` from
  Hermesh: a note from the app, not something the owner typed.
- **`> ` on every line,** an empty line as `>`: nothing in the quoted words
  can end the block early or pass for the owner's words. The block is the
  end of the message, so it needs no closing tag.
- **The words, at most 2000 characters,** cut with `…` and then called a
  part. What is selected is usually a sentence or a paragraph; the limit is
  for Select All on a long reply or a large code block. The agent does not know message ids, and a long session may have
  compacted the message away.
- **No id in the text.** Her's block carries one because Her's
  conversation is read back from her own transcript; a coding session has
  Hermesh's record, so the agent need not see it.
- **English,** as the other notes Hermesh adds; the quoted words stay in
  their language.

Anything more (several quotes, or any note) is a numbered list, in the
order the owner added them; an item with no note has no `My note:` line:

```
整体按这个方向改，下面几处请调整。

[My notes on earlier messages:]

1. On this part of your earlier message:
> 横屏时屏幕矮，表单上半部分会被推出屏幕，用户看不到正在输入的密码框。
My note: 要处理，横屏时改成可以滚动。

2. On this part of your earlier message:
> 改动只在 LoginView.swift 里，一共 6 行。
```

With no words of the owner's own, the message is the block alone.

What Claude Code receives (one `user` line of stream-json; with pictures
or files the text is the first content block, as today):

```json
{"type":"user","message":{"role":"user","content":"横屏的时候也会跟着上移吗？\n\n[Replying to this part of your earlier message:]\n> 保留现在的布局，把按钮放进 .safeAreaInset(edge: .bottom)，让它跟着键盘上移。"}}
```

Codex gets the same text as the turn's text input. Opening the session in
the agent's own app (a terminal running Claude Code), the owner sees this
text as their message, which reads.

### 5.3 States

| When | What happens |
|---|---|
| The session is running | The message joins the turn (`Steer`) or waits its turn, with its reply; the block is written when it reaches the agent |
| Waiting on the iPhone for an offline machine | The outbox keeps the reply with the message |
| An earlier prompt that never ran is sent again with this one | Each keeps its own block after its own words |
| The machine's hermeshd is older | It would drop `quotes`. The app sees the machine does not offer `session_quotes` and offers neither Reply nor 批注 there (as Her does with `her_reply`) |

### 5.4 Her

Her's block ([her-reply.md §4.1](her-reply.md)) stays one text block per
quote, after the owner's words; a 批注 says so and carries the note:

```
<resource uri="her-reply:call_m3">
A note on this earlier message of yours, quoted in part:
> 西湖边的精品酒店，打车 25 分钟，每晚约 780 元
My note: 这家更好，晚餐的地方离得近。
</resource>
```

`herReply` in `her-client` and `HermeshHer` learn the second header and
the `My note:` line, and the shared cases (`her_reply.json`) gain them. An
older app shows such a block as text.

## 6. How it would be built

The hard part is §3: Hermesh draws messages as Markdown in SwiftUI, and on
iOS a SwiftUI `Text` selects whole, never by range. That is why Her's
Select Text is a sheet today.

Touch and hold stays the system's `contextMenu`; only Select Text is new.

| Way | What | Cost and risk |
|---|---|---|
| 1. Text views for words | Draw each run of Markdown words (paragraphs, lists, quotes, headings) in a `UITextView` (TextKit 2, not editable, selectable) from an attributed string; code, tables, math, diagrams and pictures stay SwiftUI between them. Selection then works natively, handles and loupe included | Large: Markdown.swift's word blocks change; the look must match today's exactly; a selection cannot cross a code block |
| 2. Swap while selecting | Keep SwiftUI drawing; on touch and hold, lay a `UITextView` with the same words exactly over the message, select in it, remove it after | Smaller, but any layout difference shows as a jump; long agent replies are the risk |
| 3. One text view per message | The whole message in one `UITextView`, code blocks as attachments | Most faithful selection, largest rewrite |

Recommended: **a spike of way 2 and way 1 on one agent reply, on the
phone (iOS 27) first**, then choose. Way 1 is likely the right end state
(it is how Messages and WeChat behave); way 2 is the fallback if matching
the look proves hard.

Plan for this phase:

```
1. Spike: in-place selection on one agent reply, both ways, on the phone      → owner picks the way
2. Select Text in place + edit menu (Reply, Copy, Select All, ›), both pages  → XCUITest: menu, select, drag a handle, copy
3. Her: Select Text selects in place, the sheet goes                           → testHerReplying updated
4. Quotes in coding sessions: proto (a list), Run/TurnItem, engine writes     → Go unit (single, several, notes, no words, cut, Steer) + e2e with the scripted agent
5. Reply styles (composer and bubble), the marked words on a tap              → XCUITest
6. 批注: the sheet, marks, the list above the composer, sending, the bubble   → XCUITest
7. Her: a list of quotes with notes (core, readers, shared cases)             → Go unit, her-client and HermeshHer tests, TestHerReply
8. The Mac reads quotes and notes in both views                               → desktop e2e
```

## 7. Not in this phase

- Selecting across two messages.
- Notes from the Mac (it reads them in this phase).
- A copy button row under every agent reply (ChatGPT, Claude). Select All
  then Copy covers it; add it only if that proves slow in use.
- Replies from the Mac in coding sessions (it reads them in this phase).

## 8. The owner's decisions (2026-11-30)

| Question | Decision |
|---|---|
| How a selection starts | What was pressed is selected (a paragraph; a short message whole), not the word under the finger |
| Touch and hold | Keeps today's menu; selecting is its Select Text, in place (§3.1, ①) |
| The two reply styles (§4) | As proposed, for Her |
| Reply in coding sessions | In this phase, to words selected only: no whole-message Reply in the menu, no swipe (2026-11-30). ① chosen also because a long message is selected where it is, not in a preview cut to a height |
| Where the block is written | On the session's machine (§5.1) |
| The text of the block | As §5.2 |
| The second action's name | 标记, with 问一句，或说点什么（可不写） (§4.1) |
| 批注 | In this phase, on both pages (§4.1). Reply and 批注 are one list of quotes with optional notes, which replaces her-reply.md's "one reply per message" |
| A message of notes alone | Allowed, with no words of the owner's own |

## 9. Implementation record (2026-12-01)

| Part | Where |
|---|---|
| Protocol | `session.proto`: `MessageQuote`, `DispatchMessageRequest.quotes`, `Run.quotes`, `TurnItem.quotes`; `machine.proto`: `MachineStatus.abilities` ("session_quotes"); `local.proto`: `HerReply.note`, `.mark`, `HerSendRequest.quotes`, `HerWaiting.quotes`, ability "her_quotes" |
| The one writer, sessions | `internal/kernel/quotes.go` (`checkQuotes`, `agentPrompt`), used by `DispatchMessage`, the live and the held steer, and the run's start |
| The one writer, Her | `internal/owner/her.go` (`herQuotes`, `replyBlock` with a mark and a note) |
| Readers | `her-client` (`replyOf`, `userText().replies`), `HermeshHer` (`herReply`, `HerItem.replies`), `HermeshSessions` (`TranscriptItem.user(quotes:)`), `core` (`transcript` user steps) |
| The Mac | A session's and Her's bubbles show quotes and notes |
| The iPhone | `Views/Components/Quoting.swift` (the selectable text view, the press, the bar and the list above the composer, 标记's sheet, the quotes in a bubble); `Markdown.swift` (a message's runs of words in the text view while selected in; marks underlined); `SessionView`/`SessionPage`; `HerConversation`/`HerChat`/`HerComposer`/`HerReplying` |
| The Mac (2026-12-01) | `renderer/src/quoting.tsx` (Reply · 标记 over a mouse selection, 标记's card: Return keeps it, Shift-Return a new line, Esc puts it away; the list above the box; marked words underlined with the CSS Custom Highlight API; a sent quote's click brings its words into view). Her's conversation (`her/Conversation.tsx`) and a coding session's page (`SessionPage.tsx`, `session/Chat.tsx`) both use it. Whole-message actions stay in each message's buttons and menu. Drafts are this Mac's own: not synced with the iPhone |
| Test agents | The scripted agent and fakeacp answer `echo-prompt` with the message exactly as they got it |

How selecting works: a message is drawn as ever. Select Text swaps that
one message's runs of words (paragraphs, headings, lists) for the system's
text view, set in the same type and spacing, for as long as the selection
lasts; code, tables, math and pictures stay as they are between the runs,
and a selection does not cross them. A paragraph with math in it stays as
it is too. Nothing changes while scrolling.

Tests:

- Go: `TestQuotesBlock`, `TestDispatchQuotes` (kernel: the text, the live
  and the queued steer, refusals, cutting), `TestHerSendQuotes`,
  `TestHerReplyBlock` with the shared cases (owner).
- End to end: `TestSessionQuotes` (real hermeshd, scripted agent),
  `TestHerQuotes` (real her, her-mock).
- TypeScript: her-client's shared cases and lists; the desktop's and
  core's unit tests.
- Swift: `HermeshHerTests` (shared cases, lists), `HermeshSessionsTests`
  (a row's quotes).
- iPhone: `testMessageQuotes` (a coding session against the fake agent),
  `testHerReplying` within `testHer`.
- Mac: `apps/desktop/e2e/quotes.spec.ts` (TestDesktop/quotes: a coding
  session against the scripted agent), `her-reply.spec.ts`
  (TestDesktopHerReply: 标记 in Her's conversation).

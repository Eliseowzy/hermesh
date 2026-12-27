# Weak networks: which way of sending a screen can be read first

Compares ways of sending Remote Desktop's picture over bad networks, by what a person on the phone gets: how long after something changes can its text be read, and how long until it looks like the original.

```bash
bench/weaknet/build.sh /tmp/weaknet                                  # a Mac with Xcode, Chrome, and Homebrew's svt-av1 and dav1d
export WEAKNET_BIN=/tmp/weaknet WEAKNET_OUT=/tmp/weaknet-runs; mkdir -p $WEAKNET_OUT
go test -count=1 -v -run TestCandidates ./bench/weaknet              # about 2 minutes
go test -count=1 -v -timeout 60m -run TestProduct ./bench/weaknet    # real time: about 4 minutes on a quiet Mac
go test -count=1 -v -run TestInput ./bench/weaknet                   # real time: about 3 minutes
python3 bench/weaknet/table.py $WEAKNET_BIN $WEAKNET_OUT /tmp/weaknet-pictures
```

`WEAKNET_SCRIPTS`, `WEAKNET_SCHEMES` and `WEAKNET_NETWORKS` choose some; `WEAKNET_SEEDS` asks for more than two runs of each. A run that is already in `WEAKNET_OUT` is not made again. Without `WEAKNET_BIN` only the transport's own tests run.

`compare.py` puts folders of runs side by side. Give every experiment a new folder, or old runs are taken for new ones. Run no more than some 30 at once (each `go test` has five): the Mac's encoder is shared, and one that has to wait for it seems slow to open.

`tuning.patch` has the switches of the second round (`docs/screen-weaknet-plan.md`), which the product has by now without them: apply it in a scratch worktree of `69a0284a`, the commit it came with, build, and set `K_LOSSY=10 K_HY=1.25 K_BUDGET=.6 K_KEEP=4 K_GUESS=300000 K_WARM=1`, or one at a time. It is for comparing, not for the product.

## What is sent

Scripts at a computer, 1920 x 1200 (`lab/script.swift`). Four from pages made by `scenes.py`:

| Script | |
|---|---|
| `read` | Pages of text and code, one after another, and back; a long file scrolled |
| `desk` | A menu, a dialog, a window dragged, another in front |
| `shell` | A command typed, its answer, a log that runs by |
| `web` | A page with pictures, scrolled; words typed in the address bar; another tab and back |

And three recorded in real apps, played back picture by picture. They are not in the repository; `real/record.sh` makes them:

| Script | |
|---|---|
| `realdesk` | TextEdit: a line typed, a menu, a panel, the window dragged, Terminal in front and back |
| `realshell` | Terminal: commands typed, a listing, a Go test's log, a manual page and back |
| `realweb` | Chrome: words typed in Wikipedia's search with its suggestions, a page scrolled, MDN's dark page in another tab and back |

| Scheme | |
|---|---|
| `now` | The product: `internal/screen`'s Host and Viewer, WebRTC through a TURN server, and the Mac helper's own `Encoder.swift` |
| `fixed` | The same with three repairs to the encoder's use (`build.sh`): a frame it drops is tried again, a still screen is refined, and it is told the real frame rate |
| `flow` | What the product does with *Optimize for Slow Networks* on, its own code: `internal/screen/flow`, the helper's `Parts.swift`, and the app's `ScreenCanvas.swift`. `TestProduct` runs it with the helper, Host and Viewer too |
| `flow-text` | That, and a page's words ahead of its picture below 600 kbps (`Words.swift`, `ScreenWords.swift`; `read` only) |
| `h264`, `av1` | The new transport and whole pictures, coarse first: the Mac's H.264, or AV1 (SVT-AV1) with a new page as a picture of its own |
| `…-focus` | A part at a time, the part the phone is zoomed in on first; and the viewer keeps the last 8 pages |
| `…-focus-ahead` | That, and when nobody has done anything for half a second, the window or tab that comes next, for the viewer to keep. `…-ahead3`: after two others that do not come |
| `…-text` | `…-focus`, and a page's words and boxes ahead of its picture (`read` only) |

The new transport (`internal/screen/flow`) sends at the rate the path is measured to deliver, sends again what is lost, and asks for the next picture only when the last one has left, so what is sent is never out of date.

It can use two paths at once, as a phone has Wi-Fi and mobile. `link_test.go`'s `twoPaths` are five such pairs, run only when `WEAKNET_NETWORKS` names them: `trains`, `corner`, `edges`, `oceans`, `leaving`, each with `-1` or `-2` (one alone), or `-two` (both, as the product uses them).

`moving-3M` is a phone on the move: what it carries changes every 3 seconds, between 5 Mbps and 150 kbps.

`TestInput` is the other way: how long keys and the steps of a swipe take to the computer while the picture comes, with `now` and `flow`.

`home-200M`, also only when named, is for seeing that nothing is lost on a good network: compare the times and updates a second while scrolling of `now` and `flow`.

Four programs measure one thing each, and are built by hand (their first lines say how they are called): `lab/typing.swift`, whether the product's own code (`Caret.swift`, `ScreenTyping.swift`) draws typed letters where TextEdit and Terminal put them, in windows it opens itself; `lab/echo.swift`, how exactly a viewer could draw typed letters by itself; `lab/move.swift`, what telling it that something moved saves (few bytes in the end, and while real apps scroll the phone's picture was less like the computer's with it: the product does not); `lab/text.swift`, what an app's words can be taken from, and how fast.

`lab/calibrate.swift` compares the codecs' sizes at the same look. `lab/record.swift` records the windows of chosen apps, and nothing else on the screen; `lab/index.swift` finds what each thing done changed, and when it had come to look as it stays.

## How far to trust it

- `now` and `fixed` run in real time, and only on a quiet machine. The others run on the test's own clock (`testing/synctest`), with a charge for encoding and decoding measured on one Mac, not on a phone. Between runs of the same seed they differ by a few milliseconds and bytes.
- The links are models (`link_test.go`): a rate, a delay, jitter, loss, a queue, and for `train-800k` standstills. Not a real mobile network. One standstill covers the whole time `desk`'s menu is open: no scheme can show it.
- Where there is jitter (`jitter-5M`, `ocean-1M`), each packet has its own: they overtake each other all the time, as they rarely do on a real network. `burst` counts packets and not time: a few small ones more, and it is over.
- The pages are few of each kind, and in the recordings nothing plays or moves by itself.
- `av1`'s sender takes the first step of a window's drag for a new page, and sends far more than it needs: its times there say little about AV1.
- `…-ahead` is given the right window. For `realweb` it is the most that could be had: a tab that was never shown cannot be captured. The two paths fail apart from each other; a phone's may fail together.
- `…-text` takes its words from the web page itself, a tenth of a second after it came. Real apps need 26 to 296 ms (`lab/text.swift`), and some give none.
- In `TestProduct`, `flow`'s clock starts as the machine first asks for a picture, `now`'s as the helper starts: up to half a round trip in `flow`'s favour, for the opening alone.
- Times start when the computer's screen changes. `table.py` says what a tap takes to get there.
- Reading is by OCR, not by a person.

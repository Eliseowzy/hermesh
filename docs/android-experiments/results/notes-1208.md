# 2026-12-08 results (emulator API 36 unless noted) — running notes for docs/android-plan.md

## K1 full unmodified kernel (cmd/hermesh-mobile c-shared) via JNI shim of the 12 exports — corelab app + e2e/zz_androidlab_test.go
- loadLibrary 6–131 ms (131/16 right after install, 6 later); HermeshCoreStart 120–450 ms
- first Unary GetStatus via JNI 5.7 ms; steady: GetStatus 229 B p50 7 us p95 14 us; ListMachines 3658 B p50 17 us p95 31 us (n=200)
- pairing (RequestJoin platform "android" -> Mac approves -> WaitJoin -> ConfirmJoin with match code): 0.74 s and 1.06 s (two runs); software root key signed by the Go test over adb-forwarded LocalService
- Mac reachable (tunnel phase ready) 12 ms after pairing; path=relay rtt 3–4 ms at first
- after HermeshCoreNetworkChanged: "owner: direct tunnel upgraded path=quic_lan rtt_ms=2"; Android core quic_lan rtt 4 ms, same core in a Mac process quic_lan rtt 1 ms (4 tries each)
- Mac offered tcp 192.168.x.x:port and quic 192.168.x.x:port (LAN address; emulator reaches it through its NAT)
- session started on Mac with scripted agent ("stream ..."): reply reached the phone whole (60 pieces, 627 bytes); DispatchMessage from phone answered; GetSession projection 8 items
- real FFI streams (Watch) read by one blocking Java thread each: n=1/20/100 -> threads 29->30->29, 29->50->30, 30->131->31; readers left alive 0; StreamClose of all took 1/33/17 ms
- PSS 108 MB total (native heap 9 MB), 31 threads, idle after pairing
- core.log had no WARN/ERROR lines in these runs
- sqlite (modernc), tzdata, logs dir all worked in app files dir
- working tree had other people's uncommitted changes in internal/machine, internal/runtime (not mine) when binaries were built

## K2 switching and freezing with the full kernel (netfreeze-run1.log), API 36
- net (reply streaming 45 s, 11040 bytes, Wi-Fi off at 6 s, on at 22 s; 5 runs per hook): none / callback(NetworkChanged) / path(PathChanged):
  silence after Wi-Fi off median 210/210/210 ms worst 260/230/260; after Wi-Fi on 70/70/60 ms worst 90/80/70; reply whole 5/5 each; end path quic_lan
- freeze (HOME, am freeze 60 s, session made on Mac meanwhile, back): time until new session shown and Mac reachable:
  none 1.54 s (worst 1.55, end path direct_lan rtt ~505 ms); pause-on-stop/resume-on-start 90 ms (worst 120, quic_lan); none + NetworkChanged on return 1.54 s
- air (airplane 25 s; 3 runs): none: reachable 1.65 s after airplane off (worst 2.53); callback 1.28 s (worst 1.29). includes the system's own time to bring a network up.
## N8 screen (screen-air-run1.log): 3 runs each, 12 s
- android core: connected 91/75/254 ms, first picture 578/365/386 ms, ~1390 frames 237 KiB, path direct, local host 10.0.2.15, rtt 11-13 ms
- mac core: connected 50/44/50 ms, first picture 348/345/384 ms, path direct rtt 2-3 ms
- pion unmodified (anet) gathers host candidate on Android; relay had --turn-listen
## Keystore (emulator: software keymint, security_level=0, no StrongBox, auth not hardware enforced)
- pairing with Keystore root (option B): PairingRequest + OwnerDeviceCert in one batch, one PIN verification, 2 signatures in 9 ms, Go verifies (ecdsa.VerifyASN1 + identity.ParsePublicKey on the SPKI), Mac approved, session ok. whole pairing 3.9 s incl. typing PIN by adb (2.6 s)
- no verification -> UserNotAuthenticatedException
- one verification: 20 signatures 58 ms (1.3–9 ms each); with 5 s window signing still worked until 5.75–6.0 s after the callback (polled every 250 ms)
- locked device: InvalidKeyException "Keystore operation failed" (setUnlockedDeviceRequired works)
- after unlocking with PIN: 2 signatures with NO prompt (unlock counts as verification); 8 s later refused
- per-use key (timeout 0, CryptoObject): 1st signature ok, 2nd SignatureException -> one verification per signature, cannot batch
- locksettings clear: key entry gone (getKey null), re-setting PIN does not bring it back; creating an auth key with no lock: IllegalStateException "Secure lock screen must be enabled"

## N7 FFI stream reading (lab3 ffi; made-up streams from Go, frame carries CLOCK_MONOTONIC), API 36, 8 s each — out/ffi-a36.log
case 20 streams x 30/s: thread-per-stream p50 104 us p95 506 us, +20 threads, cpu 30 ms/s; Go->Java callback p50 2 us p95 29 us, +0 threads, cpu 11 ms/s; one reader for all streams p50 106 us p95 539, +1 thread, cpu 8 ms/s; poll 5 ms p50 3.9 ms p95 7.5 ms cpu 6; poll 16 ms p50 9 ms p95 19 ms cpu 6
case 20 x 200/s: thread 111/330 us cpu 126 ms/s; callback 1/12 us cpu 40; any 87/216 us cpu 53; poll5 2.9/6.1 ms cpu 11; poll16 8.6/15.9 ms cpu 14
case 1 x 100/s: thread 160/739 us; callback 29/74; any 186/719; poll5 3.6/7.4 ms; poll16 8.6/17.3 ms
all: no readers or goroutines left after stop; frames lost 0-0.4% (end of window)
only "thread" works with today's 12 exports (StreamNext blocks; no TryNext/callback/any export)
## R2 Markdown tree over JNI (lab3 md) — out/md-a36.log
4.7 KB doc (489 nodes): parse only 92 us; one buffer 195 us; callback per node 348 us; JNI call per node 220 us; commonmark-java 1142 us
71 KB (7321 nodes): 1.43 ms; 3.0 ms; 5.3 ms; 3.4 ms; 15.2 ms
streaming to 4.7 KB in 144 parses: mean 53 / 99 / 178 / 115 / 517 us
three JNI ways give the same tree
## R4 Mermaid in WebView 133 (lab3 diagram) — out/diagram-a36.log + pictures
page load 399 ms; mermaid js 36–243 ms; bitmap 1x via WebView.draw 9–32 ms; 4x 129–350 ms but 102–314 MB bitmap
PdfDocument canvas "PDF" = one raster image inside (0 fonts) — not vector; 37–112 ms
print adapter PDF = vector with fonts, 12–45 ms, 36–83 KB, one page sized to the diagram; rasterizing it 4x with PdfRenderer 50–123 ms
render process ended -> onRenderProcessGone, new WebView, picture back after 522 ms
renderer PSS 127–275 MB
## R8 video (lab3 video; the kernel's captured stream 640x400, 1372 frames incl. 2 key) emulator decoder c2.goldfish.h264.decoder
all four (SurfaceView/TextureView x low-latency on/off): 1372 decoded, 1372 rendered
- R8 second run (first config of first run was a warm-up outlier 33 ms): queue->rendered p50/p95: SurfaceView LL 4.3/12.5 ms, SurfaceView 3.2/9.6, TextureView LL 7.0/25.9, TextureView 6.3/24.6. low-latency flag no gain on the emulator decoder.
## N6 VPN (vpnlab: all IPv4 routes into a tun that forwards nothing; netlab vpn probe to the Mac at 10.0.2.2, TCP + UDP) — out/vpn-a36-modes.log
| VPN | not bound | bound to Wi-Fi (android_setsocknetwork, and Java Network.bindSocket: same) |
| none | ok | ok |
| all routes, default (no allowBypass) | timeout | EPERM |
| all routes + allowBypass() | timeout | ok |
| LAN excluded (excludeRoute), no bypass | ok | EPERM |
=> neither alone; bind first, on bind failure fall back to unbound. Go cgo and Java agree in every cell.
## R6 list (uilab, release build, 500 messages, 4000 px/s up and down; emulator GPU is software so only UI-thread time counts) — out/ui-r6-a36.log
first screen ms: annotated 246, blocks 310, blockitems 302, textview 263, recycler 241
ui thread ms p50/p90/p99/max: annotated 0.3/1.9/6.6/9.5; blocks 0.4/0.8/4.2/9.4; blockitems 0.5/4.1/8.3/11.9 (1.3% > 8 ms); textview-in-compose 0.4/1.2/6.5/9.8; RecyclerView+TextView 0.1/0.3/2.7/8.3
none had a frame with ui > 16 ms; PSS 40–50 MB
## R5 stream effect (uilab) — out/ui-r5-a36.log
ui ms p50/p90/p99: none 1.2/2.0/3.4; mask(offscreen layer+gradient) 1.1/2.5/7.5; per-char alpha 1.0/3.5/8.0; self-drawn text 1.2/2.2/5.8
whole-frame ms p50/p99 (software GPU): none 17.4/24.0; mask 17.4/133.3; alpha 26.3/45.6; canvas 17.3/26.2
## R7 selection (uilab) — out/sel-a36.log, out/sel/*.png
compose SelectionContainer (whole list or per item): long press selects, handles, system toolbar; custom item 引用 via Modifier.appendTextContextMenuComponents shows and is clickable but is not told the selection (TextContextMenuSession has only close()); Copy -> clipboard has the text
old LocalTextToolbar hook is not called by Compose 1.12
TextView (setTextIsSelectable) in AndroidView: custom ActionMode item 引用 gets selectionStart/End directly
press-and-drag extends the selection in all three; after scrolling 3 screens away and back the selection was still shown in all three (not checked whether the item had been disposed)
## PathChanged (pathcheck stage; kernels with one extra log line) — logs/path-stocklog, logs/path-anet
stock: localAddresses() = "" every time -> same=true always
anet overlay (net.Interfaces -> anet.Interfaces, iface.Addrs -> anet.InterfaceAddrsByInterface in 6 files): "10.0.2.15,10.0.2.16,…" ; Wi-Fi off -> same=false; unchanged -> same=true; Wi-Fi on -> same=false
overlay kernel also passes join, direct (quic_lan rtt 4 ms), session

# Hermesh performance: method, instrumentation and results

Goal: with 1000–5000 sessions running at the same time on a single machine, the latency, CPU and memory of hermeshd (and the relay) must stay under control, and the cost of every stage must be traceable. This document records the load-testing method, the instrumentation design, the bottlenecks found in each round and the results of the optimizations, as well as the limitations that remain.

Test machine: Apple Silicon, 12 cores, 64 GB memory, macOS 27, Go 1.27.

## 1. Load-testing method

### Components

- **bench/fakecodex**: an agent that simulates Codex, implementing a JSON-RPC subset of `codex app-server` (initialize, thread/start, thread/resume, turn/start, turn/interrupt). The shape of a turn is controlled by environment variables: duration, number of commands, output size per command, number of intermediate agent messages, number of text deltas, number of file writes, resident memory. It lets us measure Hermesh's own overhead without spending tokens and without model latency getting in the way.
- **bench**: a load-test driver that goes through the real full path.
  - **Network setup:** builds the relay and hermeshd and starts them as separate processes (`--debug-addr` exposes `/metrics` and pprof). The owner role issues certificates in-process with a software root key, and sets up N agent identities through the real pairing flow.
  - **Traffic:** agents establish E2E TLS tunnels through the relay and run Connect RPC over HTTP/2, the same path the real CLI takes.
  - **Scenario parameters:**

    | Parameter | Meaning |
    |---|---|
    | `-sessions` | Total number of sessions |
    | `-concurrency` | Number of concurrent workers |
    | `-turn-ms` | Duration of a single turn |
    | `-commands` | Number of commands per turn |
    | `-output-bytes` | Output size per command |
    | `-messages` | Number of intermediate agent messages |
    | `-deltas` | Number of text deltas |
    | `-writes` | Number of file writes |
    | `-watchers` | Extra event subscribers per session (simulating the app watching progress) |
    | `-no-worktree` | Don't create git worktrees; measure only the daemon itself |
    | `-hold` | How long to hold after everything is ready before cancelling all at once |

  - **Flow:** each worker runs StartSession → subscribes to the event stream until IDLE; when the hold ends, everything is cancelled at once, and it waits until all agent processes have exited.
- **Output**: `bench-results/<time>-<label>/`, including:
  - `report.md`: conclusions, per-stage latency, server-side histograms, resource table, per-second timeline;
  - `samples.json`;
  - `/metrics` snapshots from both ends;
  - CPU profile and goroutine dump from the middle of the load, and an optional execution trace (`-trace 2s`);
  - heap and goroutine profiles during the hold.

### Common scenarios

```bash
go run ./bench -sessions 5000 -concurrency 1000 -hold 5s -no-worktree -label spawn
```

```bash
go run ./bench -sessions 1000 -concurrency 500 -hold 5s -label git
```

```bash
go run ./bench -sessions 5000 -concurrency 5000 -agents 5 -turn-ms 60000 -commands 40 -messages 10 -output-bytes 2048 -writes 0 -watchers 1 -no-worktree -label stream
```

These correspond, in order, to three kinds of scenario:

1. **Startup/scheduling**: measures process creation, scheduling and SQLite writes;
2. **Real worktrees**: one worktree per session, with snapshot commits;
3. **Sustained streaming**: 5000 sessions online at once, each lasting 60 seconds, continuously producing tool calls and 2KB of output, with 2 subscribers per session.

## 2. Instrumentation: what to measure, and why

Principle: every stretch of queueing and every stretch of actual work gets its own histogram (4 buckets per doubling, quantiles interpolated within a bucket), so that "slow" can be broken down into "what it is waiting for" and "what it is doing".

| Location | Metrics | Question answered |
|---|---|---|
| Client | `start_rpc`, `turn1_to_running`, `turn1_first_event`, `turn1_turn_total`, `cancel_rpc` | Latency as the user perceives it |
| Client | `event_lag` / `watcher_event_lag` (timestamp the machine puts on an event → received by the subscriber), events per second and maximum latency per second | How real-time the real-time progress really is; at what moments stalls happen |
| RPC | `hermesh_machine_rpc_seconds{method}`, `handshake_seconds` | Server-side handling time |
| Scheduling | `queue_wait_seconds`, `provider_start_seconds`, `hermesh_provider_spawn_seconds`, `first_event_seconds`, `turn_seconds` | Whether a session is stuck in the queue, in spawning the process, or in the agent itself |
| git | `git_seconds{cmd}`, `git_wait_seconds`, `worktree_create_seconds`, `snapshot_seconds` | Cost of the git commands themselves and of queueing for them |
| Persistence | `write_enqueue_seconds` (backpressure), `write_begin_seconds` (waiting for the write connection), `write_commit_seconds`, `write_batch_seconds`, `start_commit_seconds`, `wal_checkpoint_seconds`, `wal_bytes` | Whether SQLite is the bottleneck, and at exactly which step it gets stuck |
| relay | `admission_seconds`, `tunnel_open_seconds`, `tunnels_active`, `tunnel_bytes_total` | The relay's overhead |
| Processes | ps sampling every second: CPU and RSS of the relay, hermeshd, spawn helpers, all agents, and the whole machine; goroutine count, fd count, `process_open_fds` | How resources grow with the number of sessions; marginal memory per session |

A pprof CPU profile only shows time spent "on CPU". So when wall-clock time is far larger than CPU time, three other tools have to fill in:

- goroutine dumps (to see what it is waiting for);
- `-pprof=syscall/sched` on an execution trace (to see system calls and scheduling latency);
- macOS's `sample <pid>` (to see kernel-mode thread stacks).

Most of the key findings this time came from these three tools.

## 3. Findings and optimizations (in chronological order)

| # | Symptom (metric) | Root cause | Fix |
|---|---|---|---|
| 1 | With 200 sessions, `worktree_create` p50 was 2.3s, with git taking only 47ms | One lock per repository serialized worktree creation | Removed the lock; retry on transient errors from lock conflicts |
| 2 | Occasional "branch already exists" under concurrency | With concurrent dispatch, the same session was claimed twice | Serialized dispatch, with the state check and the claim done inside the lock |
| 3 | One SQLite transaction per event | Synchronous writes | Batching writer: one transaction per commit, delivery after the commit (a crash can't make clients see events that were then lost) |
| 4 | With worktrees off and 2000 sessions, spawn p50 was 2.4s, about 160/s | On darwin, Go holds the global ForkLock while forking, and the larger the parent process the slower the fork | Switched to posix_spawn (via a libSystem trampoline, no cgo dependency) |
| 5 | `adddup2: bad file descriptor` with 5000 sessions | libc file actions reject fds ≥ OPEN_MAX (10240) | Moved the parent's ends above 10240; if the child's end is out of range, fall back to os/exec |
| 6 | About 1300 processes still alive after cancellation | The bench cancelled with the wrong agent, and the server rejected it on permissions | Fixed the bench; added a metric for the time from cancellation to everything being reclaimed |
| 7 | StartSession p50 about 630ms, `write_begin` 6.6s in total | The database had only one connection, so reads queued behind write transactions; each RPC also did 2 writes for grant anti-rollback | WAL read connection pool; the session row and idempotency key go through a merged commit; grant versions cached in memory; turn commits folded into the writer; the audit log no longer opens the file for every entry |
| 8 | With 5000 sessions, posix_spawn and close were both slow, even pwrite was slow | The kernel holds the parent's fd table lock while copying the fd table: 0.65ms each with 15k fds, 1.2ms with 30k, and all of hermeshd's fd operations are blocked meanwhile | **spawn helper**: NumCPU/2 helper processes with very few fds, receiving stdio via SCM_RIGHTS, reaping on our behalf and reporting exits; orphaned processes are still tracked when a helper dies |
| 9 | In git mode, only 16/s with 1000 sessions, `worktree add` 334ms | `git worktree add/remove` reads all existing worktrees, O(n) | Write the worktree metadata directly following gitrepository-layout, then `reset --hard`; delete the directory directly on removal; fall back to `git worktree add` for unusual repositories |
| 10 | In git mode, hermeshd itself used 306% CPU | hermeshd forked every git command itself | git is also run by the spawn helpers; skip the xcrun shim (7.8ms → 3.8ms); one fewer git process per worktree |
| 11 | In the streaming scenario, commits occasionally stuck for 70 seconds, and the WAL grew to 3.7GB | Automatic checkpoints ran on the commit path; there were always readers, so PASSIVE checkpoints could never make the WAL wrap around | Background checkpointer: mainly PASSIVE, RESTART when the WAL exceeds 64MB; added `journal_size_limit` |
| 12 | Occasional failures in the Claude sandbox tests (security issue) | After the hook returned allow, a Bash call with `dangerouslyDisableSandbox` would run outside the sandbox | Set `allowUnsandboxedCommands:false` and reject such calls in the hook; added a real CLI regression test |

## 4. Results

### Startup/scheduling (no worktrees, 200ms turns)

| | Initially | Now |
|---|---|---|
| 5000 sessions throughput | 85.6/s | **1366/s** (5000/5000 succeeded) |
| 5000 sessions spawn p50 | 5.05s | 12ms (8.5ms with enough helper concurrency) |
| 5000 sessions StartSession p50 (server side) | — | 80ms (concurrency 1000) |
| hermeshd average CPU | — | 74% |
| hermeshd memory per session | 238KB | **148KB** |
| Cancellation to all processes reclaimed | — | 2.9s (5000 of them) |

At 5000 sessions the limit is no longer in hermeshd but in macOS itself. With the system idle and 8-way parallelism, this machine can create at most about 2800 Go processes per second; it is slower while 5000 agent processes are also resident. Also, by Little's law for a closed-loop load test, throughput ≈ concurrency ÷ per-session latency (including the 200ms simulated turn).

### Real worktrees (1000 sessions, one snapshot commit per session)

| | Initially | Now |
|---|---|---|
| Throughput | 16/s | **224/s** |
| Single git command | add 578ms | add 10ms, reset 16ms, commit 16ms |
| hermeshd CPU | — | 55% |

The bottleneck now is the git processes themselves: 3 git processes per session, with `git_wait` queueing on NumCPU concurrency slots.

### Sustained streaming (5000 sessions online at once, 60-second turns, 2 subscribers per session)

| Metric | Value |
|---|---|
| Events delivered | 980k (**15.8k/s**, 831 MiB) |
| Delivery latency p50 / p90 | 3.5ms / 108ms |
| Maximum latency per second in steady state | 50–210ms |
| Actual turn duration | 62s (nominal 60s) |
| WAL peak | 68 MiB |
| hermeshd CPU | About 180–200% in steady state, peak 373% |
| hermeshd memory | 1.6 GB, 325KB per session |

The p99 of 2.2s comes from the startup storm of starting 5000 sessions within the first 4 seconds: the writer queue fills up and causes backpressure, and StartSession's merged commits are queueing too. With 2000 sessions, delivery latency is p50 2.7ms, p90 19ms, max < 0.9s.

## 5. Remaining limitations and next steps

- **APFS collapses under concurrent file creation (macOS kernel behavior)**: a single process creating files 512-way concurrently manages only 785/s; creating 2000 files 2000-way at once takes 33 seconds, while 4KB pwrites to other files stall for 10 seconds. In the load test, 2000 simulated agents writing files in the same second freeze hermeshd's SQLite writes and event delivery (reproducible with `-writes 1`). Real agents' edits are spread out over time and generally won't trigger this, but it shows that the single SQLite writer is a single point that can get stuck. Possible directions:
  - deliver before persisting, and skip seq ahead by an epoch interval after a restart;
  - or put SQLite on a separate volume.
- **Memory**: 5000 fakecodex processes total 29GB. A real Codex process is about 30–60MB, so on this machine about 1000 sessions would hit the memory limit. When memory is tight, the kernel reclaiming page cache makes pwrite stall. Suggest admission control based on `kern.memorystatus_vm_pressure_level`: when memory is under warning, new sessions stay in QUEUED.
- **StartSession under a startup storm**: when the writer falls behind, accumulate larger batches over a time window, or give StartSession's merged commits a separate priority queue.
- **Other**:
  - the codex adapter decodes JSON in two passes, currently about 10% of hermeshd CPU; the gain is limited, so it is left alone for now;
  - if git mode needs to be even faster, the snapshot (`add -A` + `commit`) could be merged into one process, or `gitSem` could be tuned for git-heavy scenarios.

## 6. Starting a new session: phase by phase (baseline, 2026-11-29)

Sections 1–5 are about many sessions at once. This one is about one: what the owner waits for between Send and the agent's first output, and which part of it is Hermesh's.

### Instrumentation

Every run has a start timeline (`runtime.Timeline`): the kernel and the drivers mark each phase as it ends, from the `StartSession` call to the agent's first output. It is one log line per run, `run start timeline`, with `start=new|resume|warm`, and the histograms `hermesh_run_start_seconds{agent,start,phase}`.

| Phase | What it is |
|---|---|
| `validate`, `commit` | `StartSession`: checks, then the session and its run written |
| `dispatch`, `workspace` | The run's goroutine starts; the folder is set up (the worktree made). Beside an agent that starts early, `workspace` is a span |
| `plan`, `resolve`, `start_slot` | The agent chosen, its program found, a start slot taken (ACP: 3 at once per agent) |
| `spawn` | The agent's process created |
| `initialize`, `authenticate` | The agent's handshake |
| `workspace_wait` | An agent started early waits for its folder |
| `session_new` / `session_resume` | Its own session: Codex `thread/start`, ACP `session/new` |
| `set_options`, `set_mode`, `proc_baseline` | The model and mode set; its child processes noted |
| `bind`, `baseline_wait`, `attach` | The agent written to the session; the wait for the baseline checkpoint (span `baseline_checkpoint`, taken beside the start) |
| `turn_send` | The message handed to the agent |
| `first_output` | Until its first text, thinking or tool |

Moments an agent tells of on the way are kept too, counted from the call (`at.…`): Claude's `cli_ready` (its `initialize` answered, which the start does not wait for), `turn_accepted` (Claude's `system/init`, Codex's `turn/started`), `model_stream` (the model's first event).

### Method

`hermeshd bench-start` (hidden) runs a machine of its own in a temporary folder, with the agents installed here and their real sign-ins, and starts sessions one after another: each a new agent process and one short turn ("Reply with the single word: ok"). It prints the median, minimum and maximum of every phase.

```bash
go build -o /tmp/hermeshd ./cmd/hermeshd && /tmp/hermeshd bench-start --repo . --models codex=gpt-6-luna --runs 5
```

`--repo` is cloned, so the worktrees are of a repository this size (2 813 files); `--in-place` and `--titles` (an agent titling each session beside its start, as the apps do) are the other cases. Codex's model is named because the one in `~/.codex/config.toml` is refused for this account.

### Baseline

Same machine as above; codex-cli 0.171.0, Claude Code 2.1.330 (`claude-opus-5-5`), agy; 5 new sessions each, a worktree per session; medians, in ms.

| | Codex | Claude | Antigravity |
|---|---|---|---|
| `StartSession` (`validate` + `commit`) | 16 | 15 | 15 |
| Worktree (`workspace`) | 579 | 569 | 533 |
| `spawn` | 3 | 3 | 1.5 |
| `initialize` | 149 (54–267) | not waited for; ready 0.63 s after `spawn` | 66 |
| `session_new` | 389 (208–833) | — | **2 148** (2 015–3 271) |
| `baseline_wait` | 210 (0–612) | **642** | 0 |
| `baseline_checkpoint`, beside the start | 659 | 648 | 436 |
| `turn_send` | 8 (7–294) | 0 | 2 |
| **The message is with the agent after** | **≈ 1.36 s** | **≈ 1.23 s** | **≈ 2.77 s** |
| `first_output`, after that | 6 373 | 8 854 | 3 377 |
| **Send to first output** | **8.1 s** | **10.1 s** | **6.6 s** |

Everything else (`dispatch`, `plan`, `resolve`, `bind`, `attach`, `proc_baseline`, `set_*`) is under 2 ms. The hermeshd installed here logged, from 3 to 23 November, the driver's part alone (`spawn` to its session): Antigravity p50 4.8 s, p90 8.7 s (62 starts); Codex p50 0.36–1.5 s.

### What the time is

- **Most of it is the agent waiting for its model.** Claude's CLI is ready 0.63 s after `spawn` and has the message at once, and the API's first event comes 8.6 s later; with `haiku` it is 5.5 s, so it is not the model thinking. Codex takes 6.7 s from `turn/started` to the model's first item. None of this is Hermesh's; whether it is the network path from this Mac or the services themselves was not looked into.
- **An agent's first session costs, a second in the same process does not.** Measured outside Hermesh: agy's first `session/new` 2.0–3.2 s, its second (another folder) 10 ms; waiting 5 s before the first does not make it faster. Codex's first `thread/start` 0.2–1.1 s, its second 10–20 ms. Hermesh starts one process per session, so every new session pays the first.
- **The baseline checkpoint hashes the whole worktree it was just made from.** `git add -A` right after `git worktree add` re-reads every file (the index is as new as the files, so git trusts none of its stat data): 450 ms here, against 52 ms a second later. The tree it writes is `HEAD^{tree}`, which one `rev-parse` gives in 6 ms. Claude's turn waits for it (`baseline_wait`); Codex's does when `thread/start` is quick.
- **The worktree is made before the agent is started**, 0.5 s of checkout here, though Codex's and ACP's handshakes need no folder (it is a parameter of `thread/start` and `session/new`).
- **`internal/kernel/vcs` lost what section 3 gained** in `internal/machine/workspace.go`: it runs `/usr/bin/git` (the xcrun shim, 11.8 ms a call against 5.9 ms for git itself) from hermeshd instead of the spawn helpers, about 15 calls per start; `PrepareWorktree` holds a lock per repository (finding 1) and runs `git worktree prune` and `add`, which read every worktree (finding 9; the owner's repository has 99).

### First round (the same day)

Everything under "What the time is" but the agent kept ready:

- **The baseline checkpoint of a worktree made just now is its commit's tree** (`vcs.CaptureNewWorktreeCheckpoint`): one `rev-parse`, and the same ref kept. A worktree that was there already, and a session in the folder itself, are hashed as before.
- **`kernel/vcs` runs git itself, through the spawn helpers**, as `machine/workspace.go` does. `git worktree prune` runs only when an add failed. The lock per repository is a lock per worktree: a session's folder is asked for from several places at once (a test of the machine's found each clearing what the other was making), and different sessions' worktrees are made side by side, a try that lost one of git's own locks made again.
- **`checkout.workers=2`** for `git worktree add`. Measured with git on this repository, medians of three, in seconds:

  | Worktrees at once | 1 worker | 2 workers | 4 workers | One after another (the lock, before) |
  |---|---|---|---|---|
  | 1 | 0.58 | 0.43 | 0.45 | 0.58 |
  | 4 | 1.00 | 1.00 | 1.16 | 3.05 |
  | 8 | 2.94 | 2.25 | 4.52 | 6.05 |

  Eight at once are not eight times as fast as one: APFS again (section 5).
- **Codex and Antigravity start beside their worktree** (`runtime.EarlyStarter`): the kernel makes the worktree's folder, empty, and the agent's process starts in it and is greeted while git checks the files out into that same folder; the driver waits (`StartSpec.WorkdirReady`) before `thread/start` or `session/new`. Checked with both: a session started so answers with the codeword of the worktree's `AGENTS.md` and with the worktree as its folder. Other ACP agents start as before until each is checked (`acp.Agent.EarlyStart`): one that reads its folder as its process starts would find it empty. Claude takes its folder and its message as it starts, so it cannot.
- Not done: writing a worktree's metadata directly, as `machine/workspace.go` does. `git worktree add` reads every worktree, 15 ms with none and 58 ms with 145 (`--no-checkout`), which is not worth a second layout of git's files here.

The build before and the build after, one right after the other (5 new sessions each; the Mac was busy, load 17–29, so both are slower than the baseline above); medians, in ms:

| | Codex | Claude | Antigravity |
|---|---|---|---|
| `validate` | 15 → 7 | 14 → 6 | 14 → 6 |
| Worktree | 520 → 379 | 513 → 369 | 528 → 379 |
| `baseline_checkpoint` | 648 → 20 | 635 → 20 | 654 → 20 |
| `baseline_wait` | 0 → 0 | 631 → 17 | 0 → 0 |
| `initialize`, now beside the worktree | 131 → 57 | — | 68 → 71 |
| **Hermesh's own, to the message handed over** | **688 → 387 (−44%)** | **1 176 → 396 (−66%)** | **618 → 389 (−37%)** |
| with the agent's `session_new` and `turn_send` | 1 392 → 1 179 | 1 176 → 396 | 3 380 → 2 553 |
| `turn_accepted`, from the call | 1 394 → 1 181 | 1 857 → 1 022 | — |

Against what was expected: the checkpoint and the worktree gave more (0.63 s and 0.15 s a session; four sessions' worktrees at once 3.05 s → 1.0 s). Starting beside the worktree gave less, 0.06–0.13 s and not 0.2–0.5 s: the handshake is short, and what is long, the agent's first session, needs the folder. What is left is the worktree's checkout (0.37 s) and the agent's own `session_new`; Send to first output did not move beyond its noise, as the model's wait is 4–9 s of it.

### Next

1. An agent process kept ready per agent (spawned, `initialize`d, its first session made in a spare folder), handed to the next new session: Antigravity −2.2 s, Codex −0.5 s. To settle first: a session's own environment (`TMPDIR`, `ExtraEnv`), a sign-in that changed meanwhile, what a spare costs idle.
2. The other ACP agents checked for `EarlyStart`.
3. A worktree made before it is asked for, for the 0.37 s of checkout (copying one with `cp -c -R` took as long as checking it out, 0.46 s).

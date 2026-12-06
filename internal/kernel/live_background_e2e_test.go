package kernel

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/acp"
	"github.com/hermeshai/hermesh/internal/runtime/claude"
	"github.com/hermeshai/hermesh/internal/runtime/codex"
)

// TestLiveBackgroundTasksRealProviders runs real end-to-end user queries that
// spawn multiple background shell tasks against installed Agent Provider CLIs
// (e.g. qoder, qoder-cn, claude, codex) when HERMESH_LIVE_BG_E2E is set.
// Example:
//
//	HERMESH_LIVE_BG_E2E=qoder,claude,codex go test -v ./internal/kernel -run TestLiveBackgroundTasksRealProviders
func TestLiveBackgroundTasksRealProviders(t *testing.T) {
	rawTargets := strings.TrimSpace(os.Getenv("HERMESH_LIVE_BG_E2E"))
	if rawTargets == "" {
		t.Skip("set HERMESH_LIVE_BG_E2E (e.g. qoder,qoder-cn,claude,codex) to run live provider background task E2E")
	}
	var targets []string
	for _, part := range strings.Split(rawTargets, ",") {
		if p := strings.TrimSpace(part); p != "" {
			targets = append(targets, p)
		}
	}

	pathEnv := strings.Join([]string{
		filepath.Join(os.Getenv("HOME"), ".local", "bin"),
		"/opt/homebrew/bin",
		"/usr/local/bin",
		os.Getenv("PATH"),
	}, string(os.PathListSeparator))

	for _, target := range targets {
		target := target
		t.Run(target, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()

			eng, err := Open(Config{
				DataDir:   t.TempDir(),
				MachineID: "m_live_bg",
				Drivers: map[string]runtime.Driver{
					"acp":    acp.NewDriver(pathEnv),
					"claude": claude.NewDriver(pathEnv),
					"codex":  codex.NewDriver(pathEnv),
				},
				IdleTTL: 10 * time.Minute,
			})
			if err != nil {
				t.Fatalf("Open engine: %v", err)
			}
			defer eng.Close()

			repo := initGitProject(t)
			scriptA := "import time, sys\ntime.sleep(2.1)\nprint('PDF_EXTRACT_DONE: 140 files in 2.10s')\nsys.stdout.flush()\n"
			scriptB := "import time, sys\ntime.sleep(3.4)\nprint('REGRESSION_SUITE_DONE: 264 specs passed in 3.40s')\nsys.stdout.flush()\n"
			if err := os.WriteFile(filepath.Join(repo, "extract_pdfs.py"), []byte(scriptA), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(repo, "run_regression.py"), []byte(scriptB), 0o644); err != nil {
				t.Fatal(err)
			}

			if err := eng.SyncWorkspace("liveproj", repo, "main", identityv1.Workspace_WORKSPACE_IN_PLACE, "Live BG Repo", nil); err != nil {
				t.Fatalf("SyncWorkspace: %v", err)
			}
			owner := OwnerPrincipal("dev_owner", "Owner")
			var chosenModel string
			if target == "codex" {
				if info := codex.NewDriver(pathEnv).Discover(ctx); len(info.Models) > 0 {
					chosenModel = info.Models[0].ID
				} else {
					chosenModel = "gpt-5.6-luna"
				}
			}

			prompt := strings.Join([]string{
				"请在同一轮里立即并发启动以下两个后台 Shell 任务（必须显式开启后台运行模式，例如 Bash/命令工具的 run_in_background=true 或 background=true，严禁在单条命令里用 & 拼接，也不要前台同步执行）：",
				"1) 执行命令：`python3 extract_pdfs.py`",
				"2) 执行命令：`python3 run_regression.py`",
				"启动这两个后台任务后，请简短告知已启动，如果收到后台完成通知再一句话总结结果，不要做任何其他文件读写操作。",
			}, "\n")

			tLaunch := time.Now()
			started, err := eng.StartSession(ctx, owner, &sessionv1.StartSessionRequest{
				ProjectId:      "liveproj",
				RuntimeMode:    identityv1.RuntimeMode_RUNTIME_MODE_FULL_ACCESS,
				ModelSelection: &sessionv1.ModelSelection{InstanceId: target, Model: chosenModel},
				InitialPrompt:  prompt,
			})
			if err != nil {
				t.Fatalf("StartSession(%s): %v", target, err)
			}
			sid := started.Session.SessionId
			t.Logf("[%s] Started live session %s", target, sid)

			// Poll session state & log live transitions of BackgroundTasks until session settles to IDLE
			// AND all launched background tasks settle to terminal status.
			seenRunning := map[string]bool{}
			lastSnap := ""
			deadline := time.Now().Add(2 * time.Minute)
			var settledProj *sessionv1.SessionProjection
			for time.Now().Before(deadline) {
				proj, gErr := eng.GetSession(ctx, owner, sid)
				if gErr == nil && proj != nil {
					var summaryParts []string
					allDone := len(proj.BackgroundTasks) > 0
					for _, bt := range proj.BackgroundTasks {
						if bt.Status == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING {
							seenRunning[bt.TaskId] = true
							allDone = false
						}
						var dur time.Duration
						if bt.StartedAt != nil && bt.CompletedAt != nil {
							dur = bt.CompletedAt.AsTime().Sub(bt.StartedAt.AsTime())
						}
						summaryParts = append(summaryParts, fmt.Sprintf("%s(%s status=%s dur=%v summary=%q)",
							bt.TaskId, bt.Command, bt.Status.String(), dur.Round(10*time.Millisecond), bt.Summary))
					}
					snap := fmt.Sprintf("sess=%s phase=%q bg=[%s]",
						proj.Session.Status.String(),
						proj.Session.GetProgress().GetPhase(),
						strings.Join(summaryParts, "; "))
					if snap != lastSnap {
						t.Logf("[%s +%v] %s", target, time.Since(tLaunch).Round(10*time.Millisecond), snap)
						lastSnap = snap
					}
					if len(proj.Runs) > 0 && proj.Runs[len(proj.Runs)-1].Status == sessionv1.RunStatus_RUN_STATUS_FAILED {
						t.Fatalf("[%s] run failed: %+v (runs=%+v)", target, proj.Session, proj.Runs)
					}
					if proj.Session.Status == sessionv1.SessionStatus_SESSION_STATUS_IDLE && allDone {
						settledProj = proj
						break
					}
				}
				time.Sleep(150 * time.Millisecond)
			}

			if settledProj == nil {
				proj, _ := eng.GetSession(ctx, owner, sid)
				t.Fatalf("[%s] timed out waiting for session IDLE + background tasks settled; final=%+v bg=%+v items=%d",
					target, proj.GetSession(), proj.GetBackgroundTasks(), len(proj.GetItems()))
			}

			// Acid test: sleep 6 FULL SECONDS of idle time, then reap/close the live provider session
			// (simulating the exact "user came back 40m / 3h49m later or closed session" trigger!).
			t.Logf("[%s] Sleeping 6s idle before forcing session reap to verify durations NEVER inflate and status NEVER turns STOPPED...", target)
			time.Sleep(6 * time.Second)
			eng.sup.ReapIdle(time.Now().Add(24 * time.Hour))

			afterProj, err := eng.GetSession(ctx, owner, sid)
			if err != nil {
				t.Fatalf("GetSession after reap: %v", err)
			}
			if len(afterProj.BackgroundTasks) < 2 {
				t.Fatalf("[%s] expected at least 2 background tasks recorded, got %d: %+v",
					target, len(afterProj.BackgroundTasks), afterProj.BackgroundTasks)
			}
			for _, bt := range afterProj.BackgroundTasks {
				dur := bt.CompletedAt.AsTime().Sub(bt.StartedAt.AsTime())
				t.Logf("[%s FINAL] task_id=%s title=%q cmd=%q status=%s exit_code=%d has_exit=%v duration=%v summary=%q output_tail=%q",
					target, bt.TaskId, bt.Title, bt.Command, bt.Status.String(),
					bt.GetExitCode(), bt.ExitCode != nil, dur.Round(10*time.Millisecond), bt.Summary, strings.TrimSpace(bt.OutputTail))
				if bt.Status != sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED {
					t.Errorf("[%s] task %s (%s) status = %s, want BACKGROUND_TASK_STATUS_COMPLETED (summary=%q)",
						target, bt.TaskId, bt.Command, bt.Status, bt.Summary)
				}
				// Each script runs ~2.1s or ~3.4s; even with shell/transcript flush overhead it must be well below
				// the +6s post-completion idle wait (i.e. < 8.5s, never inflated by session close!).
				if dur <= 0 || dur > 9*time.Second {
					t.Errorf("[%s] task %s (%s) duration = %v, expected真实执行耗时 (~2s-5s), NOT inflated!",
						target, bt.TaskId, bt.Command, dur)
				}
			}
		})
	}
}

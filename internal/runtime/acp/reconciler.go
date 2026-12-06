package acp

import (
	"fmt"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

// acpSidecarReconciler decouples provider-specific out-of-band completion stores
// (such as Antigravity's .system_generated/messages and Qoder/Claude JSONL
// transcripts) from the core ACP protocol state machine.
type acpSidecarReconciler interface {
	canWatchLocked(s *session) bool
	reconcileLocked(s *session) []runtime.Event
}

type antigravitySidecarReconciler struct{}

func (antigravitySidecarReconciler) canWatchLocked(s *session) bool {
	return s.canWatchAntigravityMessagesLocked()
}

func (antigravitySidecarReconciler) reconcileLocked(s *session) []runtime.Event {
	return s.syncAntigravityCompletionsLocked()
}

type transcriptSidecarReconciler struct{}

func (transcriptSidecarReconciler) canWatchLocked(s *session) bool {
	return s.canWatchTranscriptTasksLocked()
}

func (transcriptSidecarReconciler) reconcileLocked(s *session) []runtime.Event {
	return s.syncTranscriptCompletionsLocked()
}

var defaultACPSidecarReconcilers = []acpSidecarReconciler{
	antigravitySidecarReconciler{},
	transcriptSidecarReconciler{},
}

func (s *session) canWatchSidecarsLocked() bool {
	for _, r := range defaultACPSidecarReconcilers {
		if r.canWatchLocked(s) {
			return true
		}
	}
	return false
}

func (s *session) reconcileSidecarsLocked() []runtime.Event {
	var out []runtime.Event
	for _, r := range defaultACPSidecarReconcilers {
		if evs := r.reconcileLocked(s); len(evs) > 0 {
			out = append(out, evs...)
		}
	}
	return out
}

func (d *Driver) osProcDiscoveryWait() time.Duration {
	if d != nil && d.OSProcDiscoveryWait > 0 {
		return d.OSProcDiscoveryWait
	}
	return 600 * time.Millisecond
}

func (d *Driver) osProcSettleGrace() time.Duration {
	if d != nil && d.OSProcSettleGrace > 0 {
		return d.OSProcSettleGrace
	}
	return 450 * time.Millisecond
}

// startACPProcWatch attaches cross-platform OS process-tree monitoring
// (Darwin kqueue EVFILT_PROC, Linux pidfd_open + /proc, Windows JobObject +
// WaitForSingleObject) to a local COMMAND or DAEMON background task.
// When the task's OS process subtree exits and no protocol/sidecar event has
// settled the task within OSProcSettleGrace, it settles automatically with the
// exact OS exit timestamp.
func (s *session) startACPProcWatch(taskID, command string, isDaemon bool, preExisting map[int]int64) {
	if s.proc == nil || taskID == "" {
		return
	}
	if isDaemon {
		s.proc.SnapshotDaemonBaseline()
	}
	s.proc.WatchTaskProcess(s.sessionCtx, runtime.TaskProcessWatchSpec{
		Command:       command,
		PreExisting:   preExisting,
		DiscoveryWait: s.drv.osProcDiscoveryWait(),
		ProtocolGrace: s.drv.osProcSettleGrace(),
		IsStillActive: func() bool {
			if !s.Alive() {
				return false
			}
			s.mu.Lock()
			bg := s.bgTasks[taskID]
			active := bg != nil && bg.running
			s.mu.Unlock()
			return active
		},
		OnExited: func(outcome runtime.ProcExitOutcome) {
			if !s.Alive() {
				return
			}
			s.mu.Lock()
			evs := s.reconcileSidecarsLocked()
			bg := s.bgTasks[taskID]
			if bg != nil && bg.running {
				if bg.logPath != "" {
					if tail, _, _, err := readFileTailUTF8(bg.logPath, 16384); err == nil && tail != "" {
						bg.output = tail
					}
				}
				bg.running = false
				bgStatus := sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED
				exitCode := int32(0)
				if outcome.HasExitCode && outcome.ExitCode != 0 {
					bgStatus = sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED
					exitCode = outcome.ExitCode
				}
				summary := fmt.Sprintf("Completed (exit code %d)", exitCode)
				if bgStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED {
					summary = fmt.Sprintf("Failed (exit code %d)", exitCode)
				}
				if tst := s.tools[bg.itemID]; tst != nil {
					if bgStatus == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED {
						tst.status = "failed"
					} else {
						tst.status = "completed"
					}
					if bg.output != "" {
						tst.output = bg.output
					}
				}
				kept, _ := runtime.KeepOutput(bg.output)
				evs = append(evs,
					runtime.Event{
						Kind:                  runtime.EventBackgroundTask,
						TaskID:                bg.taskID,
						ItemID:                bg.itemID,
						ToolName:              bg.title,
						Command:               bg.command,
						Output:                bg.output,
						Text:                  summary,
						ExitCode:              exitCode,
						HasExitCode:           true,
						BackgroundKind:        bg.kind,
						BackgroundStatus:      bgStatus,
						BackgroundStopScope:   bg.stopScope,
						BackgroundAwaited:     bg.awaited,
						BackgroundCompletedAt: outcome.ExitedAt,
					},
					runtime.Event{
						Kind:        runtime.EventToolCompleted,
						ItemID:      bg.itemID,
						ToolName:    bg.title,
						Command:     bg.command,
						ExitCode:    exitCode,
						HasExitCode: true,
						Output:      kept,
					},
				)
			}
			finishMerge := s.awaitingMerge && !s.inPrompt && !s.hasRunningAwaitedBgLocked()
			s.mu.Unlock()

			for _, ev := range evs {
				s.emit(ev)
			}
			if finishMerge {
				s.finishDeferredPrompt()
			}
		},
	})
}

func (s *session) hasLiveTaskProcessMatching(cmd string) bool {
	return s.proc != nil && s.proc.HasLiveTaskMatching(cmd)
}

// settleStaleOpenLoopTasksLocked reconciles open-loop Awaited tasks from an
// earlier turn when a new user turn starts on an ACP provider that has no
// sidecar completion store and no live matching child OS process, anchoring
// CompletedAt to the task's last real activity timestamp instead of hours later.
func (s *session) settleStaleOpenLoopTasksLocked(now time.Time) []runtime.Event {
	if s.resolveTranscriptPathLocked() != "" || s.defaultAntigravityMessagesDir() != "" {
		return nil
	}
	var out []runtime.Event
	for _, bg := range s.bgTasks {
		if bg == nil || !bg.running || !bg.awaited || !bg.asyncLaunch || bg.launchedTurn >= s.turnSeq {
			continue
		}
		if bg.messagesDir() != "" || (s.agyMessagesDir != "" && bg.agentID != "") {
			continue
		}
		if bg.kind == sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_SCHEDULE && bg.maxTriggers == 0 {
			continue
		}
		if !bg.expiresAt.IsZero() && now.Before(bg.expiresAt) {
			continue
		}
		if s.terminals[bg.taskID] != nil || s.agentTerms[bg.taskID] != nil {
			continue
		}
		if (bg.kind == sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_COMMAND ||
			bg.kind == sessionv1.BackgroundTaskKind_BACKGROUND_TASK_KIND_DAEMON) &&
			s.hasLiveTaskProcessMatching(bg.command) {
			continue
		}
		bg.running = false
		if tst := s.tools[bg.itemID]; tst != nil {
			tst.status = "completed"
		}
		completedAt := bg.lastActivityAt
		if completedAt.IsZero() {
			completedAt = now
		}
		kept, _ := runtime.KeepOutput(bg.output)
		out = append(out,
			runtime.Event{
				Kind:                  runtime.EventBackgroundTask,
				TaskID:                bg.taskID,
				ItemID:                bg.itemID,
				ToolName:              bg.title,
				Command:               bg.command,
				Output:                bg.output,
				ExitCode:              0,
				HasExitCode:           true,
				BackgroundKind:        bg.kind,
				BackgroundStatus:      sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED,
				BackgroundStopScope:   bg.stopScope,
				BackgroundAwaited:     bg.awaited,
				BackgroundCompletedAt: completedAt,
			},
			runtime.Event{
				Kind:        runtime.EventToolCompleted,
				ItemID:      bg.itemID,
				ToolName:    bg.title,
				Command:     bg.command,
				ExitCode:    0,
				HasExitCode: true,
				Output:      kept,
			},
		)
	}
	return out
}

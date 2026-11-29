package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel"
	"github.com/hermeshai/hermesh/internal/machine"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/spawn"
)

// startBenchCommand measures what starting a new session costs, phase by
// phase, with the agents installed here (docs/perf.md §6): a machine of its
// own in a temporary folder starts sessions one after another, each with a
// new agent process and one short turn, and reads the kernel's start
// timelines. It spends a few model requests per agent.
func startBenchCommand() *cobra.Command {
	var agents []string
	var models map[string]string
	var runs int
	var repo, prompt, jsonOut string
	var inPlace, titles bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:    "bench-start",
		Short:  "Measure each phase of starting a new session with the agents installed here",
		Args:   cobra.NoArgs,
		Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runStartBench(cmd.Context(), cmd.OutOrStdout(), startBench{agents: agents, models: models, runs: runs, repo: repo, prompt: prompt, jsonOut: jsonOut, inPlace: inPlace, titles: titles, timeout: timeout})
		},
	}
	cmd.Flags().StringSliceVar(&agents, "agents", []string{"codex", "claude", "antigravity"}, "agents to start sessions with")
	cmd.Flags().StringToStringVar(&models, "models", nil, "an agent's model, as agent=model (default: the agent's own)")
	cmd.Flags().IntVar(&runs, "runs", 5, "sessions per agent")
	cmd.Flags().StringVar(&repo, "repo", "", "repository to work in, cloned into the temporary folder (default: a small new one)")
	cmd.Flags().StringVar(&prompt, "prompt", "Reply with the single word: ok", "each session's message")
	cmd.Flags().BoolVar(&inPlace, "in-place", false, "work in the folder itself instead of a worktree per session")
	cmd.Flags().BoolVar(&titles, "titles", false, "let sessions be titled by an agent, as the apps' are (a second agent process beside each start)")
	cmd.Flags().DurationVar(&timeout, "timeout", 3*time.Minute, "longest a session's turn may take")
	cmd.Flags().StringVar(&jsonOut, "json", "", "write every run's numbers to this file")
	return cmd
}

type startBench struct {
	agents                []string
	models                map[string]string
	runs                  int
	repo, prompt, jsonOut string
	inPlace, titles       bool
	timeout               time.Duration
}

// startRun is one session's start: the kernel's timeline, and what a
// subscriber saw.
type startRun struct {
	Agent  string                   `json:"agent"`
	Run    int                      `json:"run"`
	Start  string                   `json:"start,omitempty"`
	Error  string                   `json:"error,omitempty"`
	Phases []string                 `json:"phases,omitempty"` // in order
	Took   map[string]time.Duration `json:"took,omitempty"`   // phases, spans, moments ("at …"), and rpc, total, turn
}

// timelineLog keeps the kernel's "run start timeline" lines by session.
type timelineLog struct {
	slog.Handler
	mu  *sync.Mutex
	got map[string]*startRun
}

func (h timelineLog) timeline(session string) *startRun {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.got[session]
}

func (h timelineLog) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelInfo }
func (h timelineLog) WithAttrs(as []slog.Attr) slog.Handler {
	h.Handler = h.Handler.WithAttrs(as)
	return h
}
func (h timelineLog) WithGroup(name string) slog.Handler {
	h.Handler = h.Handler.WithGroup(name)
	return h
}
func (h timelineLog) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == "run start timeline" {
		run := &startRun{Took: map[string]time.Duration{}}
		var session string
		r.Attrs(func(a slog.Attr) bool {
			switch a.Key {
			case "session":
				session = a.Value.String()
			case "start":
				run.Start = a.Value.String()
			case "total":
				run.Took["total"] = a.Value.Duration()
			case "phases", "spans", "at":
				for _, p := range a.Value.Group() {
					key := p.Key
					if a.Key == "at" {
						key = "at " + key
					}
					run.Took[key] = p.Value.Duration()
					if a.Key == "phases" {
						run.Phases = append(run.Phases, key)
					}
				}
			}
			return true
		})
		h.mu.Lock()
		h.got[session] = run
		h.mu.Unlock()
	}
	if !h.Handler.Enabled(ctx, r.Level) {
		return nil
	}
	return h.Handler.Handle(ctx, r)
}

func runStartBench(ctx context.Context, out io.Writer, b startBench) error {
	tmp, err := os.MkdirTemp("", "hermesh-bench-start-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	repo := filepath.Join(tmp, "repo")
	git := func(dir string, args ...string) error {
		c := exec.CommandContext(ctx, "git", args...)
		c.Dir = dir
		if o, err := c.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, o)
		}
		return nil
	}
	if b.repo != "" {
		if err := git(tmp, "clone", "-q", "--local", b.repo, repo); err != nil {
			return err
		}
	} else {
		os.MkdirAll(repo, 0o755)
		os.WriteFile(filepath.Join(repo, "README.md"), []byte("# bench\n"), 0o644)
		for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"-c", "user.name=bench", "-c", "user.email=bench@localhost", "commit", "-q", "-m", "init"}} {
			if err := git(repo, args...); err != nil {
				return err
			}
		}
	}
	branch, err := exec.CommandContext(ctx, "git", "-C", repo, "symbolic-ref", "--short", "HEAD").Output()
	if err != nil {
		return fmt.Errorf("the repository's branch: %w", err)
	}

	logs := timelineLog{Handler: slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}), mu: &sync.Mutex{}, got: map[string]*startRun{}}
	if exe, err := os.Executable(); err == nil && spawn.Supported {
		defer rt.ConfigureSpawnHelperPool(spawnHelpers, func() (*spawn.Helper, error) { return spawn.StartHelper(exe, "spawn-helper") })()
	}
	n, err := machine.Open(machine.Config{DataDir: filepath.Join(tmp, "machine"), AllowUnpaired: true, Logger: slog.New(logs)})
	if err != nil {
		return err
	}
	defer n.Close()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go n.Run(ctx)
	checkAt := time.Now()
	<-n.Local().CheckAgents()
	fmt.Fprintf(out, "agents checked in %s\n", time.Since(checkAt).Round(time.Millisecond))

	eng, owner := n.Sessions(), kernel.OwnerPrincipal("owner", "Owner")
	mode := identityv1.Workspace_WORKSPACE_WORKTREE
	if b.inPlace {
		mode = identityv1.Workspace_WORKSPACE_IN_PLACE
	}
	if err := eng.SyncWorkspace("bench", repo, strings.TrimSpace(string(branch)), mode, "", nil); err != nil {
		return err
	}

	var all []*startRun
	for _, agent := range b.agents {
		for i := range b.runs {
			run := &startRun{Agent: agent, Run: i + 1}
			all = append(all, run)
			req := &sessionv1.StartSessionRequest{
				CommandId:      fmt.Sprintf("bench-%s-%d-%d", agent, i, time.Now().UnixNano()),
				ProjectId:      "bench",
				InitialPrompt:  b.prompt,
				ModelSelection: &sessionv1.ModelSelection{InstanceId: agent, Model: b.models[agent]},
			}
			if !b.titles {
				req.Title = "Start bench"
			}
			t0 := time.Now()
			res, err := eng.StartSession(ctx, owner, req)
			rpc := time.Since(t0)
			if err != nil {
				run.Error = err.Error()
				fmt.Fprintf(out, "%s %d: %v\n", agent, i+1, err)
				break // the agent is not usable here
			}
			id := res.GetSession().GetSessionId()
			turnCtx, cancel := context.WithTimeout(ctx, b.timeout)
			var runErr, reply string
			err = eng.SubscribeSession(turnCtx, owner, id, 0, func(ev *sessionv1.SessionEvent) error {
				if r := ev.GetRun(); r.GetErrorMessage() != "" {
					runErr = r.GetErrorMessage()
				}
				reply = cmp.Or(ev.GetSession().GetProgress().GetLastMessageExcerpt(), reply)
				switch ev.GetSession().GetStatus() {
				case sessionv1.SessionStatus_SESSION_STATUS_IDLE, sessionv1.SessionStatus_SESSION_STATUS_CRASHED, sessionv1.SessionStatus_SESSION_STATUS_WAITING_INPUT:
					return io.EOF
				}
				return nil
			})
			cancel()
			turn := time.Since(t0)
			if err != nil && !errors.Is(err, io.EOF) {
				runErr = cmp.Or(runErr, err.Error())
			}
			// A turn that failed before its first output has its timeline once its run has ended.
			for wait := 0; wait < 100 && logs.timeline(id) == nil; wait++ {
				time.Sleep(20 * time.Millisecond)
			}
			if got := logs.timeline(id); got != nil {
				run.Start, run.Phases, run.Took = got.Start, got.Phases, got.Took
			} else {
				run.Took = map[string]time.Duration{}
			}
			run.Took["rpc"], run.Took["turn"], run.Error = rpc, turn, runErr
			fmt.Fprintf(out, "%s %d: first output after %s, turn %s: %q %s\n", agent, i+1, run.Took["total"].Round(time.Millisecond), turn.Round(time.Millisecond), reply, runErr)
			_ = eng.DeleteSession(ctx, owner, id) // ends its agent: the next start is a new process
		}
	}

	if b.jsonOut != "" {
		if j, err := json.MarshalIndent(all, "", "  "); err == nil {
			if err := os.WriteFile(b.jsonOut, j, 0o644); err != nil {
				return err
			}
		}
	}
	for _, agent := range b.agents {
		var ok []*startRun
		for _, r := range all {
			if r.Agent == agent && r.Error == "" && len(r.Phases) > 0 {
				ok = append(ok, r)
			}
		}
		if len(ok) == 0 {
			continue
		}
		// Phases in the order of the first run that has each; then what was measured beside them.
		var names []string
		for _, r := range ok {
			for _, p := range r.Phases {
				if !slices.Contains(names, p) {
					names = append(names, p)
				}
			}
		}
		first := len(names)
		for _, r := range ok {
			for k := range r.Took {
				if !slices.Contains(names, k) {
					names = append(names, k)
				}
			}
		}
		slices.Sort(names[first:])
		fmt.Fprintf(out, "\n%s (%d runs, start: %s)\n%-22s %9s %9s %9s %9s\n", agent, len(ok), ok[0].Start, "phase", "median", "min", "max", "run 1")
		for i, name := range names {
			if i == first {
				fmt.Fprintln(out, "  beside the phases (at: since the request):")
			}
			var ds []time.Duration
			for _, r := range ok {
				ds = append(ds, r.Took[name])
			}
			run1 := ds[0]
			slices.Sort(ds)
			fmt.Fprintf(out, "%-22s %9s %9s %9s %9s\n", name, ms(ds[len(ds)/2]), ms(ds[0]), ms(ds[len(ds)-1]), ms(run1))
		}
	}
	return nil
}

func ms(d time.Duration) string { return fmt.Sprintf("%.1fms", float64(d)/float64(time.Millisecond)) }

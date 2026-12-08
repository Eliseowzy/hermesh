// Command hermeshd is the Hermesh daemon: it runs an execution machine (the machine role)
// and, when bundled with Hermesh.app, the owner role behind the app.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // Windows has no zoneinfo to read: the days and hours of QueryWork need it

	"github.com/spf13/cobra"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/local/v1/localv1connect"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1/relayv1connect"
	"github.com/hermeshai/hermesh/internal/connaddr"
	"github.com/hermeshai/hermesh/internal/herlink"
	"github.com/hermeshai/hermesh/internal/localipc"
	"github.com/hermeshai/hermesh/internal/machine"
	"github.com/hermeshai/hermesh/internal/owner"
	"github.com/hermeshai/hermesh/internal/paths"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/runtime/acp"
	"github.com/hermeshai/hermesh/internal/runtime/scripted"
	"github.com/hermeshai/hermesh/internal/service"
	"github.com/hermeshai/hermesh/internal/shellenv"
	"github.com/hermeshai/hermesh/internal/spawn"
	"github.com/hermeshai/hermesh/internal/update"
	"github.com/hermeshai/hermesh/pkg/metrics"
	"github.com/hermeshai/hermesh/pkg/rlimit"
)

var logOut io.Writer = os.Stderr

// spawnHelpers is how many spawn helper processes run; each serves one
// spawn at a time, and four queued at 5000 sessions (bench/README.md).
var spawnHelpers = max(2, runtime.NumCPU()/2)

func logger(verbose bool) *slog.Logger {
	lvl := slog.LevelInfo
	if verbose {
		lvl = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(logOut, &slog.HandlerOptions{Level: lvl}))
}

// serveUntilStopped runs run in the background and serve until ctx ends,
// or serve fails and stop ends it, then waits for run to return. The owner
// role's run stops this computer's machine, and her with it: her has a
// process group of its own and would outlive hermeshd.
func serveUntilStopped(ctx context.Context, stop context.CancelFunc, run func(context.Context), serve func(context.Context) error) error {
	done := make(chan struct{})
	go func() {
		defer close(done)
		run(ctx)
	}()
	err := serve(ctx)
	stop()
	<-done
	return err
}

// openLogFile sends logs to <dataDir>/logs/hermeshd.log as well (launchd
// and SMAppService give the daemon no terminal).
func openLogFile(dataDir string) {
	dir := filepath.Join(dataDir, "logs")
	os.MkdirAll(dir, 0o700)
	path := filepath.Join(dir, "hermeshd.log")
	if st, err := os.Stat(path); err == nil && st.Size() > 20<<20 {
		os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		logOut = io.MultiWriter(os.Stderr, f)
	}
}

// logHint is how to read the log in this system's terminal: following it,
// or its last lines.
func logHint(path string, follow bool) string {
	switch {
	case runtime.GOOS == "windows" && follow:
		return `Get-Content -Wait "` + path + `"`
	case runtime.GOOS == "windows":
		return `Get-Content -Tail 50 "` + path + `"`
	case follow:
		return "tail -f " + path
	}
	return "tail " + path
}

// resolveMachineDir finds this user's active machine directory: the top-level
// <dataDir>/machine when present (headless / paired CLI machine), or else the
// active profile's machine inside <dataDir>/owner/profiles/<current>/machine
// (the desktop app's standalone or trusted-device machine).
func resolveMachineDir(dataDir string) string {
	top := filepath.Join(dataDir, "machine")
	if _, err := os.Stat(machine.KeyPath(top)); err == nil {
		return top
	}
	if cur, err := os.ReadFile(filepath.Join(dataDir, "owner", "current")); err == nil {
		if id := strings.TrimSpace(string(cur)); id != "" {
			prof := filepath.Join(dataDir, "owner", "profiles", id, "machine")
			if _, err := os.Stat(machine.KeyPath(prof)); err == nil {
				return prof
			}
		}
	}
	return top
}

func main() {
	if err := rootCommand().Execute(); err != nil {
		os.Exit(1)
	}
}

func rootCommand() *cobra.Command {
	var dataDir string
	var verbose bool
	root := &cobra.Command{Use: "hermeshd", Short: "Hermesh on a machine: runs coding agent sessions for your agents", SilenceUsage: true,
		Long: `hermeshd runs on each machine where coding agents (Claude Code, Codex) work
for your agents. It runs as the user you code as, in the background.

First time, the install script runs "hermeshd pair" for you. Afterwards:
  hermeshd doctor                   check everything, and what to fix
  hermeshd project add ~/code/app   let agents work in a folder
  hermeshd service status           is it running, and does it start at boot

A computer that runs no coding agents can approve instead: hermeshd device.`}
	root.PersistentFlags().StringVar(&dataDir, "data-dir", paths.DataDir(), "data directory")
	root.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "debug logging")

	var debugAddr string
	var maxSessions int
	var idleProcessTTL time.Duration
	var idleTimeout, toolTimeout, turnTimeout, retryDelay time.Duration
	var runFlagSet func(name string) bool // whether a `run` flag was given
	var workspaceMode, worktreesDir string
	machineConfig := func() machine.Config {
		lim := machine.DefaultLimits()
		if maxSessions > 0 {
			lim.MaxConcurrent = maxSessions
		}
		if idleProcessTTL > 0 {
			lim.IdleProcessTTL = idleProcessTTL
		}
		for _, o := range []struct {
			flag string
			v    time.Duration
			dst  *time.Duration
		}{{"idle-timeout", idleTimeout, &lim.IdleTimeout}, {"tool-timeout", toolTimeout, &lim.ToolTimeout}, {"turn-timeout", turnTimeout, &lim.TurnTimeout},
			{"retry-delay", retryDelay, &lim.RetryDelay}} {
			if runFlagSet != nil && runFlagSet(o.flag) {
				*o.dst = o.v
			}
		}
		wtDir := strings.TrimSpace(worktreesDir)
		if wtDir == "" {
			wtDir = strings.TrimSpace(os.Getenv("HERMESH_WORKTREES_DIR"))
		}
		if wtDir != "" {
			if abs, err := filepath.Abs(wtDir); err == nil {
				wtDir = abs
			}
		}
		her := herBin()
		return machine.Config{DataDir: filepath.Join(dataDir, "machine"), WorktreesDir: wtDir, Logger: logger(verbose), Discoverers: discoverers(), Limits: lim, WorkspaceMode: workspaceMode,
			HerBin: her, HerConsole: herConsole(her), HerExtensionHost: herExtensionHost(), NewHerLink: herlink.New,
			ScreenBin: screenBin(), ScreenArgs: strings.Fields(os.Getenv("HERMESH_SCREEN_ARGS")), TestBeforeHer: os.Getenv("HERMESH_TEST_BEFORE_HER") == "1"}
	}
	openMachine := func() (*machine.Machine, error) { return machine.Open(machineConfig()) }
	openActiveMachine := func() (*machine.Machine, error) {
		cfg := machineConfig()
		cfg.DataDir = resolveMachineDir(dataDir)
		return machine.Open(cfg)
	}

	var ownerMode, noMachine, supervise bool
	var socket string
	run := &cobra.Command{
		Use:   "run",
		Short: "Run the daemon in the foreground (used by launchd/systemd and the Hermesh app)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if supervise { // the Windows service: the daemon is a child of this process
				exe, err := os.Executable()
				if err != nil {
					return err
				}
				var args []string
				for _, a := range os.Args[1:] {
					if a != "--supervise" {
						args = append(args, a)
					}
				}
				return service.Supervise(dataDir, exe, args)
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			openLogFile(dataDir)
			log := logger(verbose)
			stopPower := startPowerGuard(ctx, dataDir, log)
			defer stopPower()
			startDaemonPerfLog(ctx, dataDir, log)
			if n := rlimit.RaiseNoFile(); n > 0 { // Windows has no such limit
				log.Info("open file limit", "soft", n)
			}
			switch reloading, err := service.ReloadOldJob(dataDir); {
			case err != nil:
				log.Warn("updating the service's launchd job", "err", err)
			case reloading:
				log.Info("launchd is loading the service's updated job")
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(time.Minute):
					log.Warn("launchd did not load the service's updated job; it applies at the next login")
				}
			}
			if exe, err := os.Executable(); err == nil && spawn.Supported {
				// Spawning from small helpers keeps agent start cost flat as this
				// process accumulates descriptors (see spawn.Helper); start them on
				// demand so an idle daemon pays for zero helper processes.
				closeHelpers := rt.ConfigureSpawnHelperPool(spawnHelpers, func() (*spawn.Helper, error) {
					h, err := spawn.StartHelper(exe, "spawn-helper")
					if err != nil {
						log.Warn("spawn helper unavailable", "err", err)
					}
					return h, err
				})
				defer closeHelpers()
			}
			if debugAddr != "" {
				go func() { log.Warn("debug server stopped", "err", metrics.Serve(debugAddr)) }()
			}
			// The background updater (docs/machine-updates.md): after an
			// update hermeshd stops, and its service starts the new program.
			var runCancel context.CancelFunc
			ctx, runCancel = context.WithCancel(ctx)
			defer runCancel()
			updMgr := update.NewManager(update.ManagerOptions{
				DataDir:         dataDir,
				Current:         machine.Version,
				Logger:          log,
				Restart:         runCancel,
				ForceSupervised: update.TestBuild() && os.Getenv("HERMESH_TEST_SUPERVISED") == "1",
			})
			updMgr.Start(ctx)
			autoUpdate := func(busy func() int) {
				if !service.Supervised(dataDir) {
					return
				}
				if _, err := update.Dir(); err != nil { // the Windows app's, which updates it
					return
				}
				go func() {
					if update.Background(ctx, dataDir, machine.Version, busy, log) {
						runCancel()
					}
				}()
			}
			if ownerMode {
				mcfg := machineConfig()
				mcfg.Updater = updMgr
				o, err := owner.Open(owner.Config{DataDir: filepath.Join(dataDir, "owner"), Logger: log, MachineConfig: mcfg, NoLocalMachine: noMachine})
				if err != nil {
					return err
				}
				if socket == "" {
					socket = paths.LocalAPI(dataDir)
				}
				if noMachine { // a Linux trusted device
					autoUpdate(func() int { return 0 })
				}
				log.Info("serving local API", "socket", socket)
				return serveUntilStopped(ctx, stop, o.Run, func(ctx context.Context) error { return o.ServeLocal(ctx, socket) })
			}
			cfg := machineConfig()
			cfg.SelfErase = true
			cfg.Updater = updMgr
			n, err := machine.Open(cfg)
			if err != nil {
				return err
			}
			autoUpdate(n.Busy)
			err = n.Run(ctx)
			n.Close()
			if errors.Is(err, machine.ErrErased) {
				return eraseMachine(dataDir, cfg)
			}
			return err
		},
	}
	run.Flags().BoolVar(&ownerMode, "owner", false, "run the owner role for the Hermesh app or a Linux trusted device (serves the local API)")
	run.Flags().StringVar(&socket, "socket", "", "local API socket path (owner role)")
	run.Flags().BoolVar(&noMachine, "no-machine", false, "with --owner: never run a machine here (a Linux trusted device)")
	run.Flags().StringVar(&debugAddr, "debug-addr", os.Getenv("HERMESH_DEBUG_ADDR"), "serve /metrics and /debug/pprof on this loopback address")
	run.Flags().BoolVar(&supervise, "supervise", false, "run the daemon as a child, and start it again whenever it exits but for a clean stop (Windows)")
	run.Flags().MarkHidden("supervise")
	run.Flags().IntVar(&maxSessions, "max-sessions", 0, "maximum concurrently running sessions; more wait queued (default: no limit)")
	run.Flags().StringVar(&workspaceMode, "workspace", "git", "git (worktree per session) or none (benchmarking only)")
	run.Flags().MarkHidden("workspace")
	run.Flags().StringVar(&worktreesDir, "worktrees-dir", "", "directory for session git worktrees (default: alongside cross-disk projects, or <data-dir>/machine/worktrees)")
	run.Flags().DurationVar(&idleProcessTTL, "idle-process-ttl", 0, "stop an idle session's agent process after this long (default 10m)")
	run.Flags().DurationVar(&idleTimeout, "idle-timeout", 0, "stop a turn whose agent writes nothing for this long while no tool runs (default 15m; 0: never)")
	run.Flags().DurationVar(&toolTimeout, "tool-timeout", 0, "stop a turn whose agent writes nothing for this long while a tool runs (default 2h; 0: never)")
	run.Flags().DurationVar(&turnTimeout, "turn-timeout", 0, "stop a turn that runs longer than this even while it makes progress (default: no limit)")
	run.Flags().DurationVar(&retryDelay, "retry-delay", 0, "a turn stopped by a rate limit or a model at capacity goes on by itself after this long, then 4 and 10 times as long, before it fails (default 30s; 0: it fails at once)")
	runFlagSet = run.Flags().Changed

	var name string
	var noService, yes bool
	pair := &cobra.Command{
		Use:     "pair [center URL | connection address]",
		Aliases: []string{"login"},
		Short:   "Pair this machine with your Hermesh: shows a code to scan with Hermesh on your iPhone or Mac",
		Long: `Pair this machine with your Hermesh. With no argument it uses the official
service (or $HERMESH_CENTER): scan the code it shows with Hermesh on your
iPhone, or enter it in the app, then type here the two digits your device
shows. With a connection address (relay.example.com/o_…) the request goes
to that owner's devices by itself. Then it installs the background service.`,
		Example: `  hermeshd pair
  hermeshd pair connect.hermesh.io/o_abc… --name build-box`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var arg string
			if len(args) > 0 {
				arg = args[0]
			}
			address := connaddr.Center(arg)
			// Run again on a paired machine whose owner is still there (the
			// install command, updating): start the service on this program.
			_, wantOwner, _ := connaddr.ParseAny(address)
			if c, running, err := machineCheck(cmd.Context(), filepath.Join(dataDir, "machine"), openMachine); err == nil && c.Paired && (wantOwner == "" || wantOwner == c.OwnerID) &&
				!machine.OwnerGone(cmd.Context(), http.DefaultClient, c.RelayURL, c.OwnerID) {
				fmt.Printf("This machine is already paired as %q.\n", c.Name)
				switch {
				case service.Running():
					if err := service.Restart(); err != nil {
						return err
					}
					fmt.Println("✓ The service restarted on Hermesh", machine.Version)
				case running:
					fmt.Println("hermeshd runs by hand here: restart it to use Hermesh", machine.Version)
				case !noService:
					bin, _ := os.Executable()
					switch err := service.Install(bin, dataDir, filepath.Join(dataDir, "logs")); {
					case errors.Is(err, service.ErrNoSystemd):
						fmt.Println("No background service:", err)
					case err != nil:
						return err
					default:
						fmt.Println("✓ Background service on, Hermesh", machine.Version)
					}
				}
				return nil
			}
			n, err := openMachine()
			restart := false
			if err != nil && service.Installed() {
				// Pairing again (e.g. after the owner identity was reset):
				// the running service holds the data directory.
				fmt.Println("Stopping the background service to pair this machine…")
				if uerr := service.Uninstall(); uerr == nil {
					restart = true
					n, err = openMachine()
				}
			}
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if err := n.Pair(ctx, address, name, os.Stdout, machine.PairOptions{Digits: machine.TerminalDigits(os.Stdout), TrustClaim: yes, QR: machine.IsTerminal(os.Stdout)}); err != nil {
				n.Close()
				return err
			}
			infos := n.Discover(ctx)
			n.Close()
			var noServiceWhy error // said last, where it is seen
			pid, up := 0, false
			if !noService || restart {
				bin, _ := os.Executable()
				switch err := service.Install(bin, dataDir, filepath.Join(dataDir, "logs")); {
				case err != nil:
					// Online now all the same, until the computer restarts.
					noServiceWhy = err
					if pid, err = service.RunInBackground(bin, dataDir); err != nil {
						fmt.Fprintln(os.Stderr, "Could not start hermeshd in the background either:", err)
					}
					up = err == nil
				case runtime.GOOS == "linux" && service.AtBoot():
					fmt.Println("✓ Background service on: starts with the server, keeps running after you log out")
					up = true
				default:
					fmt.Println("✓ Background service on")
					up = true
				}
			}
			// The agents as the running hermeshd finds them, in its own
			// environment, which may lack what this terminal has.
			local, fromService := infos, false
			if up {
				if c, ok := serviceCheck(cmd.Context(), dataDir); ok {
					infos, fromService = c.Agents, true
				}
			}
			fmt.Println("\nCoding agents")
			ready := false
			for _, name := range []string{"claude", "codex"} {
				if i := infos[name]; fromService && local[name].LoggedIn && i.Available && !i.LoggedIn {
					fmt.Printf("  %-10s %s, signed in in this terminal but NOT for hermeshd → export what signs it in from ~/.profile, then run `hermeshd service restart`\n", name, i.Version)
					continue
				}
				ready = report(name, infos[name]) || ready
			}
			for _, a := range acp.Agents {
				if i := infos[a.Name]; i.Available {
					ready = reportACP(os.Stdout, a.Name, i, "") || ready
				}
			}
			if !ready {
				fmt.Println("  Install one as this user and sign in once (run `claude`); `hermeshd doctor` checks again.")
				if (runtime.GOOS == "linux" || (runtime.GOOS == "darwin" && runtime.GOARCH == "arm64")) && os.Getuid() > 0 {
					fmt.Println("  With Node.js/npm here, you can also install Claude Code, Codex, Copilot or OpenCode from the Hermesh app.")
				}
			}
			fmt.Printf("\nNext\n  add a project   hermeshd project add ~/code/app   (or in the Hermesh app)\n")
			// Her, when she is installed here: on in the app, then hers to talk to anywhere, here too.
			if herBin() != "" {
				fmt.Printf("  Her             turn Her on for this machine in the Hermesh app, then talk to her there or here: hermeshd her\n")
			}
			fmt.Printf("  check it all    hermeshd doctor\n  its log         %s\n  every command   hermeshd --help\n",
				logHint(filepath.Join(dataDir, "logs", "hermeshd.log"), true))
			if noServiceWhy != nil {
				why, fix := noServiceWhy.Error(), "fix that, then run `hermeshd service install`"
				if errors.Is(noServiceWhy, service.ErrNoSystemd) {
					why, fix = "this system has no systemd for this user (a container, or WSL)", "make `hermeshd run` the container's command, or start it at boot yourself"
				}
				fmt.Fprintf(os.Stderr, "\n⚠ No background service: %s\n", why)
				if !up {
					return errors.New("hermeshd is not running: this machine is offline; " + fix + ", or run `hermeshd run`")
				}
				fmt.Fprintf(os.Stderr, "  hermeshd runs now (pid %d), but won't start again after a restart: %s\n", pid, fix)
			}
			return nil
		},
	}
	pair.Flags().StringVar(&name, "name", "", "machine name shown to the owner (default: hostname)")
	pair.Flags().BoolVar(&noService, "no-service", false, "do not install the background service")
	pair.Flags().BoolVar(&yes, "yes", false, "with a bare center URL: accept the owner the center reports without asking (trusts the center)")

	doctor := &cobra.Command{
		Use:   "doctor",
		Short: "Check this machine's setup, and say what to fix",
		Long:  "Check the pairing, the coding agents, the background service and the connection to the relay. It exits 1 when something needs fixing, and says how.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// The app's hermeshd holds the machine: ask it.
			if text, err := askDiagnostics(cmd.Context(), paths.LocalAPI(dataDir)); err == nil {
				fmt.Print(text)
				return nil
			}
			c, running, err := machineCheck(cmd.Context(), resolveMachineDir(dataDir), openActiveMachine)
			if err != nil {
				return err
			}
			ok := true
			fmt.Printf("machine id   %s\n", c.MachineID)
			if c.Paired {
				fmt.Printf("paired       yes, as %q\n", c.Name)
			} else {
				fmt.Println("paired       NO  → run: hermeshd pair")
				ok = false
			}
			fmt.Printf("PATH         %s\n", shellenv.Path())
			ok = reportDoctorAgents(os.Stdout, c.Agents, c.Her.GetEnabled()) && ok
			ok = serviceLine(running) && ok
			fmt.Printf("her          %s\n", herLine(c.Her, running))
			if c.Screen != nil {
				fmt.Printf("screen       %s\n", screenLine(c.Screen))
			}
			switch {
			case running && c.Connected:
				fmt.Printf("relay        connected (%s)\n", c.RelayURL)
			case c.RelayURL != "":
				url := c.RelayURL
				rc := relayv1connect.NewRelayPublicServiceClient(http.DefaultClient, url)
				ctx, cancel := context.WithTimeout(cmd.Context(), 10*time.Second)
				info, err := rc.GetInfo(ctx, &relayv1.GetInfoRequest{})
				cancel()
				switch {
				case err != nil:
					fmt.Printf("relay        UNREACHABLE (%s): %v\n", url, err)
					ok = false
				case running:
					fmt.Printf("relay        reachable (%s), not connected yet → its log: %s\n", url, logHint(filepath.Join(dataDir, "logs", "hermeshd.log"), false))
				default:
					fmt.Printf("relay        ok (%s, %s)\n", url, info.RelayId)
				}
			}
			if !ok {
				os.Exit(1)
			}
			return nil
		},
	}

	projects := projectCommand(&dataDir, openActiveMachine)
	status := &cobra.Command{
		Use:   "status",
		Short: "Show this machine: its name, whether it is connected, the service and its projects",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, running, err := machineCheck(cmd.Context(), resolveMachineDir(dataDir), openActiveMachine)
			if err != nil {
				return err
			}
			paired := "not paired → run: hermeshd pair"
			if c.Paired {
				paired = fmt.Sprintf("paired as %q, relay %s", c.Name, c.RelayURL)
				if running && c.Connected {
					paired += ", connected"
				}
			}
			fmt.Printf("machine   %s · %s · Hermesh %s\n", c.MachineID, paired, c.Version)
			serviceLine(running)
			fmt.Printf("updates      %s\n", update.Line(dataDir))
			fmt.Printf("her          %s\n", herLine(c.Her, running))
			if c.Screen != nil {
				fmt.Printf("screen       %s\n", screenLine(c.Screen))
			}
			fmt.Println()
			list, _, _ := projects.Find([]string{"list"})
			return list.RunE(cmd, nil)
		},
	}

	audit := &cobra.Command{
		Use:   "audit-verify",
		Short: "Verify the tamper-evident audit log",
		RunE: func(cmd *cobra.Command, _ []string) error {
			n, err := openActiveMachine()
			if err != nil {
				return err
			}
			defer n.Close()
			count, err := n.VerifyAudit()
			if err != nil {
				return fmt.Errorf("audit log INVALID after %d records: %w", count, err)
			}
			fmt.Printf("audit log ok: %d records\n", count)
			return nil
		},
	}

	svc := &cobra.Command{Use: "service", Short: "The background service: status, install, restart, uninstall",
		Long: `hermeshd runs in the background as a service of this user: a systemd user
service on Linux (with lingering, so it starts at boot with nobody logged
in), a LaunchAgent on macOS, a Task Scheduler logon task on Windows.
"hermeshd pair" installs it.`}
	var serviceOwner bool
	install := &cobra.Command{Use: "install", Short: "Install and start the service (again)", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		bin, _ := os.Executable()
		var args []string
		if serviceOwner {
			args = []string{"--owner"}
		}
		if err := service.Install(bin, dataDir, filepath.Join(dataDir, "logs"), args...); err != nil {
			return err
		}
		serviceLine(false)
		return nil
	}}
	// The Windows app's daemon: the owner's, and this PC's machine (docs/windows.md §6.1).
	install.Flags().BoolVar(&serviceOwner, "owner", false, "also run the owner role")
	install.Flags().MarkHidden("owner")
	svc.AddCommand(&cobra.Command{Use: "status", Short: "Whether the service runs, starts at boot, and where its log is", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !serviceLine(false) {
				os.Exit(1)
			}
			return nil
		}},
		install,
		&cobra.Command{Use: "restart", Short: "Restart the service (after an update)", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if err := service.Restart(); err != nil {
				return err
			}
			fmt.Println("✓ Restarted")
			return nil
		}},
		&cobra.Command{Use: "uninstall", Short: "Stop the service and stop starting it; pairing and projects stay", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if err := service.Uninstall(); err != nil {
				return err
			}
			fmt.Println("✓ The service is stopped and won't start again; `hermeshd service install` brings it back")
			return nil
		}})
	logFile := filepath.Join(dataDir, "logs", "hermeshd.log")
	startsWhen := "at boot"
	if runtime.GOOS != "linux" { // a LaunchAgent, a logon task
		startsWhen = "at login"
	}
	serviceLine = func(byHand bool) bool {
		switch {
		case service.Running() && service.AtBoot():
			fmt.Printf("service      running, starts %s · log: %s\n", startsWhen, logHint(logFile, true))
			return true
		case service.Running():
			fmt.Printf("service      running, but NOT %s → run: hermeshd service install · log: %s\n", startsWhen, logHint(logFile, true))
			return false
		case service.Installed():
			fmt.Printf("service      installed, NOT RUNNING → run: hermeshd service restart · log: %s\n", logHint(logFile, false))
			return false
		case byHand:
			fmt.Printf("service      not installed; hermeshd runs by hand → to start it %s: hermeshd service install\n", startsWhen)
			return false
		default:
			fmt.Println("service      not installed → run: hermeshd service install")
			return false
		}
	}

	var updateCheck, updateYes bool
	upd := &cobra.Command{
		Use:   "update",
		Short: "Update Hermesh here to the latest release and restart the service",
		Long: `Update hermeshd and hermesh, where they are installed, to the latest signed
release, and restart the background service. Linux machines also receive
missing Her components, including when already on the latest release.
When a restart would stop a session, the command asks first.

Hermesh also updates itself when no session is running, unless
"hermeshd update auto off" turned that off.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return update.Run(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout(), dataDir, updateCheck, updateYes)
		},
	}
	upd.Flags().BoolVar(&updateCheck, "check", false, "only check for a newer release or missing Her components")
	upd.Flags().BoolVar(&updateYes, "yes", false, "update without asking, even when that stops a session")
	upd.AddCommand(&cobra.Command{Use: "auto [on|off]", Short: "Turn automatic updates on or off, or say which", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return update.Auto(cmd.OutOrStdout(), dataDir, strings.Join(args, ""))
		}})

	helper := &cobra.Command{Use: "spawn-helper", Hidden: true, Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return spawn.Serve(os.NewFile(3, "spawn-helper")) }}
	// The tools a session's coding agent starts (docs/agent-messages.md §7.4).
	messageMCP := &cobra.Command{Use: "message-mcp", Hidden: true, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return machine.ServeMessageMCP(cmd.Context()) }}
	// The Windows app's installer puts its programs' folder on the user's PATH, and takes it off (docs/windows.md §6.1).
	userPath := &cobra.Command{Use: "user-path add|remove <dir>", Hidden: true, Args: cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			if args[0] != "add" && args[0] != "remove" {
				return fmt.Errorf("user-path: add or remove, not %q", args[0])
			}
			return shellenv.OnUserPath(args[1], args[0] == "add")
		}}
	root.AddCommand(deviceCommands(&dataDir)...)
	root.AddCommand(eraseCommand(&dataDir), uninstallCommand(&dataDir), screenCommand(&dataDir, openActiveMachine), herCommand(&dataDir), storageCommand(&dataDir, openActiveMachine), perfSnapshotCommand(&dataDir), startBenchCommand())
	root.AddCommand(run, pair, doctor, status, audit, svc, upd, helper, messageMCP, userPath, projects,
		&cobra.Command{Use: "version", Short: "Print the version", Args: cobra.NoArgs, Run: func(*cobra.Command, []string) { fmt.Println(machine.Version) }})
	return root
}

// serviceLine prints the background service's state (byHand: a hermeshd
// runs here outside it), and whether it is fine; set in rootCommand, where
// the log's place is known.
var serviceLine func(byHand bool) bool

// machineCheck asks the running machine how it is (it holds the data
// directory), or opens it when it isn't running.
func machineCheck(ctx context.Context, machineDir string, open func() (*machine.Machine, error)) (machine.Check, bool, error) {
	var c machine.Check
	if out, ok, err := machine.ControlRequest(ctx, machineDir, "GET", "/check", nil); ok {
		if err == nil {
			err = json.Unmarshal(out, &c)
		}
		return c, true, err
	}
	n, err := open()
	if err != nil {
		return c, false, err
	}
	defer n.Close()
	return n.Check(ctx), false, nil
}

// serviceCheck asks the hermeshd that just started for its check, once it
// listens.
func serviceCheck(ctx context.Context, dataDir string) (machine.Check, bool) {
	var c machine.Check
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(300 * time.Millisecond) {
		if out, ok, err := machine.ControlRequest(ctx, filepath.Join(dataDir, "machine"), "GET", "/check", nil); ok {
			return c, err == nil && json.Unmarshal(out, &c) == nil
		}
	}
	return c, false
}

// askDiagnostics asks the hermeshd serving sock for its diagnostics.
func askDiagnostics(ctx context.Context, sock string) (string, error) {
	if _, err := os.Stat(sock); err != nil {
		return "", err
	}
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return localipc.Dial(ctx, sock)
	}}}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := localv1connect.NewLocalServiceClient(hc, "http://local").GetDiagnostics(ctx, &localv1.GetDiagnosticsRequest{})
	if err != nil {
		return "", err
	}
	return res.Text, nil
}

// discoverers returns the coding agent probes; HERMESH_FAKE_PROVIDERS=1 replaces
// them with scripted fakes (tests only; it can only be set locally).
func discoverers() map[string]machine.AgentDiscoverer {
	if os.Getenv("HERMESH_FAKE_PROVIDERS") == "1" {
		ps := map[string]machine.AgentDiscoverer{"claude": scripted.NewDriver(), "codex": scripted.NewDriver()}
		for _, name := range strings.FieldsFunc(os.Getenv("HERMESH_FAKE_AGENTS"), func(r rune) bool { return r == ',' }) {
			ps[name] = scripted.NewDriver()
		}
		return ps
	}
	return nil // machine.Open builds probes with this machine’s managed bin directory.
}

// herBin is the her program (docs/her-server.md §6.4): $HERMESH_HER_BIN, as
// HERMESH_<AGENT>_BIN is a coding agent's, else her beside this program (in
// the Mac app both are in Contents/Helpers); "" when there is none.
func herBin() string {
	bin := os.Getenv("HERMESH_HER_BIN")
	if bin == "" {
		exe, err := os.Executable()
		if err != nil {
			return ""
		}
		if exe, err = filepath.EvalSymlinks(exe); err != nil {
			return ""
		}
		bin = filepath.Join(filepath.Dir(exe), "her")
		if runtime.GOOS == "windows" {
			bin += ".exe"
		}
	}
	if st, err := os.Stat(bin); err != nil || st.IsDir() {
		return ""
	}
	return bin
}

// screenBin is the helper Computer Control shows this machine's screen
// with (docs/computer-control.md §4.1, docs/computer-control-linux.md):
// $HERMESH_SCREEN_BIN, else hermesh-screen beside this program
// (Contents/Helpers in the Mac app, where the install command puts it on
// Linux); "" when there is none, and on other systems. $HERMESH_SCREEN_ARGS
// are passed to it (the tests' picture in place of the screen).
func screenBin() string {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return ""
	}
	bin := os.Getenv("HERMESH_SCREEN_BIN")
	if bin == "" {
		exe, err := os.Executable()
		if err != nil {
			return ""
		}
		if exe, err = filepath.EvalSymlinks(exe); err != nil {
			return ""
		}
		bin = filepath.Join(filepath.Dir(exe), "hermesh-screen")
	}
	if st, err := os.Stat(bin); err != nil || st.IsDir() {
		return ""
	}
	return bin
}

// herExtensionHost: whether the owner's own Chrome reaches her through the
// Hermesh extension, the browsers starting her as its host while Her is on.
// For the her Hermesh ships, never one $HERMESH_HER_BIN names (tests and
// development), which would take the owner's Chrome to that one's home.
func herExtensionHost() bool {
	return os.Getenv("HERMESH_HER_BIN") == ""
}

// herConsole is the folder of her's console: $HERMESH_HER_CONSOLE, else
// her-console/ beside her, where the install command puts it, else the Mac
// app's Contents/Resources/console (her is in Contents/Helpers, where a
// signed bundle holds only code).
func herConsole(her string) string {
	if dir := os.Getenv("HERMESH_HER_CONSOLE"); dir != "" || her == "" {
		return dir
	}
	dir := filepath.Join(filepath.Dir(her), "her-console")
	if app := filepath.Join(filepath.Dir(her), "..", "Resources", "console"); !isDir(dir) && isDir(app) {
		return app
	}
	return dir
}

// herLine is how Her is here, for doctor and status: her's version where it
// is installed, whether Her is on, and whether her runs (up: hermeshd does).
func herLine(st *machinev1.HerStatus, up bool) string {
	switch why := st.GetUnsupported(); {
	case why == "no her":
		return "not installed"
	case why != "":
		return "can't run here (" + why + ")"
	}
	line := "installed"
	if out, err := exec.Command(herBin(), "--version").Output(); err == nil {
		line = strings.TrimPrefix(strings.TrimSpace(string(out)), "her ")
	}
	switch {
	case !st.GetEnabled():
		return line + ", off"
	case st.GetRunning():
		return line + ", on, running"
	case st.GetError() != "":
		return line + ", on, NOT RUNNING: " + st.GetError()
	case up:
		return line + ", on, starting"
	}
	return line + ", on"
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// installPages are where the coding agents Hermesh checks are installed from.
var installPages = map[string]string{
	"claude":      "https://github.com/anthropics/claude-code",
	"codex":       "https://github.com/openai/codex",
	"antigravity": "https://github.com/agentclientprotocol/registry/blob/main/antigravity-acp/agent.json",
}

func report(name string, i rt.Info) bool {
	return reportTo(os.Stdout, name, i)
}

func reportTo(w io.Writer, name string, i rt.Info) bool {
	switch {
	case !i.Available:
		fmt.Fprintf(w, "  %-10s not installed: %s\n", name, installPages[name])
		return false
	case !i.LoggedIn:
		command := name
		if name == "antigravity" {
			command = "hermesh agent login antigravity"
		}
		fmt.Fprintf(w, "  %-10s %s, NOT SIGNED IN → run `%s` once as this user (on a server it prints a link to open on any device)\n", name, i.Version, command)
		return false
	default:
		fmt.Fprintf(w, "  %-10s %s, signed in\n", name, i.Version)
		return true
	}
}

func reportACP(w io.Writer, name string, i rt.Info, where string) bool {
	if !i.LoggedIn {
		command := name
		if name == "antigravity" {
			command = "hermesh agent login antigravity"
		}
		fmt.Fprintf(w, "  %-10s %s%s, NOT SIGNED IN → run `%s` once as this user\n", name, i.Version, where, command)
		return false
	}
	fmt.Fprintf(w, "  %-10s %s%s, signed in\n", name, i.Version, where)
	return true
}

func reportDoctorAgents(w io.Writer, agents map[string]rt.Info, herEnabled bool) bool {
	ready := false
	for _, name := range []string{"claude", "codex"} {
		ready = reportTo(w, name, agents[name]) || ready
	}
	for _, a := range acp.Agents { // optional: listed when installed
		if i := agents[a.Name]; i.Available {
			ready = reportACP(w, a.Name, i, " at "+i.Binary) || ready
		}
	}
	return ready || herEnabled
}

// eraseMachine erases a machine whose owner erased everything
// (docs/erase-everything.md), and takes its service away, so that it waits
// to be paired as a newly installed one does. The rest of dataDir stays: on
// a Mac it is also the app's (its owners' profiles).
func eraseMachine(dataDir string, cfg machine.Config) error {
	if err := machine.EraseHer(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "warning: Her's data stays: %v\n", err)
	}
	kept, err := eraseHere(dataDir, cfg)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "The owner erased everything: Hermesh's data on this machine is erased. Pair it again with `hermeshd pair <connection address>`.")
	for _, wt := range kept {
		fmt.Fprintf(os.Stderr, "Kept, with uncommitted changes: %s\n", wt)
	}
	if service.InstalledFor(dataDir) {
		return service.Uninstall()
	}
	return nil
}

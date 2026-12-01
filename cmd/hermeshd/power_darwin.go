//go:build darwin

package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

const defaultPowerSocket = "/var/run/com.hermesh.app.power.sock"

// startPowerGuard keeps a running macOS hermeshd reachable across screen savers,
// display sleep, and (when enabled in preferences) laptop lid closure:
//  1. Spawns `/usr/bin/caffeinate -i -w <pid>` to hold PreventUserIdleSystemSleep
//     with zero privileges while letting the display dim and lock normally.
//  2. Watches `<dataDir>/desktop/preferences.json` for `keepAwakeLidClosed` and
//     holds an open Unix-socket lease to `hermesh-power`, which closes immediately
//     when turned off or when hermeshd exits/crashes.
func startPowerGuard(ctx context.Context, dataDir string, log *slog.Logger) func() {
	guardCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup

	var caff *exec.Cmd
	if os.Getenv("HERMESH_DISABLE_CAFFEINATE") != "1" {
		if bin, err := exec.LookPath("/usr/bin/caffeinate"); err == nil {
			cmd := exec.Command(bin, "-i", "-w", strconv.Itoa(os.Getpid()))
			if err := cmd.Start(); err != nil {
				log.Warn("starting caffeinate idle sleep guard", "err", err)
			} else {
				caff = cmd
			}
		}
	}

	prefsPath := os.Getenv("HERMESH_POWER_PREFS")
	if prefsPath == "" {
		prefsPath = filepath.Join(dataDir, "desktop", "preferences.json")
	}
	sockPath := os.Getenv("HERMESH_POWER_SOCKET")
	pollEvery := 500 * time.Millisecond
	if sockPath != "" {
		pollEvery = 100 * time.Millisecond
	} else {
		sockPath = defaultPowerSocket
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		maintainLidAwakeLease(guardCtx, prefsPath, sockPath, pollEvery)
	}()

	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			wg.Wait()
			if caff != nil && caff.Process != nil {
				_ = caff.Process.Kill()
				_ = caff.Wait()
			}
		})
	}
}

func maintainLidAwakeLease(ctx context.Context, prefsPath, sockPath string, pollEvery time.Duration) {
	var (
		lastMod  time.Time
		lastSize int64 = -1
		cached   bool
		lease    net.Conn
		dead     chan struct{}
	)
	closeLease := func() {
		if lease != nil {
			_ = lease.Close()
			lease = nil
			dead = nil
		}
	}
	defer closeLease()

	step := func() {
		if lease != nil {
			select {
			case <-dead:
				closeLease()
			default:
			}
		}
		want := readLidAwakePref(prefsPath, &lastMod, &lastSize, &cached)
		if !want {
			closeLease()
			return
		}
		if lease != nil {
			return
		}
		conn, err := net.DialTimeout("unix", sockPath, time.Second)
		if err != nil {
			return
		}
		ch := make(chan struct{})
		go func() {
			defer close(ch)
			_, _ = io.Copy(io.Discard, conn)
		}()
		lease = conn
		dead = ch
	}

	step()
	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			step()
		}
	}
}

func readLidAwakePref(path string, lastMod *time.Time, lastSize *int64, cached *bool) bool {
	st, err := os.Stat(path)
	if err != nil {
		*lastMod = time.Time{}
		*lastSize = -1
		*cached = false
		return false
	}
	if st.ModTime().Equal(*lastMod) && st.Size() == *lastSize {
		return *cached
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var p struct {
		KeepAwakeLidClosed bool `json:"keepAwakeLidClosed"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return false
	}
	*lastMod = st.ModTime()
	*lastSize = st.Size()
	*cached = p.KeepAwakeLidClosed
	return *cached
}

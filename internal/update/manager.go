package update

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"

	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/internal/service"
)

type managerMode int

const (
	modeNone managerMode = iota
	modeSelf
	modeApp
)

type ManagerOptions struct {
	DataDir string
	Current string
	Logger  *slog.Logger
	// Restart stops hermeshd so its supervisor starts the updated binary.
	// When ForceSupervised is true (tests), modeSelf is enabled without
	// checking service.Supervised.
	Restart         func()
	ForceSupervised bool
	LaunchApp       func(appPath string) error
}

// Manager coordinates remote-triggered and app-bridged Hermesh updates for a
// machine, implementing machine.Updater.
type Manager struct {
	opts ManagerOptions
	log  *slog.Logger

	mu        sync.Mutex
	ctx       context.Context
	mode      managerMode
	dir       string
	appPath   string
	available string
	phase     string // "", "waiting", "updating", "failed"
	errMsg    string
	reqID     string
	immediate bool
	wakeCh    chan struct{}
	lastCheck time.Time
	appTimer  *time.Timer

	busy      func() int
	interrupt func(context.Context)
	onChange  func()
	onFailed  func(string)
}

func NewManager(opts ManagerOptions) *Manager {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	m := &Manager{
		opts:   opts,
		log:    log,
		ctx:    context.Background(),
		wakeCh: make(chan struct{}, 1),
	}
	m.detectMode()
	if s := Load(opts.DataDir); s.Available != "" && isNewerVersion(s.Available, opts.Current) {
		m.available = s.Available
	}
	return m
}

func isNewerVersion(candidate, current string) bool {
	if candidate == "" || current == "" {
		return false
	}
	a, b := "v"+strings.TrimPrefix(candidate, "v"), "v"+strings.TrimPrefix(current, "v")
	return semver.IsValid(a) && semver.IsValid(b) && semver.Compare(a, b) > 0
}

func dirProbeWritable(dir string) bool {
	if dir == "" {
		return false
	}
	f, err := os.CreateTemp(dir, ".hermesh-upd-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func (m *Manager) detectMode() {
	exe, err := executable()
	if err != nil {
		return
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	if appPath, managed := detectDesktopApp(exe); managed {
		if appPath != "" {
			m.mode = modeApp
			m.appPath = appPath
		}
		return
	}
	dir, err := Dir()
	if err != nil {
		return
	}
	supervised := m.opts.ForceSupervised || service.Supervised(m.opts.DataDir)
	if supervised && m.opts.Restart != nil && dirProbeWritable(dir) {
		m.mode = modeSelf
		m.dir = dir
	}
}

// Start runs periodic release discovery so supported environments can report
// available updates even when automatic background installation is off or the
// desktop UI window is closed.
func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	m.ctx = ctx
	mode := m.mode
	m.mu.Unlock()
	if mode == modeNone {
		return
	}
	go func() {
		initial := 3 * time.Second
		period := 2 * time.Hour
		if testInterval != "" {
			if d, err := time.ParseDuration(testInterval); err == nil && d > 0 {
				initial, period = d, d
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(initial):
		}
		for {
			m.refreshLatest(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(period):
			}
		}
	}()
}

func (m *Manager) refreshLatest(ctx context.Context) {
	r, err := Latest(ctx)
	if err != nil {
		return
	}
	newer := r.Newer(m.opts.Current)
	var avail string
	if newer {
		avail = r.Version
	}
	_ = Edit(m.opts.DataDir, func(s *State) {
		s.Checked = time.Now()
		s.Available = avail
	})
	m.mu.Lock()
	m.lastCheck = time.Now()
	changed := m.available != avail
	m.available = avail
	cb := m.onChange
	m.mu.Unlock()
	if changed && cb != nil {
		cb()
	}
}

func (m *Manager) CheckNow(ctx context.Context) {
	cooldown := 15 * time.Second
	if testInterval != "" {
		cooldown = 0
	}
	m.mu.Lock()
	mode := m.mode
	recent := cooldown > 0 && !m.lastCheck.IsZero() && time.Since(m.lastCheck) < cooldown
	if !recent {
		m.lastCheck = time.Now()
	}
	m.mu.Unlock()
	if mode == modeNone || recent {
		return
	}
	checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	m.refreshLatest(checkCtx)
}

func (m *Manager) Bind(busy func() int, interrupt func(context.Context), onChange func(), onFailed func(errMsg string)) {
	m.mu.Lock()
	m.busy = busy
	m.interrupt = interrupt
	m.onChange = onChange
	m.onFailed = onFailed
	m.mu.Unlock()
}

func (m *Manager) interruptIfImmediate(ctx context.Context) {
	m.mu.Lock()
	immediate := m.immediate
	fn := m.interrupt
	m.mu.Unlock()
	if immediate && fn != nil {
		intCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		fn(intCtx)
		cancel()
	}
}

func (m *Manager) Status() *machinev1.MachineUpdateStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	avail := m.available
	if avail == "" {
		if s := Load(m.opts.DataDir); s.Available != "" && isNewerVersion(s.Available, m.opts.Current) {
			avail = s.Available
			m.available = avail
		}
	}
	return &machinev1.MachineUpdateStatus{
		Supported:        m.mode != modeNone,
		AvailableVersion: avail,
		Phase:            m.phase,
		Error:            m.errMsg,
		RequestId:        m.reqID,
		Immediate:        m.immediate,
	}
}

func (m *Manager) isBusy() bool {
	m.mu.Lock()
	fn := m.busy
	m.mu.Unlock()
	return fn != nil && fn() > 0
}

func (m *Manager) setState(phase, errMsg string) {
	m.mu.Lock()
	m.phase = phase
	m.errMsg = errMsg
	cb := m.onChange
	failCB := m.onFailed
	m.mu.Unlock()
	if cb != nil {
		cb()
	}
	if phase == "failed" && errMsg != "" && failCB != nil {
		failCB(errMsg)
	}
}

func randomReqID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "upd_" + hex.EncodeToString(b[:])
}

func (m *Manager) Trigger(_ context.Context, whenIdle bool) error {
	m.mu.Lock()
	if m.mode == modeNone {
		m.mu.Unlock()
		return errors.New("automatic updates are not supported on this environment")
	}
	if m.phase == "waiting" || m.phase == "updating" {
		// Allow promoting a waiting-for-idle update to immediate if requested.
		promoted := false
		if m.phase == "waiting" && !whenIdle && !m.immediate {
			m.immediate = true
			promoted = true
			select {
			case m.wakeCh <- struct{}{}:
			default:
			}
		}
		cb := m.onChange
		m.mu.Unlock()
		if promoted && cb != nil {
			cb()
		}
		return nil
	}
	reqID := randomReqID()
	m.reqID = reqID
	m.immediate = !whenIdle
	m.errMsg = ""
	// Drain any stale promotion signal from an earlier run.
	select {
	case <-m.wakeCh:
	default:
	}
	if whenIdle && m.busy != nil && m.busy() > 0 {
		m.phase = "waiting"
	} else {
		m.phase = "updating"
	}
	mode := m.mode
	runCtx := m.ctx
	cb := m.onChange
	m.mu.Unlock()
	if cb != nil {
		cb()
	}

	if mode == modeSelf {
		go m.runSelfUpdate(runCtx, reqID)
	} else {
		go m.runAppUpdate(runCtx, reqID)
	}
	return nil
}

func (m *Manager) waitStep(ctx context.Context, d time.Duration) bool {
	if testInterval != "" {
		if td, err := time.ParseDuration(testInterval); err == nil && td > 0 {
			d = td
		}
	}
	select {
	case <-ctx.Done():
		return false
	case <-m.wakeCh:
		return true
	case <-time.After(d):
		return true
	}
}

func (m *Manager) waitUntilIdleOrImmediate(ctx context.Context) bool {
	for {
		m.mu.Lock()
		immediate := m.immediate
		m.mu.Unlock()
		if immediate || !m.isBusy() {
			return true
		}
		m.setState("waiting", "")
		if !m.waitStep(ctx, 2*time.Second) {
			return false
		}
	}
}

func (m *Manager) runSelfUpdate(ctx context.Context, reqID string) {
	r, err := Latest(ctx)
	if err != nil {
		m.setState("failed", err.Error())
		return
	}
	repair := r.repairsHer(m.opts.Current, m.opts.DataDir, m.dir)
	if !r.Newer(m.opts.Current) && !repair {
		_ = Edit(m.opts.DataDir, func(s *State) {
			s.Checked = time.Now()
			s.Available = ""
		})
		m.mu.Lock()
		if m.reqID == reqID {
			m.available = ""
			m.phase = ""
			m.errMsg = ""
		}
		cb := m.onChange
		m.mu.Unlock()
		if cb != nil {
			cb()
		}
		return
	}
	m.mu.Lock()
	if r.Newer(m.opts.Current) {
		m.available = r.Version
	}
	m.mu.Unlock()

	if !m.waitUntilIdleOrImmediate(ctx) {
		return
	}
	m.setState("updating", "")

	names, err := Install(ctx, m.opts.DataDir, m.dir, r, repair)
	if err != nil {
		m.setState("failed", err.Error())
		return
	}
	if len(names) == 0 {
		m.setState("", "")
		return
	}
	if !m.waitUntilIdleOrImmediate(ctx) {
		return
	}
	m.interruptIfImmediate(ctx)
	now := time.Now()
	_ = Edit(m.opts.DataDir, func(s *State) {
		if !repair {
			s.From = m.opts.Current
			s.To = r.Version
			s.Updated = now
			s.Available = ""
		}
		s.NotifyFrom = m.opts.Current
		s.NotifyTo = r.Version
		s.NotifyAt = now
	})
	m.log.Info("remote update installed; restarting", "from", m.opts.Current, "to", r.Version)
	if m.opts.Restart != nil {
		m.opts.Restart()
	}
}

func (m *Manager) runAppUpdate(ctx context.Context, reqID string) {
	m.mu.Lock()
	target := m.available
	appPath := m.appPath
	launch := m.opts.LaunchApp
	m.mu.Unlock()

	if target == "" {
		r, err := Latest(ctx)
		if err != nil {
			m.setState("failed", err.Error())
			return
		}
		if !r.Newer(m.opts.Current) {
			m.setState("", "")
			return
		}
		target = r.Version
		m.mu.Lock()
		m.available = target
		m.mu.Unlock()
	}

	if !m.waitUntilIdleOrImmediate(ctx) {
		return
	}
	m.interruptIfImmediate(ctx)

	now := time.Now()
	_ = Edit(m.opts.DataDir, func(s *State) {
		s.NotifyFrom = m.opts.Current
		s.NotifyTo = target
		s.NotifyAt = now
	})

	m.mu.Lock()
	if m.appTimer != nil {
		m.appTimer.Stop()
	}
	timeout := 5 * time.Minute
	if testInterval != "" {
		if td, err := time.ParseDuration(testInterval); err == nil && td > 0 {
			timeout = 20 * td
		}
	}
	m.appTimer = time.AfterFunc(timeout, func() {
		m.mu.Lock()
		stale := m.reqID == reqID && (m.phase == "updating" || m.phase == "waiting")
		m.mu.Unlock()
		if stale {
			m.setState("failed", "desktop updater timed out")
		}
	})
	m.mu.Unlock()

	m.setState("updating", "")

	if launch == nil {
		launch = launchDesktopApp
	}
	if err := launch(appPath); err != nil {
		m.log.Warn("launching desktop app for update", "app", appPath, "err", err)
	}
}

func (m *Manager) ReportLocal(availableVersion, requestID, phase, errMsg string) {
	m.mu.Lock()
	changed := false
	if availableVersion != "" && isNewerVersion(availableVersion, m.opts.Current) {
		if m.available != availableVersion {
			m.available = availableVersion
			changed = true
		}
	}
	notifyFail := false
	if requestID != "" && requestID == m.reqID {
		if m.appTimer != nil && (phase == "failed" || phase == "") {
			m.appTimer.Stop()
			m.appTimer = nil
		}
		if phase != "" && (m.phase != phase || m.errMsg != errMsg) {
			m.phase = phase
			m.errMsg = errMsg
			changed = true
			notifyFail = phase == "failed" && errMsg != ""
		}
	}
	cb := m.onChange
	failCB := m.onFailed
	m.mu.Unlock()

	if availableVersion != "" && isNewerVersion(availableVersion, m.opts.Current) {
		_ = Edit(m.opts.DataDir, func(s *State) {
			s.Checked = time.Now()
			s.Available = availableVersion
		})
	}
	if notifyFail {
		_ = Edit(m.opts.DataDir, func(s *State) {
			s.NotifyFrom, s.NotifyTo, s.NotifyAt = "", "", time.Time{}
		})
	}
	if changed && cb != nil {
		cb()
	}
	if notifyFail && failCB != nil {
		failCB(errMsg)
	}
}

func (m *Manager) ClaimNotice(currentVersion string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Load(m.opts.DataDir)
	if s.NotifyTo == "" {
		return "", false
	}
	if !s.NotifyAt.IsZero() && time.Since(s.NotifyAt) > 15*time.Minute {
		_ = Edit(m.opts.DataDir, func(st *State) {
			st.NotifyFrom, st.NotifyTo, st.NotifyAt = "", "", time.Time{}
		})
		return "", false
	}
	if s.NotifyTo != currentVersion {
		return "", false
	}
	to := s.NotifyTo
	_ = Edit(m.opts.DataDir, func(st *State) {
		st.NotifyFrom, st.NotifyTo, st.NotifyAt = "", "", time.Time{}
	})
	return to, true
}

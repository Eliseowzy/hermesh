package e2e

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
)

// hostReleases builds and serves real ECDSA-signed hermeshd/hermesh binaries
// for the current host OS/arch over loopback HTTP.
type hostReleases struct {
	dir, url string
	key      *ecdsa.PrivateKey
	mu       sync.Mutex
	latest   string
	delay    time.Duration
	fault    string // "", "http503", "dropBinaryConn", "badSig", "corruptBinary"
}

func newHostReleases(t *testing.T) *hostReleases {
	t.Helper()
	r := &hostReleases{dir: t.TempDir()}
	r.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r.url = fmt.Sprintf("http://127.0.0.1:%d/releases", ln.Addr().(*net.TCPAddr).Port)
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		l := r.latest
		delay := r.delay
		fault := r.fault
		r.mu.Unlock()
		if fault == "http503" {
			http.Error(w, "upstream CDN unavailable", http.StatusServiceUnavailable)
			return
		}
		path := strings.Replace(req.URL.Path, "/releases/latest/download/", "/releases/download/v"+l+"/", 1)
		version, name, ok := strings.Cut(strings.TrimPrefix(path, "/releases/download/v"), "/")
		if !ok || l == "" {
			http.NotFound(w, req)
			return
		}
		base := filepath.Base(name)
		filePath := filepath.Join(r.dir, version, base)
		if fault == "badSig" && base == "checksums.txt.sig" {
			raw, err := os.ReadFile(filePath)
			if err != nil {
				http.NotFound(w, req)
				return
			}
			corrupted := append([]byte(nil), raw...)
			corrupted[len(corrupted)-1] ^= 0xff
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(corrupted)
			return
		}
		if strings.HasPrefix(base, "hermeshd-") {
			if fault == "dropBinaryConn" {
				raw, _ := os.ReadFile(filePath)
				w.Header().Set("Content-Length", fmt.Sprintf("%d", len(raw)))
				w.WriteHeader(http.StatusOK)
				if len(raw) > 1024 {
					_, _ = w.Write(raw[:1024])
				}
				if hj, ok := w.(http.Hijacker); ok {
					if conn, _, err := hj.Hijack(); err == nil {
						_ = conn.Close()
						return
					}
				}
				return
			}
			if fault == "corruptBinary" {
				raw, err := os.ReadFile(filePath)
				if err != nil {
					http.NotFound(w, req)
					return
				}
				corrupted := append([]byte(nil), raw...)
				corrupted[len(corrupted)/2] ^= 0x55
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(corrupted)
				return
			}
			if delay > 0 {
				time.Sleep(delay)
			}
		}
		http.ServeFile(w, req, filePath)
	}))
	t.Cleanup(func() { ln.Close() })
	return r
}

func (r *hostReleases) add(t *testing.T, v string) {
	t.Helper()
	dir := filepath.Join(r.dir, v)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&r.key.PublicKey)
	ldflags := "-X github.com/hermeshai/hermesh/internal/machine.Version=" + v +
		" -X github.com/hermeshai/hermesh/internal/update.releases=" + r.url +
		" -X github.com/hermeshai/hermesh/internal/update.publicKey=" + base64.StdEncoding.EncodeToString(der) +
		" -X github.com/hermeshai/hermesh/internal/update.testInterval=400ms"
	for _, b := range []string{"hermeshd", "hermesh"} {
		asset := b + "-" + runtime.GOOS + "-" + runtime.GOARCH + exe
		cmd := exec.Command("go", "build", "-ldflags", ldflags, "-o", filepath.Join(dir, asset), "./cmd/"+b)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s %s: %v\n%s", b, v, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "version"), []byte(v+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	var sums bytes.Buffer
	for _, e := range entries {
		raw, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		h := sha256.Sum256(raw)
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(h[:]), e.Name())
	}
	digest := sha256.Sum256(sums.Bytes())
	sig, _ := ecdsa.SignASN1(rand.Reader, r.key, digest[:])
	if err := os.WriteFile(filepath.Join(dir, "checksums.txt"), sums.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "checksums.txt.sig"), sig, 0o644); err != nil {
		t.Fatal(err)
	}
}

func (r *hostReleases) publish(v string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.latest = v
}

func (r *hostReleases) setDownloadDelay(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.delay = d
}

func (r *hostReleases) setFault(fault string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fault = fault
}

// addBroken builds a validly signed release v whose hermeshd binary fails its
// startup smoke check ("hermeshd version" exits 1).
func (r *hostReleases) addBroken(t *testing.T, v string) {
	t.Helper()
	dir := filepath.Join(r.dir, v)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	broken := []byte("#!/bin/sh\necho 'dyld: symbol not found' >&2\nexit 1\n")
	for _, b := range []string{"hermeshd", "hermesh"} {
		asset := b + "-" + runtime.GOOS + "-" + runtime.GOARCH + exe
		if err := os.WriteFile(filepath.Join(dir, asset), broken, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "version"), []byte(v+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	var sums bytes.Buffer
	for _, e := range entries {
		raw, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		h := sha256.Sum256(raw)
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(h[:]), e.Name())
	}
	digest := sha256.Sum256(sums.Bytes())
	sig, _ := ecdsa.SignASN1(rand.Reader, r.key, digest[:])
	_ = os.WriteFile(filepath.Join(dir, "checksums.txt"), sums.Bytes(), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "checksums.txt.sig"), sig, 0o644)
}

func (r *hostReleases) installTo(t *testing.T, v, dstDir string) {
	t.Helper()
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{"hermeshd", "hermesh"} {
		asset := filepath.Join(r.dir, v, b+"-"+runtime.GOOS+"-"+runtime.GOARCH+exe)
		raw, err := os.ReadFile(asset)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dstDir, b+exe), raw, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

type supervisedMachine struct {
	id     string
	name   string
	binDir string
	data   string
	repo   string
	proc   *proc
}

func startSupervisedRemoteMachine(t *testing.T, w *ownerMac, rel *hostReleases, name, initialVer string) *supervisedMachine {
	t.Helper()
	ctx := context.Background()
	binDir := filepath.Join(w.tmp, name+"-bin")
	rel.installTo(t, initialVer, binDir)
	daemon := filepath.Join(binDir, "hermeshd"+exe)
	data := filepath.Join(w.tmp, name)
	home := filepath.Join(w.tmp, name+"-home")
	os.MkdirAll(home, 0o700)
	fake := filepath.Join(binaries(t), "fakeacp"+exe)
	env := append(homeEnv(home),
		"HERMESH_FAKE_PROVIDERS=1",
		"HERMESH_GEMINI_BIN="+fake,
		"FAKE_ACP_STATE="+filepath.Join(w.tmp, "fakeacp-"+name),
		"FAKE_ACP_MODELS=gemini-3-pro",
		"GEMINI_HOME="+filepath.Join(home, ".gemini"),
	)
	os.MkdirAll(filepath.Join(home, ".gemini"), 0o700)
	os.WriteFile(filepath.Join(home, ".gemini", "oauth_creds.json"), []byte(`{"access_token":"ok"}`), 0o600)

	// Turn automatic background updates off so only explicit remote UpdateMachine requests upgrade it.
	if r := run(t, env, 15*time.Second, daemon, "update", "auto", "off", "--data-dir", data); r.code != 0 {
		t.Fatalf("update auto off: %+v", r)
	}

	pair := start(t, "pair-"+name, env, daemon, "pair", w.addr, "--name", name, "--no-service", "--data-dir", data)
	approved, err := w.app.client.ApproveMachinePairing(ctx, &localv1.ApproveMachinePairingRequest{
		Code:        pair.pairingCode(t),
		MachineName: name,
	})
	if err != nil {
		t.Fatal(err)
	}
	if c := pair.wait(t, 30*time.Second); c != 0 {
		t.Fatalf("pair %s: %s", name, pair.output())
	}

	stopFile := filepath.Join(w.tmp, name+".stop")
	loop := `child=""
trap 'touch "$3"; [ -n "$child" ] && kill -TERM "$child" 2>/dev/null; [ -n "$child" ] && wait "$child" 2>/dev/null; exit 0' TERM INT
while [ ! -f "$3" ]; do
  HERMESH_TEST_SUPERVISED=1 "$1" run --data-dir "$2" &
  child=$!
  wait "$child"
  child=""
  [ -f "$3" ] && exit 0
  sleep 0.2
done`
	sup := start(t, "sup-"+name, env, "/bin/sh", "-c", loop, "sh", daemon, data, stopFile)
	t.Cleanup(func() {
		_ = os.WriteFile(stopFile, []byte("1"), 0o600)
		sup.stop()
	})
	w.logs = append(w.logs, sup)

	eventually(t, 30*time.Second, name+" online on "+initialVer, func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil {
			return false
		}
		for _, m := range res.Machines {
			if m.MachineId == approved.MachineId && m.Online && m.GetStatus().GetVersion() == initialVer {
				return true
			}
		}
		return false
	})

	repo := gitRepo(t, map[string]string{"README.md": "# " + name + "\n"})
	if _, err := w.app.client.AddProject(ctx, &localv1.AddProjectRequest{
		MachineId: approved.MachineId,
		ProjectId: "demo",
		Path:      repo,
	}); err != nil {
		t.Fatal(err)
	}
	return &supervisedMachine{
		id:     approved.MachineId,
		name:   name,
		binDir: binDir,
		data:   data,
		repo:   repo,
		proc:   sup,
	}
}

func TestRemoteMachineUpdateE2E(t *testing.T) {
	if testing.Short() || runtime.GOOS == "windows" {
		t.Skip("unix multi-process e2e")
	}
	ctx := context.Background()
	rel := newHostReleases(t)
	for _, v := range []string{"0.0.1", "0.0.2", "0.0.3"} {
		rel.add(t, v)
	}
	rel.publish("0.0.1")

	fake := filepath.Join(binaries(t), "fakeacp"+exe)
	w := newOwnerMac(t, []string{
		"HERMESH_GEMINI_BIN=" + fake,
		"FAKE_ACP_STATE=" + filepath.Join(t.TempDir(), "fakeacp-owner"),
	}, &localv1.GrantSpec{Agents: []string{"gemini"}})
	t.Cleanup(w.owner.stop)

	spool := filepath.Join(t.TempDir(), "push")
	w.relayArgs = append(w.relayArgs, "--push-spool", spool)
	w.restartRelay()
	eventually(t, 30*time.Second, "owner back on relay", func() bool {
		r := w.cli(30*time.Second, "project", "list")
		return r.code == 0 && strings.Contains(r.stdout, "owner-mac/demo")
	})

	// Register push key as an iPhone trusted device does.
	pushKey, _ := ecdh.X25519().GenerateKey(rand.Reader)
	eventually(t, 15*time.Second, "RegisterPush", func() bool {
		_, err := w.app.client.RegisterPush(ctx, &localv1.RegisterPushRequest{
			Token:           "iphone-token-1",
			Environment:     "development",
			NoticePublicKey: pushKey.PublicKey().Bytes(),
			Kinds:           []string{"question", "failure"},
		})
		return err == nil
	})

	vps := startSupervisedRemoteMachine(t, w, rel, "vps-1", "0.0.1")

	getVPS := func() *localv1.Machine {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil {
			return nil
		}
		for _, m := range res.Machines {
			if m.MachineId == vps.id {
				return m
			}
		}
		return nil
	}

	// Publish 0.0.2: vps-1 has automatic updates OFF, so it discovers 0.0.2
	// without upgrading until Owner explicitly calls UpdateMachine.
	rel.publish("0.0.2")
	eventually(t, 15*time.Second, "vps-1 reports AvailableVersion=0.0.2", func() bool {
		m := getVPS()
		return m != nil && m.Online && m.GetStatus().GetUpdate().GetSupported() && m.GetStatus().GetUpdate().GetAvailableVersion() == "0.0.2"
	})
	time.Sleep(1500 * time.Millisecond)
	if v := getVPS().GetStatus().GetVersion(); v != "0.0.1" {
		t.Fatalf("vps-1 auto-upgraded to %q despite automatic updates off", v)
	}

	// 1. Start a long running session on vps-1/demo, request WhenIdle=true,
	// verify vps-1 waits in "waiting", then promote with WhenIdle=false ("Interrupt and Update Now").
	longSess, startRes := w.startSession(time.Minute, "--project", "vps-1/demo", "--agent", "gemini", "--title", "长任务", "--prompt", "sleep 45s\nsay done")
	if startRes.code != 0 || longSess.SessionID == "" {
		t.Fatalf("start long session: %+v", startRes)
	}
	sessionStatus := func(id string) string {
		r := w.cli(20*time.Second, "session", "get", id, "-o", "json")
		var doc struct {
			Session sessionJSON `json:"session"`
		}
		_ = json.Unmarshal([]byte(r.stdout), &doc)
		return doc.Session.Status
	}
	eventually(t, 20*time.Second, "long session running", func() bool {
		return sessionStatus(longSess.SessionID) == "running"
	})

	if _, err := w.app.client.UpdateMachine(ctx, &localv1.UpdateMachineRequest{MachineId: vps.id, WhenIdle: true}); err != nil {
		t.Fatalf("UpdateMachine(whenIdle=true): %v", err)
	}
	eventually(t, 15*time.Second, "vps-1 phase=waiting while session runs", func() bool {
		m := getVPS()
		return m != nil && m.Online && m.GetStatus().GetVersion() == "0.0.1" && m.GetStatus().GetUpdate().GetPhase() == "waiting"
	})
	time.Sleep(1500 * time.Millisecond)
	if m := getVPS(); m.GetStatus().GetVersion() != "0.0.1" || sessionStatus(longSess.SessionID) != "running" {
		t.Fatalf("vps-1 did not wait for idle: version=%q session=%q", m.GetStatus().GetVersion(), sessionStatus(longSess.SessionID))
	}

	// Promote to immediate ("Interrupt and Update Now").
	seenSpool := map[string]bool{}
	if _, err := w.app.client.UpdateMachine(ctx, &localv1.UpdateMachineRequest{MachineId: vps.id, WhenIdle: false}); err != nil {
		t.Fatalf("UpdateMachine(whenIdle=false): %v", err)
	}
	eventually(t, 45*time.Second, "vps-1 restarts onto real 0.0.2 binary", func() bool {
		m := getVPS()
		return m != nil && m.Online && m.GetStatus().GetVersion() == "0.0.2" && m.GetStatus().GetUpdate().GetPhase() == ""
	})

	// Verify real binary on disk + .hermeshd.previous backup + session preserved.
	outVer, err := exec.Command(filepath.Join(vps.binDir, "hermeshd"+exe), "version").Output()
	if err != nil || strings.TrimSpace(string(outVer)) != "0.0.2" {
		t.Fatalf("disk binary version = %q (%v), want 0.0.2", string(outVer), err)
	}
	if _, err := os.Stat(filepath.Join(vps.binDir, ".hermeshd.previous"+exe)); err != nil {
		t.Fatalf("missing .hermeshd.previous backup: %v", err)
	}
	eventually(t, 20*time.Second, "interrupted session cleanly settled to idle (not crashed)", func() bool {
		return sessionStatus(longSess.SessionID) == "idle"
	})

	// Verify E2E-encrypted push notice for 0.0.2 arrived in Relay spool and decrypts cleanly.
	waitUpdatePush := func(wantVer string) {
		t.Helper()
		var matched *sessionv1.Notice
		eventually(t, 20*time.Second, "machine_updated push notice for "+wantVer, func() bool {
			for _, s := range readSpool(t, spool, seenSpool) {
				if s.Payload.Hermesh.K != "machine_updated" {
					continue
				}
				sealed, err := base64.StdEncoding.DecodeString(s.Payload.Hermesh.N)
				if err != nil {
					t.Fatalf("decode sealed notice: %v", err)
				}
				n := &sessionv1.Notice{}
				if err := identity.OpenNotice(pushKey.Bytes(), sealed, n); err != nil {
					t.Fatalf("OpenNotice: %v", err)
				}
				if n.Kind == "machine_updated" && n.MachineId == vps.id && n.Machine == "vps-1" && n.Text == wantVer {
					matched = n
					return true
				}
			}
			return false
		})
		if matched == nil {
			t.Fatalf("did not receive machine_updated notice for %s", wantVer)
		}
	}
	waitUpdatePush("0.0.2")

	// 2. Publish 0.0.3, verify CheckAgents(Recheck) discovers 0.0.3 immediately,
	// and verify WhenIdle=true waits for a short running session to finish naturally before upgrading to 0.0.3.
	rel.publish("0.0.3")
	if _, err := w.app.client.CheckAgents(ctx, &localv1.CheckAgentsRequest{MachineId: vps.id}); err != nil {
		t.Fatalf("CheckAgents: %v", err)
	}
	eventually(t, 10*time.Second, "vps-1 reports AvailableVersion=0.0.3 after CheckAgents", func() bool {
		m := getVPS()
		return m != nil && m.Online && m.GetStatus().GetUpdate().GetAvailableVersion() == "0.0.3"
	})

	shortSess, shortRes := w.startSession(time.Minute, "--project", "vps-1/demo", "--agent", "gemini", "--title", "短任务", "--prompt", "sleep 4s\nsay finished")
	if shortRes.code != 0 || shortSess.SessionID == "" {
		t.Fatalf("start short session: %+v", shortRes)
	}
	eventually(t, 20*time.Second, "short session running", func() bool {
		return sessionStatus(shortSess.SessionID) == "running"
	})
	if _, err := w.app.client.UpdateMachine(ctx, &localv1.UpdateMachineRequest{MachineId: vps.id, WhenIdle: true}); err != nil {
		t.Fatalf("UpdateMachine(whenIdle=true) for 0.0.3: %v", err)
	}
	eventually(t, 10*time.Second, "vps-1 waiting while short session runs", func() bool {
		m := getVPS()
		return m != nil && m.GetStatus().GetUpdate().GetPhase() == "waiting"
	})
	eventually(t, 30*time.Second, "short session completes naturally", func() bool {
		return sessionStatus(shortSess.SessionID) == "idle"
	})
	eventually(t, 45*time.Second, "vps-1 upgrades to 0.0.3 after session finishes", func() bool {
		m := getVPS()
		return m != nil && m.Online && m.GetStatus().GetVersion() == "0.0.3"
	})
	waitUpdatePush("0.0.3")
}

type remoteUpdateFixture struct {
	MachineID  string `json:"machineId"`
	ControlURL string `json:"controlURL"`
}

func TestDesktopRemoteMachineUpdate(t *testing.T) {
	if testing.Short() || runtime.GOOS == "windows" {
		t.Skip("unix desktop e2e")
	}
	if _, err := exec.LookPath("pnpm"); err != nil {
		t.Skip("pnpm not installed")
	}
	rel := newHostReleases(t)
	for _, v := range []string{"0.0.1", "0.0.2", "0.0.3"} {
		rel.add(t, v)
	}
	rel.publish("0.0.1")
	rel.setDownloadDelay(1500 * time.Millisecond)

	fake := filepath.Join(binaries(t), "fakeacp"+exe)
	w := newOwnerMac(t, []string{
		"HERMESH_GEMINI_BIN=" + fake,
		"FAKE_ACP_STATE=" + filepath.Join(t.TempDir(), "fakeacp-owner"),
		"FAKE_ACP_MODELS=gemini-3-pro",
	}, &localv1.GrantSpec{Agents: []string{"gemini"}})
	t.Cleanup(w.owner.stop)

	vps := startSupervisedRemoteMachine(t, w, rel, "vps-1", "0.0.1")
	rel.publish("0.0.2")

	ctx := context.Background()
	eventually(t, 15*time.Second, "vps-1 reports AvailableVersion=0.0.2", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil {
			return false
		}
		for _, m := range res.Machines {
			if m.MachineId == vps.id && m.Online && m.GetStatus().GetUpdate().GetAvailableVersion() == "0.0.2" {
				return true
			}
		}
		return false
	})

	ctl := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/publish" {
			v := r.URL.Query().Get("v")
			rel.publish(v)
			rw.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/fault" {
			rel.setFault(r.URL.Query().Get("mode"))
			rw.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(rw, r)
	}))
	t.Cleanup(ctl.Close)

	f := desktopFixture{
		Socket:   w.sock,
		Sessions: map[string]string{},
		CLI:      filepath.Join(w.bin, "hermesh"+exe),
		CLIEnv:   w.cliEnv,
		RemoteUpdate: &remoteUpdateFixture{
			MachineID:  vps.id,
			ControlURL: ctl.URL,
		},
		owner: w,
	}
	herSpec(t, f, "remote-update.spec.ts")
}

func TestRemoteMachineUpdateChaosAndFaultsE2E(t *testing.T) {
	if testing.Short() || runtime.GOOS == "windows" {
		t.Skip("unix chaos multi-process e2e")
	}
	ctx := context.Background()
	rel := newHostReleases(t)
	rel.add(t, "0.0.1")
	rel.add(t, "0.0.2")
	rel.addBroken(t, "0.0.2-rc1")
	rel.publish("0.0.1")

	fake := filepath.Join(binaries(t), "fakeacp"+exe)
	w := newOwnerMac(t, []string{
		"HERMESH_GEMINI_BIN=" + fake,
		"FAKE_ACP_STATE=" + filepath.Join(t.TempDir(), "fakeacp-chaos"),
	}, &localv1.GrantSpec{Agents: []string{"gemini"}})
	t.Cleanup(w.owner.stop)

	spool := filepath.Join(t.TempDir(), "push")
	w.relayArgs = append(w.relayArgs, "--push-spool", spool)
	w.restartRelay()
	eventually(t, 30*time.Second, "owner back on relay", func() bool {
		r := w.cli(30*time.Second, "project", "list")
		return r.code == 0 && strings.Contains(r.stdout, "owner-mac/demo")
	})

	pushKey, _ := ecdh.X25519().GenerateKey(rand.Reader)
	eventually(t, 15*time.Second, "RegisterPush", func() bool {
		_, err := w.app.client.RegisterPush(ctx, &localv1.RegisterPushRequest{
			Token:           "iphone-chaos-token",
			Environment:     "development",
			NoticePublicKey: pushKey.PublicKey().Bytes(),
			Kinds:           []string{"question", "failure"},
		})
		return err == nil
	})

	vps := startSupervisedRemoteMachine(t, w, rel, "vps-chaos", "0.0.1")
	getVPS := func() *localv1.Machine {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil {
			return nil
		}
		for _, m := range res.Machines {
			if m.MachineId == vps.id {
				return m
			}
		}
		return nil
	}

	// Calling UpdateMachine on an offline/nonexistent machine fails cleanly without panic.
	if _, err := w.app.client.UpdateMachine(ctx, &localv1.UpdateMachineRequest{MachineId: "m_nonexistent_offline"}); err == nil {
		t.Fatal("expected error calling UpdateMachine on nonexistent/offline machine")
	}

	rel.publish("0.0.2")
	eventually(t, 15*time.Second, "vps-chaos sees 0.0.2 available", func() bool {
		return getVPS().GetStatus().GetUpdate().GetAvailableVersion() == "0.0.2"
	})

	seenSpool := map[string]bool{}
	waitPush := func(wantKind, wantSubstr string) {
		t.Helper()
		eventually(t, 20*time.Second, wantKind+" push containing "+wantSubstr, func() bool {
			for _, s := range readSpool(t, spool, seenSpool) {
				if s.Payload.Hermesh.K != wantKind {
					continue
				}
				sealed, err := base64.StdEncoding.DecodeString(s.Payload.Hermesh.N)
				if err != nil {
					t.Fatalf("decode sealed notice: %v", err)
				}
				n := &sessionv1.Notice{}
				if err := identity.OpenNotice(pushKey.Bytes(), sealed, n); err != nil {
					t.Fatalf("OpenNotice: %v", err)
				}
				if n.Kind == wantKind && n.MachineId == vps.id && strings.Contains(n.Text, wantSubstr) {
					return true
				}
			}
			return false
		})
	}

	expectFailedAttempt := func(desc, wantErrSubstr string) {
		t.Helper()
		prevReqID := getVPS().GetStatus().GetUpdate().GetRequestId()
		if _, err := w.app.client.UpdateMachine(ctx, &localv1.UpdateMachineRequest{MachineId: vps.id, WhenIdle: false}); err != nil {
			t.Fatalf("%s UpdateMachine: %v", desc, err)
		}
		eventually(t, 20*time.Second, desc+" transitions to failed", func() bool {
			u := getVPS().GetStatus().GetUpdate()
			return u != nil && u.RequestId != prevReqID && u.Phase == "failed" && strings.Contains(u.Error, wantErrSubstr)
		})
		waitPush("machine_update_failed", wantErrSubstr)
		// Staged .new file must be cleaned up and live 0.0.1 binary must remain intact.
		if _, err := os.Stat(filepath.Join(vps.binDir, ".hermeshd.new"+exe)); !os.IsNotExist(err) {
			t.Fatalf("%s left .hermeshd.new behind: %v", desc, err)
		}
		outVer, err := exec.Command(filepath.Join(vps.binDir, "hermeshd"+exe), "version").Output()
		if err != nil || strings.TrimSpace(string(outVer)) != "0.0.1" {
			t.Fatalf("%s corrupted live binary: %q (%v)", desc, string(outVer), err)
		}
	}

	// Fault 1: Release CDN HTTP 503 outage.
	rel.setFault("http503")
	expectFailedAttempt("HTTP 503 outage", "503")

	// Fault 2: Forged / corrupted ECDSA signature on checksums.txt.sig.
	rel.setFault("badSig")
	expectFailedAttempt("forged ECDSA signature", "checksum signature does not verify")

	// Fault 3: Abrupt TCP connection reset halfway through downloading binary.
	rel.setFault("dropBinaryConn")
	expectFailedAttempt("TCP drop mid-download", "")

	// Fault 4: MITM bit-flip inside downloaded binary (checksum mismatch).
	rel.setFault("corruptBinary")
	expectFailedAttempt("MITM binary bit-flip", "does not match its checksum")

	// Fault 5: Signed & checksum-valid binary that crashes on startup smoke check ("hermeshd version" exits 1).
	rel.setFault("")
	rel.publish("0.0.2-rc1")
	expectFailedAttempt("broken binary smoke test", "does not start as 0.0.2-rc1")

	// Fault 6: Concurrent 5-caller UpdateMachine storm + Relay goes OFFLINE right while vps-chaos swaps binary & restarts!
	rel.publish("0.0.2")
	rel.setDownloadDelay(1500 * time.Millisecond)
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			_, _ = w.app.client.UpdateMachine(ctx, &localv1.UpdateMachineRequest{MachineId: vps.id, WhenIdle: false})
		})
	}
	wg.Wait()

	// Take the Relay completely offline while vps-chaos finishes installing 0.0.2 and restarts!
	w.relay.stop()
	eventually(t, 20*time.Second, "vps-chaos upgrades binary on disk to 0.0.2 while Relay is offline", func() bool {
		out, err := exec.Command(filepath.Join(vps.binDir, "hermeshd"+exe), "version").Output()
		return err == nil && strings.TrimSpace(string(out)) == "0.0.2"
	})
	rel.setDownloadDelay(0)

	// Bring Relay back: vps-chaos must reconnect on 0.0.2 AND deliver the queued machine_updated push notice!
	w.startRelay()
	eventually(t, 45*time.Second, "vps-chaos reconnects to recovered Relay on 0.0.2", func() bool {
		m := getVPS()
		return m != nil && m.Online && m.GetStatus().GetVersion() == "0.0.2"
	})
	waitPush("machine_updated", "0.0.2")

	// Fault 7: Downgrade attempt (release server rolled back to 0.0.1 while vps-chaos is on 0.0.2).
	rel.publish("0.0.1")
	_, _ = w.app.client.CheckAgents(ctx, &localv1.CheckAgentsRequest{MachineId: vps.id})
	if _, err := w.app.client.UpdateMachine(ctx, &localv1.UpdateMachineRequest{MachineId: vps.id, WhenIdle: false}); err != nil {
		t.Fatalf("UpdateMachine on older release: %v", err)
	}
	time.Sleep(1500 * time.Millisecond)
	if m := getVPS(); m.GetStatus().GetVersion() != "0.0.2" || m.GetStatus().GetUpdate().GetAvailableVersion() != "" {
		t.Fatalf("downgrade guard failed: version=%q avail=%q", m.GetStatus().GetVersion(), m.GetStatus().GetUpdate().GetAvailableVersion())
	}
}

func iphoneRemoteUpdate(t *testing.T, w *ownerMac, mux *http.ServeMux) {
	t.Helper()
	ctx := context.Background()
	rel := newHostReleases(t)
	for _, v := range []string{"0.0.1", "0.0.2", "0.0.3"} {
		rel.add(t, v)
	}
	rel.publish("0.0.1")
	rel.setDownloadDelay(2 * time.Second)

	vps := startSupervisedRemoteMachine(t, w, rel, "vps-1", "0.0.1")
	if _, err := w.app.client.AddProject(ctx, &localv1.AddProjectRequest{
		MachineId: vps.id,
		ProjectId: "srv",
		Path:      gitRepo(t, map[string]string{"README.md": "# srv\n"}),
	}); err != nil {
		t.Fatal(err)
	}
	rel.publish("0.0.2")
	eventually(t, 15*time.Second, "vps-1 reports AvailableVersion=0.0.2", func() bool {
		res, err := w.app.client.ListMachines(ctx, &localv1.ListMachinesRequest{})
		if err != nil {
			return false
		}
		for _, m := range res.Machines {
			if m.MachineId == vps.id && m.Online && m.GetStatus().GetUpdate().GetAvailableVersion() == "0.0.2" {
				return true
			}
		}
		return false
	})

	mux.HandleFunc("POST /remote-update-busy", func(rw http.ResponseWriter, r *http.Request) {
		s, res := w.startSession(time.Minute, "--project", "vps-1/srv", "--agent", "gemini", "--title", "手机升级前任务", "--prompt", "sleep 20s\nsay 跑完啦")
		if res.code != 0 || s.SessionID == "" {
			http.Error(rw, fmt.Sprintf("startSession: %+v", res), http.StatusInternalServerError)
			return
		}
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			lm, err := w.app.client.ListMachines(r.Context(), &localv1.ListMachinesRequest{})
			if err == nil {
				for _, m := range lm.Machines {
					if m.MachineId == vps.id && m.GetStatus().GetRunningSessions() > 0 {
						rw.Header().Set("Content-Type", "application/json")
						fmt.Fprint(rw, "{}")
						return
					}
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		http.Error(rw, "session did not appear running on vps-1", http.StatusGatewayTimeout)
	})

	mux.HandleFunc("POST /remote-update-publish", func(rw http.ResponseWriter, r *http.Request) {
		v := r.URL.Query().Get("v")
		rel.setDownloadDelay(10 * time.Second)
		rel.publish(v)
		_, _ = w.app.client.CheckAgents(r.Context(), &localv1.CheckAgentsRequest{MachineId: vps.id})
		rw.Header().Set("Content-Type", "application/json")
		fmt.Fprint(rw, "{}")
	})
}

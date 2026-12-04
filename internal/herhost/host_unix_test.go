//go:build unix

package herhost

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	herv1 "github.com/hermeshai/hermesh/gen/go/hermesh/her/v1"
	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	"github.com/hermeshai/hermesh/internal/herhost/hertest"
)

// startHost runs a Host on a private her until it answers.
func startHost(t *testing.T) (h *Host, home, sock string) {
	bin := hertest.Bin(t)
	home = hertest.Home(t, bin)
	sock = shortSocket(t)
	h = New(Config{Bin: bin, Socket: sock, Env: os.Environ, Version: "test"})
	h.Start()
	t.Cleanup(h.Stop)
	eventually(t, func() bool { return h.Status().Running })
	return h, home, sock
}

// shortSocket is a socket path in a new private folder, short enough for her.
func shortSocket(t *testing.T) string {
	dir, err := os.MkdirTemp("", "hh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "her.sock")
}

// lockPID is the her holding the lock beside sock.
func lockPID(t *testing.T, sock string) int {
	var rec struct {
		PID int `json:"pid"`
	}
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(sock), "her.lock"))
	json.Unmarshal(b, &rec)
	return rec.PID
}

func call(t *testing.T, h *Host, conn, method string, params any) json.RawMessage {
	t.Helper()
	var p []byte
	if params != nil {
		p, _ = json.Marshal(params)
	}
	res, err := h.Call(context.Background(), &herv1.CallRequest{ConnectionId: conn, Request: &herv1.Request{Method: method, Params: p}})
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	if e := res.Response.Error; e != nil {
		t.Fatalf("%s: her's error %d %s", method, e.Code, e.Message)
	}
	return res.Response.Result
}

// defaultBot is the id of her's default assistant in a bots/subscribe result.
func defaultBot(t *testing.T, result []byte) string {
	var list struct {
		Bots []struct {
			ID      string `json:"id"`
			Default bool   `json:"default"`
		} `json:"bots"`
	}
	json.Unmarshal(result, &list)
	for _, b := range list.Bots {
		if b.Default {
			return b.ID
		}
	}
	t.Fatalf("no default assistant in %s", result)
	return ""
}

// saysHello is a bots/changed in which an assistant's last message is "hello".
func saysHello(method string, params []byte) bool {
	var c struct {
		Bots []bot `json:"bots"`
	}
	json.Unmarshal(params, &c)
	return method == "bots/changed" && len(c.Bots) == 1 && c.Bots[0].Last != nil && c.Bots[0].Last.From == "bot" && c.Bots[0].Last.Text == "hello"
}

const hello = "[[mock:send:hello]] hi"

// Her on: her runs and answers, its status kept current; an Open stream holds
// a connection that Calls act on, and her's answer comes as its
// notifications; the root-signed commands' ways work; her that dies is
// started again; Her off stops her.
func TestHost(t *testing.T) {
	h, home, sock := startHost(t)
	ctx := context.Background()
	if st := h.Status(); !st.Enabled || st.Version == "" || st.Error != "" {
		t.Fatalf("status %v", st)
	}
	// What the owner's devices may call here: her's methods the list allows (docs/version-skew.md §6.1).
	if m := h.Status().Methods; !slices.Contains(m, "bots/memory") || slices.Contains(m, "server/shutdown") || slices.Contains(m, "ai_consent/status") {
		t.Fatalf("methods %v", m)
	}
	eventually(t, func() bool { return h.Status().ModelReady })

	events := make(chan *herv1.OpenEvent, 4096)
	octx, cancel := context.WithCancel(ctx)
	defer cancel()
	openDone := make(chan error, 1)
	go func() {
		openDone <- h.Open(octx, &herv1.OpenRequest{Setup: []*herv1.Request{{Method: "bots/subscribe"}}}, func(e *herv1.OpenEvent) error {
			events <- e
			return nil
		})
	}()
	opened := (<-events).GetOpened()
	if opened.GetConnectionId() == "" || len(opened.GetResponses()) != 1 {
		t.Fatalf("opened %v", opened)
	}
	botID := defaultBot(t, opened.Responses[0].Result)
	var open struct {
		SessionID string `json:"session_id"`
	}
	json.Unmarshal(call(t, h, opened.ConnectionId, "bots/open", map[string]any{"bot_id": botID}), &open)
	call(t, h, opened.ConnectionId, "session/op", map[string]any{"session_id": open.SessionID, "op": map[string]any{"type": "prompt", "input": []any{map[string]string{"type": "text", "text": hello}}}})
	for deadline := time.After(30 * time.Second); ; {
		select {
		case e := <-events:
			if n := e.GetNotification(); n != nil && saysHello(n.Method, n.Params) {
				goto answered
			}
		case <-deadline:
			t.Fatal("no answer on the stream")
		}
	}
answered:
	eventually(t, func() bool {
		st := h.Status()
		return st.Latest.GetText() == "hello" && st.Latest.GetBotId() == botID && st.Latest.GetBotName() != "" && st.Unread > 0
	})

	call(t, h, "", "models/list", nil)
	_, err := h.Call(ctx, &herv1.CallRequest{ConnectionId: "gone", Request: &herv1.Request{Method: "models/list"}})
	code(t, err, connect.CodeNotFound)
	// Full access, as the owner's devices set it: on the conversation.
	if _, err := h.Call(ctx, &herv1.CallRequest{ConnectionId: opened.ConnectionId, Request: &herv1.Request{Method: "session/op",
		Params: []byte(`{"session_id":"` + open.SessionID + `","op":{"type":"set_permission_mode","mode":"bypass-permissions"}}`)}}); err != nil {
		t.Fatal(err)
	}

	// SetHerAssistantMode's way, which older devices sign.
	if err := h.AssistantMode(ctx, botID, "bypass-permissions"); err != nil {
		t.Fatal(err)
	}
	var snap struct {
		Snapshot struct {
			Session struct {
				PermissionMode string `json:"permission_mode"`
			} `json:"session"`
		} `json:"snapshot"`
	}
	json.Unmarshal(call(t, h, "", "bots/open", map[string]any{"bot_id": botID, "history_limit": 0}), &snap)
	if snap.Snapshot.Session.PermissionMode != "bypass-permissions" {
		t.Fatalf("mode %q", snap.Snapshot.Session.PermissionMode)
	}
	code(t, h.AssistantMode(ctx, botID, "full-auto"), connect.CodeInvalidArgument)

	// SetHerCommandConnector's way: added, changed, removed.
	servers := func() map[string]map[string]any {
		var r struct {
			Config struct {
				MCPServers map[string]map[string]any `json:"mcp_servers"`
			} `json:"config"`
		}
		json.Unmarshal(call(t, h, "", "config/read", map[string]any{}), &r)
		return r.Config.MCPServers
	}
	if err := h.CommandConnector(ctx, &identityv1.SetHerCommandConnector{Name: "notes", Command: "/bin/cat", Args: []string{"-u"}, Env: map[string]string{"NOTES": "1"}}); err != nil {
		t.Fatal(err)
	}
	if s := servers()["notes"]; s["command"] != "/bin/cat" || len(s["args"].([]any)) != 1 || s["env"].(map[string]any)["NOTES"] != "1" {
		t.Fatalf("added %v", s)
	}
	if err := h.CommandConnector(ctx, &identityv1.SetHerCommandConnector{Name: "notes", Command: "/bin/cat"}); err != nil {
		t.Fatal(err)
	}
	if s := servers()["notes"]; s["command"] != "/bin/cat" || s["args"] != nil || s["env"] != nil {
		t.Fatalf("changed %v", s)
	}
	if err := h.CommandConnector(ctx, &identityv1.SetHerCommandConnector{Name: "notes", Remove: true}); err != nil {
		t.Fatal(err)
	}
	if s, ok := servers()["notes"]; ok {
		t.Fatalf("still there: %v", s)
	}
	code(t, h.CommandConnector(ctx, &identityv1.SetHerCommandConnector{Name: "a.b", Command: "/bin/cat"}), connect.CodeInvalidArgument)
	code(t, h.CommandConnector(ctx, &identityv1.SetHerCommandConnector{Name: "badcmd", Command: "${HOME}/bin/cat"}), connect.CodeInvalidArgument)
	code(t, h.CommandConnector(ctx, &identityv1.SetHerCommandConnector{Name: "badbat", Command: "npx.cmd"}), connect.CodeInvalidArgument)
	code(t, h.CommandConnector(ctx, &identityv1.SetHerCommandConnector{Name: "badarg", Command: "/bin/cat", Args: []string{"${credential:mcp.badarg.TOKEN}"}}), connect.CodeInvalidArgument)
	code(t, h.CommandConnector(ctx, &identityv1.SetHerCommandConnector{Name: "badenv", Command: "/bin/cat", Env: map[string]string{"LD_PRELOAD": "/tmp/x.so"}}), connect.CodeInvalidArgument)
	code(t, h.CommandConnector(ctx, &identityv1.SetHerCommandConnector{Name: "badcred", Command: "/bin/cat", Env: map[string]string{"API_KEY": "${credential:mcp.other.API_KEY}"}}), connect.CodeInvalidArgument)
	// Existing HTTP connector cannot be implicitly overwritten by a command connector of the same name.
	call(t, h, "", "config/write", map[string]any{"layer": "user", "edits": []any{map[string]any{"key_path": "mcp_servers.remote", "value": map[string]any{"url": "https://example.com/mcp"}}}})
	code(t, h.CommandConnector(ctx, &identityv1.SetHerCommandConnector{Name: "remote", Command: "/bin/cat"}), connect.CodeFailedPrecondition)
	call(t, h, "", "config/write", map[string]any{"layer": "user", "edits": []any{map[string]any{"key_path": "mcp_servers.remote", "value": nil}}})

	// Files into the assistant's folder and back.
	p, err := upload(h, botID, "a.txt", 3, "abc")
	if want, _ := filepath.EvalSymlinks(filepath.Join(home, "bots", botID, "files")); err != nil || p != filepath.Join(want, "uploads", "a.txt") {
		t.Fatalf("%s, %v", p, err)
	}
	if _, data, err := download(h, botID, "uploads/a.txt"); err != nil || data != "abc" {
		t.Fatalf("%q, %v", data, err)
	}

	// her dies: the stream holding a connection ends, and her is started again.
	pid := lockPID(t, sock)
	syscall.Kill(pid, syscall.SIGKILL)
	select {
	case err := <-openDone:
		code(t, err, connect.CodeUnavailable)
	case <-time.After(30 * time.Second):
		t.Fatal("the stream outlived her")
	}
	eventually(t, func() bool { return h.Status().Running && lockPID(t, sock) != pid })
	pid = lockPID(t, sock)

	h.Stop()
	if st := h.Status(); st.Enabled || st.Running {
		t.Fatalf("status %v", st)
	}
	if syscall.Kill(pid, 0) == nil {
		t.Fatal("her still runs")
	}
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Fatalf("socket: %v", err)
	}
	_, err = h.Call(ctx, &herv1.CallRequest{Request: &herv1.Request{Method: "models/list"}})
	code(t, err, connect.CodeFailedPrecondition)
}

// A her an earlier hermeshd left running on the socket is stopped, so that
// the new one can listen there.
func TestHostStopsAStaleHer(t *testing.T) {
	bin := hertest.Bin(t)
	hertest.Home(t, bin)
	sock := shortSocket(t)
	stale := exec.Command(bin, "serve", "--listen", "unix://"+sock)
	stale.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := stale.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stale.Process.Kill() })
	exited := make(chan struct{})
	go func() {
		stale.Wait()
		close(exited)
	}()
	eventually(t, func() bool { return lockPID(t, sock) == stale.Process.Pid })

	h := New(Config{Bin: bin, Socket: sock, Env: os.Environ, Version: "test"})
	h.Start()
	t.Cleanup(h.Stop)
	eventually(t, func() bool { return h.Status().Running })
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the stale her still runs")
	}
	if lockPID(t, sock) == stale.Process.Pid {
		t.Fatal("the socket is still the stale her's")
	}
}

// her that cannot start says why in the status, and requests say so too.
func TestHostSaysWhyHerFails(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "her")
	os.WriteFile(bin, []byte("#!/bin/sh\necho 'her: the keychain is locked' >&2\nexit 3\n"), 0o755)
	h := New(Config{Bin: bin, Socket: shortSocket(t), Env: os.Environ})
	h.Start()
	defer h.Stop()
	eventually(t, func() bool { return strings.Contains(h.Status().Error, "the keychain is locked") })
	if st := h.Status(); !st.Enabled || st.Running {
		t.Fatalf("status %v", st)
	}
	_, err := h.Call(context.Background(), &herv1.CallRequest{Request: &herv1.Request{Method: "models/list"}})
	if code(t, err, connect.CodeUnavailable); !strings.Contains(err.Error(), "the keychain is locked") {
		t.Fatal(err)
	}
}

// On a Mac and on Linux her runs with computer use on unless the owner's
// configuration turns it off (HER_DESKTOP=on); hermeshd's own HER_DESKTOP
// wins.
func TestHostTurnsComputerUseOn(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "her")
	os.WriteFile(bin, []byte("#!/bin/sh\necho \"her: desktop ${HER_DESKTOP-unset}\" >&2\nexit 3\n"), 0o755)
	without := func() []string {
		return slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "HER_DESKTOP=") })
	}
	for _, c := range []struct {
		env  func() []string
		want string
	}{
		{without, map[bool]string{true: "on", false: "unset"}[runtime.GOOS == "darwin" || runtime.GOOS == "linux"]},
		{func() []string { return append(without(), "HER_DESKTOP=off") }, "off"},
	} {
		h := New(Config{Bin: bin, Socket: shortSocket(t), Env: c.env})
		h.Start()
		eventually(t, func() bool { return strings.Contains(h.Status().Error, "her: desktop ") })
		if err := h.Status().Error; !strings.Contains(err, "her: desktop "+c.want) {
			t.Errorf("want HER_DESKTOP %s: %s", c.want, err)
		}
		h.Stop()
	}
}

// The console over HTTP, as packages/her-client's httpTransport uses it: a
// connection as server-sent events, `opened` first, then her's
// notifications as unnamed events; requests on it by Her-Connection, or on a
// connection of their own when it names none still open.
func TestConsoleWithHer(t *testing.T) {
	h, _, _ := startHost(t)
	srv := httptest.NewServer(h)
	defer srv.Close()
	res, err := http.Get(srv.URL + "/her/console/events")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("%d %s", res.StatusCode, res.Header)
	}
	events := bufio.NewReader(res.Body)
	// next is the next event: its name ("" for unnamed) and data.
	next := func() (string, string) {
		var name, data string
		for {
			line, err := events.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			switch line = strings.TrimSuffix(line, "\n"); {
			case line == "":
				return name, data
			case strings.HasPrefix(line, "event: "):
				name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data = strings.TrimPrefix(line, "data: ")
			}
		}
	}
	name, data := next()
	var opened struct {
		ConnectionID string `json:"connection_id"`
	}
	if json.Unmarshal([]byte(data), &opened); name != "opened" || opened.ConnectionID == "" {
		t.Fatalf("first event %q %q", name, data)
	}
	rpc := func(conn, body string) (int, map[string]json.RawMessage) {
		req, _ := http.NewRequest("POST", srv.URL+"/her/console/rpc", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if conn != "" {
			req.Header.Set("Her-Connection", conn)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]json.RawMessage
		json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	status, out := rpc(opened.ConnectionID, `{"jsonrpc":"2.0","id":"a-7","method":"bots/subscribe"}`)
	if status != 200 || string(out["id"]) != `"a-7"` || out["result"] == nil {
		t.Fatalf("%d %s", status, out)
	}
	botID := defaultBot(t, out["result"])
	status, out = rpc(opened.ConnectionID, `{"jsonrpc":"2.0","id":8,"method":"bots/open","params":{"bot_id":"`+botID+`"}}`)
	var open struct {
		SessionID string `json:"session_id"`
	}
	if json.Unmarshal(out["result"], &open); status != 200 || open.SessionID == "" {
		t.Fatalf("%d %s", status, out)
	}
	if status, out = rpc(opened.ConnectionID, `{"jsonrpc":"2.0","id":9,"method":"session/op","params":{"session_id":"`+open.SessionID+`","op":{"type":"prompt","input":[{"type":"text","text":"`+hello+`"}]}}}`); status != 200 {
		t.Fatalf("%d %s", status, out)
	}
	for deadline := time.Now().Add(30 * time.Second); ; {
		if time.Now().After(deadline) {
			t.Fatal("no answer on the stream")
		}
		name, data := next()
		var n struct {
			JSONRPC string          `json:"jsonrpc"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if json.Unmarshal([]byte(data), &n); name != "" || n.JSONRPC != "2.0" || n.Method == "" {
			t.Fatalf("event %q %q", name, data)
		}
		if saysHello(n.Method, n.Params) {
			break
		}
	}
	// her's own errors are answers; a connection named that is gone is replaced.
	if status, out = rpc("gone", `{"jsonrpc":"2.0","id":10,"method":"bots/open","params":{"bot_id":"no-such-bot"}}`); status != 200 || out["error"] == nil || out["result"] != nil {
		t.Fatalf("%d %s", status, out)
	}
	if status, out = rpc("", `{"jsonrpc":"2.0","id":11,"method":"models/list"}`); status != 200 || out["result"] == nil {
		t.Fatalf("%d %s", status, out)
	}
}

func TestHerFakeServeHelperProcess(t *testing.T) {
	if os.Getenv("HER_FAKE_SERVE_HELPER") != "1" {
		return
	}
	var sock string
	for i := 0; i < len(os.Args); i++ {
		if os.Args[i] == "--listen" && i+1 < len(os.Args) {
			sock = strings.TrimPrefix(os.Args[i+1], "unix://")
		}
	}
	if sock == "" {
		os.Exit(2)
	}
	if logPath := os.Getenv("HER_ENV_LOG"); logPath != "" {
		line := strings.Join([]string{
			os.Getenv("HTTPS_PROXY"),
			os.Getenv("NO_PROXY"),
		}, "|") + "\n"
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err == nil {
			_, _ = f.WriteString(line)
			_ = f.Close()
		}
	}

	_ = os.Remove(sock)
	lockFile := filepath.Join(filepath.Dir(sock), "her.lock")
	lockJSON, _ := json.Marshal(map[string]int{"pid": os.Getpid()})
	_ = os.WriteFile(lockFile, lockJSON, 0o600)

	ln, err := net.Listen("unix", sock)
	if err != nil {
		os.Exit(3)
	}
	defer ln.Close()

	busyMarker := os.Getenv("HER_BUSY_MARKER")
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func(nc net.Conn) {
			defer nc.Close()
			var wmu sync.Mutex
			writeLine := func(s string) {
				wmu.Lock()
				_, _ = nc.Write([]byte(s + "\n"))
				wmu.Unlock()
			}
			sc := bufio.NewScanner(nc)
			for sc.Scan() {
				var req map[string]any
				if json.Unmarshal(sc.Bytes(), &req) != nil {
					return
				}
				switch req["method"] {
				case "initialize":
					writeLine(`{"jsonrpc":"2.0","id":1,"result":{"protocol_version":2,"server_info":{"name":"her","version":"9.9"},"capabilities":{"methods":["bots/subscribe","models/list"]}}}`)
				case "bots/subscribe":
					isBusy := false
					if busyMarker != "" {
						if _, err := os.Stat(busyMarker); err == nil {
							isBusy = true
						}
					}
					idRaw, _ := json.Marshal(req["id"])
					if isBusy {
						writeLine(`{"jsonrpc":"2.0","id":` + string(idRaw) + `,"result":{"bots":[{"id":"b1","name":"Her","default":true,"typing":true}]}}`)
						go func() {
							for {
								if _, err := os.Stat(busyMarker); err != nil {
									writeLine(`{"jsonrpc":"2.0","method":"bots/changed","params":{"bots":[{"id":"b1","name":"Her","default":true,"typing":false}]}}`)
									return
								}
								time.Sleep(20 * time.Millisecond)
							}
						}()
					} else {
						writeLine(`{"jsonrpc":"2.0","id":` + string(idRaw) + `,"result":{"bots":[{"id":"b1","name":"Her","default":true,"typing":false}]}}`)
					}
				case "models/list":
					idRaw, _ := json.Marshal(req["id"])
					writeLine(`{"jsonrpc":"2.0","id":` + string(idRaw) + `,"result":{"models":[{"id":"mock-1","ready":true}]}}`)
				default:
					if req["id"] != nil {
						idRaw, _ := json.Marshal(req["id"])
						writeLine(`{"jsonrpc":"2.0","id":` + string(idRaw) + `,"error":{"code":-32601,"message":"method not found"}}`)
					}
				}
			}
		}(c)
	}
}

func TestHostRefreshEnvHotReload(t *testing.T) {
	dir := t.TempDir()
	envLog := filepath.Join(dir, "her-env.log")
	busyMarker := filepath.Join(dir, "her-busy")
	if err := os.WriteFile(busyMarker, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(dir, "her-wrap")
	script := "#!/bin/sh\nexport HER_FAKE_SERVE_HELPER=1\nexport HER_ENV_LOG=\"" + envLog + "\"\nexport HER_BUSY_MARKER=\"" + busyMarker + "\"\nexec \"" + os.Args[0] + "\" -test.run=^TestHerFakeServeHelperProcess$ -- \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	curProxy := "http://127.0.0.1:7890"
	curNoProxy := "127.0.0.1,localhost,::1"
	sock := shortSocket(t)
	h := New(Config{
		Bin:     wrapper,
		Socket:  sock,
		Version: "test",
		Env: func() []string {
			mu.Lock()
			p, np := curProxy, curNoProxy
			mu.Unlock()
			return append(os.Environ(), "HTTPS_PROXY="+p, "NO_PROXY="+np)
		},
	})
	h.Start()
	t.Cleanup(h.Stop)
	eventually(t, func() bool { return h.Status().Running && h.Busy() == 1 })
	pid1 := lockPID(t, sock)

	// 1. While Her is busy (in-flight turn), RefreshEnv must defer restart without killing pid1.
	mu.Lock()
	curProxy = "http://127.0.0.1:9090"
	curNoProxy = "127.0.0.1,localhost,::1,*.corp"
	mu.Unlock()
	h.RefreshEnv()
	time.Sleep(150 * time.Millisecond)
	if got := lockPID(t, sock); got != pid1 {
		t.Fatalf("RefreshEnv killed busy Her mid-turn: pid %d -> %d", pid1, got)
	}

	// 2. Completing the busy turn triggers automatic restart with the queued proxy env!
	_ = os.Remove(busyMarker)
	var pid2 int
	eventually(t, func() bool {
		pid2 = lockPID(t, sock)
		if !h.Status().Running || pid2 == 0 || pid2 == pid1 {
			return false
		}
		b, _ := os.ReadFile(envLog)
		return strings.Contains(string(b), "http://127.0.0.1:9090|127.0.0.1,localhost,::1,*.corp\n")
	})

	// 3. While Her is idle (Busy == 0), switching to Direct restarts Her immediately with NO_PROXY=*.
	mu.Lock()
	curProxy = ""
	curNoProxy = "*"
	mu.Unlock()
	h.RefreshEnv()
	eventually(t, func() bool {
		pid3 := lockPID(t, sock)
		if !h.Status().Running || pid3 == 0 || pid3 == pid2 {
			return false
		}
		b, _ := os.ReadFile(envLog)
		return strings.Contains(string(b), "|*\n")
	})
}

func TestFullAccessCoversTopicConversationsAndSubAgents(t *testing.T) {
	h, _, _ := startHost(t)
	ctx := context.Background()
	eventually(t, func() bool { return h.Status().ModelReady })

	listed := call(t, h, "", "bots/subscribe", nil)
	botID := defaultBot(t, listed)

	// Start two topic conversations while Her is still in manual mode.
	var c1, c2 struct {
		SessionID string `json:"session_id"`
	}
	json.Unmarshal(call(t, h, "", "bots/conversation_new", map[string]any{"bot_id": botID}), &c1)
	json.Unmarshal(call(t, h, "", "bots/conversation_new", map[string]any{"bot_id": botID}), &c2)
	if c1.SessionID == "" || c2.SessionID == "" {
		t.Fatalf("conversations: %q %q", c1.SessionID, c2.SessionID)
	}

	events := make(chan *herv1.OpenEvent, 4096)
	octx, cancel := context.WithCancel(ctx)
	defer cancel()
	openParams, _ := json.Marshal(map[string]any{"bot_id": botID, "conversation": c1.SessionID})
	go func() {
		_ = h.Open(octx, &herv1.OpenRequest{Setup: []*herv1.Request{{Method: "bots/open", Params: openParams}}}, func(e *herv1.OpenEvent) error {
			events <- e
			return nil
		})
	}()
	opened := (<-events).GetOpened()
	connID := opened.GetConnectionId()

	// 1. Trigger an approval card in topic conversation c1 (exact screenshot flow: Her runs a bash command).
	call(t, h, connID, "session/op", map[string]any{
		"session_id": c1.SessionID,
		"op": map[string]any{
			"type":  "prompt",
			"input": []any{map[string]string{"type": "text", "text": "[[mock:confirm:touch first.txt]] check agy"}},
		},
	})

	var firstCallID string
	for deadline := time.After(15 * time.Second); firstCallID == ""; {
		select {
		case e := <-events:
			n := e.GetNotification()
			if n == nil || n.Method != "session/event" {
				continue
			}
			var p struct {
				SessionID string `json:"session_id"`
				Event     struct {
					Type   string `json:"type"`
					CallID string `json:"call_id"`
				} `json:"event"`
			}
			if json.Unmarshal(n.Params, &p) == nil && p.SessionID == c1.SessionID && p.Event.Type == "approval_requested" {
				firstCallID = p.Event.CallID
			}
		case <-deadline:
			t.Fatal("timed out waiting for initial approval_requested")
		}
	}

	// 2. User taps "Turn On Full Access & Allow" (SetHerAssistantMode + approve once).
	// Enabling Full Access may already settle the pending command before the follow-up approve op arrives,
	// so `approval_not_pending` is accepted cleanly just as HerChat.swift and HerPage.tsx do.
	if err := h.AssistantMode(ctx, botID, "bypass-permissions"); err != nil {
		t.Fatal(err)
	}
	approveParams, _ := json.Marshal(map[string]any{
		"session_id": c1.SessionID,
		"op": map[string]any{
			"type":     "approval",
			"call_id":  firstCallID,
			"decision": map[string]string{"type": "approve"},
		},
	})
	approveRes, err := h.Call(ctx, &herv1.CallRequest{
		ConnectionId: connID,
		Request:      &herv1.Request{Method: "session/op", Params: approveParams},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rpcErr := approveRes.GetResponse().GetError(); rpcErr != nil && rpcErr.GetCode() != -32015 {
		t.Fatalf("unexpected error on follow-up approve: %d %s (%s)", rpcErr.GetCode(), rpcErr.GetMessage(), rpcErr.GetData())
	}

	// Wait for the first turn to finish.
	for deadline := time.After(15 * time.Second); ; {
		select {
		case e := <-events:
			n := e.GetNotification()
			if n == nil || n.Method != "session/event" {
				continue
			}
			var p struct {
				SessionID string `json:"session_id"`
				Event     struct {
					Type string `json:"type"`
				} `json:"event"`
			}
			if json.Unmarshal(n.Params, &p) == nil && p.SessionID == c1.SessionID && p.Event.Type == "idle" {
				goto firstDone
			}
		case <-deadline:
			t.Fatal("timed out waiting for first turn idle")
		}
	}
firstDone:

	// 3. Now in topic conversation c1, Her spawns sub-agents ([[mock:relay_run:...]]) that run bash commands.
	// Neither Her nor the sub-agents may ask for approval!
	call(t, h, connID, "session/op", map[string]any{
		"session_id": c1.SessionID,
		"op": map[string]any{
			"type":  "prompt",
			"input": []any{map[string]string{"type": "text", "text": "[[mock:relay_run:touch sub1.txt|touch sub2.txt]]帮我处理"}},
		},
	})

	sawReport := false
	for deadline := time.After(20 * time.Second); !sawReport; {
		select {
		case e := <-events:
			n := e.GetNotification()
			if n == nil || n.Method != "session/event" {
				continue
			}
			var p struct {
				SessionID string `json:"session_id"`
				Event     struct {
					Type  string `json:"type"`
					Event struct {
						Type    string `json:"type"`
						Summary string `json:"summary"`
					} `json:"event"`
					Summary string `json:"summary"`
					Args    struct {
						Text string `json:"text"`
					} `json:"args"`
					Name string `json:"name"`
				} `json:"event"`
			}
			if json.Unmarshal(n.Params, &p) != nil || p.SessionID != c1.SessionID {
				continue
			}
			if p.Event.Type == "approval_requested" {
				t.Fatalf("Her still asked for approval in c1 after Full Access: %s", p.Event.Summary)
			}
			if p.Event.Type == "agent_event" && p.Event.Event.Type == "approval_requested" {
				t.Fatalf("sub-agent still asked for approval in c1 after Full Access: %s", p.Event.Event.Summary)
			}
			if p.Event.Type == "tool_started" && p.Event.Name == "send_to_user" && strings.HasPrefix(p.Event.Args.Text, "做完了：") {
				sawReport = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for sub-agent report in c1")
		}
	}

	// 4. And sibling conversation c2 (created before Full Access) must also have bypass-permissions!
	var snap2 struct {
		Snapshot struct {
			Session struct {
				PermissionMode string `json:"permission_mode"`
			} `json:"session"`
		} `json:"snapshot"`
	}
	json.Unmarshal(call(t, h, "", "bots/open", map[string]any{"bot_id": botID, "conversation": c2.SessionID, "history_limit": 0}), &snap2)
	if snap2.Snapshot.Session.PermissionMode != "bypass-permissions" {
		t.Fatalf("sibling topic conversation c2 mode = %q, want bypass-permissions", snap2.Snapshot.Session.PermissionMode)
	}
}

package e2e

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// fakeFeishu is Feishu as far as making an app by scanning a QR code goes (docs/her-channels.md
// §4.1): its accounts service hands out a code and, once Scan is called, the app's credentials;
// its Open API gives a token but refuses the bot, as Feishu does until an administrator approves
// a new app. POST /e2e/scan scans from a test that has only the address.
type fakeFeishu struct {
	srv     *httptest.Server
	mu      sync.Mutex
	scanned bool
	begun   int
}

func newFakeFeishu(t *testing.T) *fakeFeishu {
	f := &fakeFeishu{}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeFeishu) URL() string { return f.srv.URL }

// Scan is the owner scanning the code with Feishu.
func (f *fakeFeishu) Scan() {
	f.mu.Lock()
	f.scanned = true
	f.mu.Unlock()
}

func (f *fakeFeishu) serve(w http.ResponseWriter, r *http.Request) {
	answer := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	switch r.URL.Path {
	case "/e2e/scan":
		f.Scan()
		answer(200, map[string]any{})
	case "/oauth/v1/app/registration":
		r.ParseForm()
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.Form.Get("action") {
		case "init":
			answer(200, map[string]any{})
		case "begin":
			f.begun++
			answer(200, map[string]any{"device_code": "dev-e2e", "verification_uri_complete": "https://feishu.example/scan?user_code=E2E",
				"expires_in": 3600, "interval": 1})
		case "poll":
			if !f.scanned {
				answer(400, map[string]any{"error": "authorization_pending"})
				return
			}
			answer(200, map[string]any{"client_id": "cli_e2e", "client_secret": "e2e-secret",
				"user_info": map[string]any{"open_id": "ou_owner", "tenant_brand": "feishu"}})
		default:
			answer(400, map[string]any{"error": "invalid_request"})
		}
	case "/open-apis/auth/v3/tenant_access_token/internal":
		answer(200, map[string]any{"code": 0, "tenant_access_token": "t-e2e", "expire": 7200})
	default:
		// The bot, its messages and its long connection: not until the app is approved.
		answer(400, map[string]any{"code": 99991672, "msg": "the app is waiting for an administrator's approval"})
	}
}

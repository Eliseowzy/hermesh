package relay

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func writeTestHuaweiKeyJSON(t *testing.T) string {
	t.Helper()
	rk, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(rk)
	if err != nil {
		t.Fatal(err)
	}
	pemStr := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}))
	doc, _ := json.Marshal(map[string]string{
		"project_id":  "proj_harmony_123",
		"key_id":      "kid_456",
		"sub_account": "sub_789",
		"private_key": pemStr,
	})
	p := filepath.Join(t.TempDir(), "huawei-sa.json")
	if err := os.WriteFile(p, doc, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestHuaweiPushAlertRetractAndDeadToken(t *testing.T) {
	var oauthCalls atomic.Int32
	var lastPushType, lastAuth string
	var lastBody map[string]any
	var nextCode = "80000000"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth2/v3/token":
			oauthCalls.Add(1)
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse oauth form: %v", err)
			}
			if r.Form.Get("assertion") == "" {
				t.Errorf("missing jwt assertion")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "hw_access_tok_1",
				"expires_in":   3600,
			})
		case "/v3/proj_harmony_123/messages:send":
			lastPushType = r.Header.Get("push-type")
			lastAuth = r.Header.Get("Authorization")
			_ = json.NewDecoder(r.Body).Decode(&lastBody)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"code":      nextCode,
				"msg":       "mock",
				"requestId": "req_1",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	keyPath := writeTestHuaweiKeyJSON(t)
	hp, err := NewHuaweiPush(keyPath, "", "", "")
	if err != nil {
		t.Fatalf("NewHuaweiPush: %v", err)
	}
	hp.OAuthURL = srv.URL + "/oauth2/v3/token"
	hp.PushBase = srv.URL

	router := RoutePusher{Huawei: hp}
	payload := []byte(`{"hermesh":{"n":"c2VhbGVk","k":"turn_done","t":"abcd1234abcd1234","s":1}}`)

	// 1. Alert push -> push-type=2 with extraData for RemoteNotificationExtensionAbility.
	if err := router.Push(context.Background(), Push{
		Token:       strings.Repeat("H", 240),
		Environment: "harmonyos",
		Payload:     payload,
		Urgent:      true,
		Thread:      "abcd1234abcd1234",
	}); err != nil {
		t.Fatalf("alert push: %v", err)
	}
	if lastPushType != "2" || lastAuth != "Bearer hw_access_tok_1" {
		t.Fatalf("unexpected headers: push-type=%q auth=%q", lastPushType, lastAuth)
	}
	pl, _ := lastBody["payload"].(map[string]any)
	if pl["extraData"] != string(payload) {
		t.Fatalf("extraData mismatch: %v", pl["extraData"])
	}

	// 2. Background retraction -> push-type=6 and reuses cached OAuth token.
	if err := router.Push(context.Background(), Push{
		Token:       strings.Repeat("H", 240),
		Environment: "harmonyos-dev",
		Payload:     []byte(`{"hermesh":{"r":{"abcd1234abcd1234":2}}}`),
		Background:  true,
	}); err != nil {
		t.Fatalf("retract push: %v", err)
	}
	if lastPushType != "6" {
		t.Fatalf("expected push-type 6 for background retraction, got %q", lastPushType)
	}
	if oauthCalls.Load() != 1 {
		t.Fatalf("expected cached oauth token (1 call), got %d", oauthCalls.Load())
	}

	// 3. Dead token (80300007) -> PushRefused with deadToken() == true.
	nextCode = "80300007"
	err = router.Push(context.Background(), Push{
		Token:       "expired-harmony-token",
		Environment: "harmonyos",
		Payload:     payload,
	})
	var refused PushRefused
	if !errors.As(err, &refused) || !refused.deadToken() {
		t.Fatalf("expected deadToken PushRefused on 80300007, got %v", err)
	}

	// 4. Token validation accepts 240-byte HarmonyOS tokens while keeping 200-byte cap on APNs.
	if !validPushToken("harmonyos", strings.Repeat("a", 240)) {
		t.Fatal("expected 240-byte harmonyos token to be valid")
	}
	if validPushToken("production", strings.Repeat("a", 240)) {
		t.Fatal("expected >200-byte APNs token to remain rejected")
	}
}

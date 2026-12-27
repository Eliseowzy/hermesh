package relay

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

func isHarmonyPushEnvironment(env string) bool {
	return env == "harmonyos" || env == "harmonyos-dev"
}

func validPushToken(env, token string) bool {
	switch {
	case env == "production" || env == "development":
		return len(token) > 0 && len(token) <= 200
	case isHarmonyPushEnvironment(env):
		return len(token) > 0 && len(token) <= 512
	default:
		return false
	}
}

// RoutePusher routes notifications by Push.Environment across multiple push
// providers (e.g. APNs for iOS "production"/"development" and Huawei Push Kit
// for HarmonyOS "harmonyos"/"harmonyos-dev").
type RoutePusher struct {
	APNs   Pusher
	Huawei Pusher
}

func (r RoutePusher) Push(ctx context.Context, p Push) error {
	if isHarmonyPushEnvironment(p.Environment) {
		if r.Huawei == nil {
			return nil
		}
		return r.Huawei.Push(ctx, p)
	}
	if r.APNs == nil {
		return nil
	}
	return r.APNs.Push(ctx, p)
}

// HuaweiPush sends end-to-end encrypted notifications to HarmonyOS Native
// devices via Huawei Push Kit REST v3:
//   - Alert notices use push-type=2 (Notification Extension message) so the
//     on-device RemoteNotificationExtensionAbility opens the HPKE SealedNotice
//     before displaying the notification banner.
//   - Background retractions use push-type=6 (Background data message).
type HuaweiPush struct {
	ClientID  string
	KeyID     string
	ProjectID string
	OAuthURL  string
	PushBase  string

	key    *rsa.PrivateKey
	client *http.Client

	mu      sync.Mutex
	token   string
	expires time.Time
}

// NewHuaweiPush loads a Huawei AppGallery Connect service-account private key
// ( either a JSON key file downloaded from AGC containing sub_account/key_id/
// private_key/project_id, or a raw PKCS#8 RSA PEM file paired with explicit IDs ).
func NewHuaweiPush(keyFile, clientID, keyID, projectID string) (*HuaweiPush, error) {
	b, err := os.ReadFile(keyFile)
	if err != nil {
		return nil, err
	}
	var pemBytes []byte
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var sa struct {
			ProjectID  string `json:"project_id"`
			KeyID      string `json:"key_id"`
			SubAccount string `json:"sub_account"`
			ClientID   string `json:"client_id"`
			PrivateKey string `json:"private_key"`
		}
		if err := json.Unmarshal(trimmed, &sa); err != nil {
			return nil, fmt.Errorf("huawei push service account json: %w", err)
		}
		if projectID == "" {
			projectID = sa.ProjectID
		}
		if keyID == "" {
			keyID = sa.KeyID
		}
		if clientID == "" {
			if sa.SubAccount != "" {
				clientID = sa.SubAccount
			} else {
				clientID = sa.ClientID
			}
		}
		pemBytes = []byte(sa.PrivateKey)
	} else {
		pemBytes = b
	}

	blk, _ := pem.Decode(pemBytes)
	if blk == nil {
		return nil, errors.New("huawei push private key is not PEM")
	}
	var rk *rsa.PrivateKey
	if parsed, err := x509.ParsePKCS8PrivateKey(blk.Bytes); err == nil {
		var ok bool
		rk, ok = parsed.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("huawei push private key is not RSA")
		}
	} else if parsed1, err1 := x509.ParsePKCS1PrivateKey(blk.Bytes); err1 == nil {
		rk = parsed1
	} else {
		return nil, err
	}
	if clientID == "" || keyID == "" || projectID == "" {
		return nil, errors.New("huawei push requires client id (sub_account), key id, and project id")
	}
	return &HuaweiPush{
		ClientID:  clientID,
		KeyID:     keyID,
		ProjectID: projectID,
		OAuthURL:  "https://oauth-login.cloud.huawei.com/oauth2/v3/token",
		PushBase:  "https://push-api.cloud.huawei.com",
		key:       rk,
		client:    &http.Client{Timeout: 30 * time.Second},
	}, nil
}

func (h *HuaweiPush) assertion(now time.Time) (string, error) {
	enc := base64.RawURLEncoding
	head, _ := json.Marshal(map[string]string{
		"alg": "RS256",
		"typ": "JWT",
		"kid": h.KeyID,
	})
	aud := h.OAuthURL
	if aud == "" {
		aud = "https://oauth-login.cloud.huawei.com/oauth2/v3/token"
	}
	claims, _ := json.Marshal(map[string]any{
		"iss": h.ClientID,
		"aud": aud,
		"iat": now.Unix(),
		"exp": now.Add(time.Hour).Unix(),
	})
	unsigned := enc.EncodeToString(head) + "." + enc.EncodeToString(claims)
	digest := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, h.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return unsigned + "." + enc.EncodeToString(sig), nil
}

func (h *HuaweiPush) accessToken(ctx context.Context) (string, error) {
	h.mu.Lock()
	if h.token != "" && time.Now().Before(h.expires) {
		tok := h.token
		h.mu.Unlock()
		return tok, nil
	}
	h.mu.Unlock()

	now := time.Now()
	jwtStr, err := h.assertion(now)
	if err != nil {
		return "", err
	}
	form := url.Values{}
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer")
	form.Set("assertion", jwtStr)

	oauthURL := h.OAuthURL
	if oauthURL == "" {
		oauthURL = "https://oauth-login.cloud.huawei.com/oauth2/v3/token"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, oauthURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := h.client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("huawei push oauth: %s %s", res.Status, body)
	}
	var tokRes struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tokRes); err != nil || tokRes.AccessToken == "" {
		return "", fmt.Errorf("huawei push oauth decode: %w %s", err, body)
	}
	ttl := time.Duration(tokRes.ExpiresIn)*time.Second - 5*time.Minute
	if ttl <= 0 {
		ttl = 50 * time.Minute
	}
	h.mu.Lock()
	h.token = tokRes.AccessToken
	h.expires = time.Now().Add(ttl)
	h.mu.Unlock()
	return tokRes.AccessToken, nil
}

func notifyIDForThread(thread string) int {
	if thread == "" {
		return 1
	}
	sum := sha256.Sum256([]byte(thread))
	v := int(binary.BigEndian.Uint32(sum[:4]) & 0x7fffffff)
	if v == 0 {
		return 1
	}
	return v
}

func (h *HuaweiPush) Push(ctx context.Context, p Push) error {
	tok, err := h.accessToken(ctx)
	if err != nil {
		return err
	}
	testMsg := p.Environment == "harmonyos-dev"
	var pushType string
	var reqDoc map[string]any
	if p.Background {
		pushType = "6"
		reqDoc = map[string]any{
			"payload": map[string]any{
				"extraData": string(p.Payload),
			},
			"target": map[string]any{
				"token": []string{p.Token},
			},
			"pushOptions": map[string]any{
				"testMessage": testMsg,
				"ttl":         int(retractKept.Seconds()),
			},
		}
	} else {
		// push-type=2 wakes RemoteNotificationExtensionAbility on HarmonyOS NEXT
		// with extraData containing {"hermesh":{"n":"<base64(sealed)>",...}}.
		pushType = "2"
		reqDoc = map[string]any{
			"payload": map[string]any{
				"extraData": string(p.Payload),
				"notification": map[string]any{
					"category": "IM",
					"title":    "Hermesh",
					"body":     "New notification",
					"notifyId": notifyIDForThread(p.Thread),
					"clickAction": map[string]any{
						"actionType": 0,
					},
				},
			},
			"target": map[string]any{
				"token": []string{p.Token},
			},
			"pushOptions": map[string]any{
				"testMessage": testMsg,
				"ttl":         3600,
			},
		}
	}

	rawBody, err := json.Marshal(reqDoc)
	if err != nil {
		return err
	}
	base := strings.TrimRight(h.PushBase, "/")
	if base == "" {
		base = "https://push-api.cloud.huawei.com"
	}
	endpoint := fmt.Sprintf("%s/v3/%s/messages:send", base, h.ProjectID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("push-type", pushType)

	res, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(res.Body, 2048))

	var hwRes struct {
		Code      string `json:"code"`
		Msg       string `json:"msg"`
		RequestID string `json:"requestId"`
	}
	_ = json.Unmarshal(respBytes, &hwRes)

	if res.StatusCode == http.StatusOK && hwRes.Code == "80000000" {
		return nil
	}
	// 80300007: all target push tokens are invalid / unregistered -> evict dead token.
	if hwRes.Code == "80300007" || hwRes.Code == "80100000" {
		return PushRefused{
			Status: "410 Gone",
			Reason: fmt.Sprintf("BadDeviceToken: huawei %s %s", hwRes.Code, hwRes.Msg),
		}
	}
	if res.StatusCode >= 400 && res.StatusCode < 500 && res.StatusCode != http.StatusUnauthorized && res.StatusCode != http.StatusForbidden && res.StatusCode != http.StatusTooManyRequests {
		return PushRefused{Status: res.Status, Reason: string(respBytes)}
	}
	return fmt.Errorf("huawei push: http=%s code=%s msg=%s", res.Status, hwRes.Code, hwRes.Msg)
}

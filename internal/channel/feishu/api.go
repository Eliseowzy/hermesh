package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/hermeshai/hermesh/internal/channel"
)

// The Open API: a tenant token got with the app's credentials, and calls that answer
// {code, msg, data}. Codes are the platform's (docs/her-channels.md §6.6).

var (
	tokenExpired = map[int]bool{99991661: true, 99991663: true, 99991664: true}
	authFailed   = map[int]bool{10003: true, 10014: true, 20001: true, 99991660: true, 99991665: true}
	// notAllowed: the app lacks a permission, or waits for an administrator to approve it.
	notAllowed = map[int]bool{99991672: true, 99991679: true, 99991668: true, 230027: true, 10012: true}
)

const rateLimited = 99991400

// apiError is the Open API refusing a call.
type apiError struct {
	Path   string
	Status int
	Code   int
	Msg    string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("feishu %s: HTTP %d, code %d: %s", e.Path, e.Status, e.Code, e.Msg)
}

// client calls the Open API as the app.
type client struct {
	base, appID, secret string
	http                *http.Client

	mu      sync.Mutex
	token   string
	expires time.Time
}

// tenantToken is the app's token, got again a while before it runs out.
func (c *client) tenantToken(ctx context.Context, fresh bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !fresh && c.token != "" && time.Now().Before(c.expires) {
		return c.token, nil
	}
	var r struct {
		Code   int    `json:"code"`
		Msg    string `json:"msg"`
		Token  string `json:"tenant_access_token"`
		Expire int    `json:"expire"`
	}
	status, err := c.raw(ctx, http.MethodPost, "/open-apis/auth/v3/tenant_access_token/internal", "application/json; charset=utf-8",
		jsonBody(map[string]string{"app_id": c.appID, "app_secret": c.secret}), "", &r)
	if err != nil {
		return "", err
	}
	switch {
	case r.Code == 0 && r.Token != "":
	case authFailed[r.Code] || status == http.StatusUnauthorized:
		return "", fmt.Errorf("%w: %s", channel.ErrUnauthorized, r.Msg)
	default:
		return "", &apiError{Path: "tenant_access_token", Status: status, Code: r.Code, Msg: r.Msg}
	}
	c.token = r.Token
	c.expires = time.Now().Add(time.Duration(max(r.Expire, 600)-300) * time.Second)
	return c.token, nil
}

func jsonBody(v any) func() io.Reader {
	b, _ := json.Marshal(v)
	return func() io.Reader { return bytes.NewReader(b) }
}

// call calls an API as the app, its JSON answer into out. An expired token is got again once.
func (c *client) call(ctx context.Context, method, path string, body any, out any) error {
	var b func() io.Reader
	if body != nil {
		b = jsonBody(body)
	}
	return c.authed(ctx, method, path, "application/json; charset=utf-8", b, out)
}

// upload sends a file in a multipart form.
func (c *client) upload(ctx context.Context, path string, fields map[string]string, field, name string, data []byte, out any) error {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		w.WriteField(k, v)
	}
	part, err := w.CreateFormFile(field, name)
	if err != nil {
		return err
	}
	part.Write(data)
	w.Close()
	body := buf.Bytes()
	return c.authed(ctx, http.MethodPost, path, w.FormDataContentType(), func() io.Reader { return bytes.NewReader(body) }, out)
}

func (c *client) authed(ctx context.Context, method, path, contentType string, body func() io.Reader, out any) error {
	for attempt := 0; ; attempt++ {
		token, err := c.tenantToken(ctx, attempt > 0)
		if err != nil {
			return err
		}
		var r struct {
			Code int             `json:"code"`
			Msg  string          `json:"msg"`
			Data json.RawMessage `json:"data"`
		}
		var whole json.RawMessage
		status, err := c.raw(ctx, method, path, contentType, body, token, &whole)
		if err != nil {
			return err
		}
		json.Unmarshal(whole, &r)
		if status < 300 && r.Code == 0 {
			if out == nil {
				return nil
			}
			if len(r.Data) > 0 && string(r.Data) != "null" {
				return json.Unmarshal(r.Data, out)
			}
			return json.Unmarshal(whole, out) // a few answer at the top (bot/v3/info)
		}
		e := &apiError{Path: path, Status: status, Code: r.Code, Msg: r.Msg}
		switch {
		case tokenExpired[r.Code] && attempt == 0:
			continue
		case status == http.StatusTooManyRequests || r.Code == rateLimited:
			return &channel.RateLimited{After: time.Second}
		case status == http.StatusUnauthorized || authFailed[r.Code]:
			return fmt.Errorf("%w: %v", channel.ErrUnauthorized, e)
		case notAllowed[r.Code] || (status >= 400 && status < 500) || (status < 300 && r.Code != 0):
			return &channel.Permanent{Err: e}
		}
		return e
	}
}

// raw makes one request; the answer's JSON goes into out.
func (c *client) raw(ctx context.Context, method, path, contentType string, body func() io.Reader, token string, out any) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var rd io.Reader
	if body != nil {
		rd = body()
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return 0, err
	}
	if rd != nil {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests {
		after := time.Second
		for _, h := range []string{"x-ogw-ratelimit-reset", "Retry-After"} {
			if n, err := strconv.Atoi(res.Header.Get(h)); err == nil && n > 0 {
				after = time.Duration(n) * time.Second
				break
			}
		}
		return res.StatusCode, &channel.RateLimited{After: after}
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return res.StatusCode, err
	}
	if err := json.Unmarshal(b, out); err != nil {
		return res.StatusCode, fmt.Errorf("feishu %s: HTTP %d: %w", path, res.StatusCode, err)
	}
	return res.StatusCode, nil
}

// get fetches a file the API serves as it is.
func (c *client) get(ctx context.Context, path string) (io.ReadCloser, error) {
	token, err := c.tenantToken(ctx, false)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		defer res.Body.Close()
		var r struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
		}
		json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&r)
		e := &apiError{Path: path, Status: res.StatusCode, Code: r.Code, Msg: r.Msg}
		if res.StatusCode == http.StatusUnauthorized || authFailed[r.Code] {
			return nil, fmt.Errorf("%w: %v", channel.ErrUnauthorized, e)
		}
		if r.Code == 234037 { // over the size a bot may download
			return nil, fmt.Errorf("%w: %v", channel.ErrTooLarge, e)
		}
		return nil, e
	}
	return res.Body, nil
}

func isAPI(err error, code int) bool {
	var e *apiError
	return errors.As(err, &e) && e.Code == code
}

func isNotAllowed(err error) bool {
	var e *apiError
	return errors.As(err, &e) && notAllowed[e.Code]
}

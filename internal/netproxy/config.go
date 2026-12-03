// Package netproxy manages per-machine and per-provider outbound proxy
// configurations, synthesizes child-process proxy environment variables, and
// runs on-demand loopback HTTP-to-SOCKS5 bridges for runtimes (such as Claude
// Code and Node undici) that only speak HTTP CONNECT proxies.
package netproxy

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
)

const (
	maxURLLen       = 2048
	maxCredLen      = 512
	maxBypassItems  = 64
	maxBypassStrLen = 4096
)

var (
	// ProxyEnvVars lists all standard proxy environment variables (both cases)
	// cleared or populated atomically for child processes.
	ProxyEnvVars = []string{
		"HTTP_PROXY", "http_proxy",
		"HTTPS_PROXY", "https_proxy",
		"ALL_PROXY", "all_proxy",
		"NO_PROXY", "no_proxy",
	}

	builtinLoopback = map[string]bool{
		"localhost": true,
		"127.0.0.1": true,
		"::1":       true,
		"[::1]":     true,
	}

	bypassTokenRe = regexp.MustCompile(`^[A-Za-z0-9._:*\-\[\]/]+$`)
)

// StoredConfig is the internal persistence record saved in hermeshd.db (under
// 0700 DataDir). Passwords never leave hermeshd in status responses.
type StoredConfig struct {
	Mode       identityv1.ProxyMode `json:"mode"`
	URL        string               `json:"url,omitempty"`
	Username   string               `json:"username,omitempty"`
	Password   string               `json:"password,omitempty"`
	BypassList []string             `json:"bypass_list,omitempty"`
}

func (c *StoredConfig) Clone() *StoredConfig {
	if c == nil {
		return nil
	}
	out := *c
	if len(c.BypassList) > 0 {
		out.BypassList = append([]string(nil), c.BypassList...)
	}
	return &out
}

// ToStatus converts StoredConfig into a credential-redacted NetworkProxyStatus.
func (c *StoredConfig) ToStatus(detectedSystemURL string) *machinev1.NetworkProxyStatus {
	if c == nil {
		return &machinev1.NetworkProxyStatus{
			Mode:              identityv1.ProxyMode_PROXY_MODE_SYSTEM,
			DetectedSystemUrl: detectedSystemURL,
		}
	}
	mode := c.Mode
	if mode == identityv1.ProxyMode_PROXY_MODE_UNSPECIFIED {
		mode = identityv1.ProxyMode_PROXY_MODE_SYSTEM
	}
	return &machinev1.NetworkProxyStatus{
		Mode:              mode,
		Url:               c.URL,
		Username:          c.Username,
		HasPassword:       c.Username != "" && c.Password != "",
		BypassList:        append([]string(nil), c.BypassList...),
		DetectedSystemUrl: detectedSystemURL,
	}
}

// ParseServerURL validates and normalizes a proxy server URL, extracting any
// embedded user:pass@ credentials and returning a credential-free scheme://host:port URL.
func ParseServerURL(raw string) (cleanURL, embeddedUser, embeddedPass string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", "", errors.New("proxy server URL is required")
	}
	if len(s) > maxURLLen || hasControlOrSpace(s) {
		return "", "", "", errors.New("invalid proxy server URL")
	}

	hadScheme := strings.Contains(s, "://")
	if !hadScheme {
		s = "http://" + s
	}

	u, err := url.Parse(s)
	if err != nil {
		return "", "", "", errors.New("invalid proxy server URL")
	}

	scheme := strings.ToLower(u.Scheme)
	var defaultPort string
	switch scheme {
	case "http":
		defaultPort = "80"
	case "https":
		defaultPort = "443"
	case "socks5", "socks5h":
		defaultPort = "1080"
	default:
		return "", "", "", fmt.Errorf("unsupported proxy scheme %q (use http, https, socks5, or socks5h)", u.Scheme)
	}

	host := u.Hostname()
	if host == "" {
		return "", "", "", errors.New("proxy server host is required")
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", "", "", errors.New("proxy server URL must not include a path, query, or fragment")
	}

	portStr := u.Port()
	if portStr == "" {
		if !hadScheme {
			return "", "", "", errors.New("proxy server port is required (e.g. 127.0.0.1:7890)")
		}
		portStr = defaultPort
	}
	portNum, pErr := strconv.Atoi(portStr)
	if pErr != nil || portNum < 1 || portNum > 65535 {
		return "", "", "", errors.New("proxy server port must be between 1 and 65535")
	}

	if u.User != nil {
		embeddedUser = u.User.Username()
		embeddedPass, _ = u.User.Password()
	}

	return scheme + "://" + net.JoinHostPort(host, strconv.Itoa(portNum)), embeddedUser, embeddedPass, nil
}

// NormalizeBypassList validates, sanitizes, and deduplicates user bypass rules,
// dropping built-in loopback entries (which hermeshd always prepends automatically).
func NormalizeBypassList(items []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	totalLen := 0

	for _, raw := range items {
		for _, tok := range splitBypassInput(raw) {
			tok = sanitizeBypassToken(tok)
			if tok == "" {
				continue
			}
			lower := strings.ToLower(tok)
			if builtinLoopback[lower] || lower == "<local>" {
				continue
			}
			if !bypassTokenRe.MatchString(tok) {
				return nil, fmt.Errorf("invalid bypass address %q", tok)
			}
			if seen[lower] {
				continue
			}
			if len(out) >= maxBypassItems {
				return nil, fmt.Errorf("at most %d bypass entries are allowed", maxBypassItems)
			}
			totalLen += len(tok) + 1
			if totalLen > maxBypassStrLen {
				return nil, errors.New("bypass list is too long")
			}
			seen[lower] = true
			out = append(out, tok)
		}
	}
	return out, nil
}

func splitBypassInput(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		switch r {
		case ',', '，', ';', ' ', '\t', '\r', '\n':
			return true
		default:
			return false
		}
	})
}

func sanitizeBypassToken(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Host != "" {
			s = u.Host
		}
	}
	return strings.TrimRight(s, "/")
}

// ValidateAndMerge validates an incoming NetworkProxyConfig against the
// previously stored config for the same scope. When isOverride is true and mode
// is UNSPECIFIED or SYSTEM, (nil, nil) is returned to remove the exception.
func ValidateAndMerge(in *identityv1.NetworkProxyConfig, prev *StoredConfig, isOverride bool) (*StoredConfig, error) {
	if isOverride && (in == nil || in.Mode == identityv1.ProxyMode_PROXY_MODE_UNSPECIFIED || in.Mode == identityv1.ProxyMode_PROXY_MODE_SYSTEM) {
		return nil, nil
	}

	mode := identityv1.ProxyMode_PROXY_MODE_SYSTEM
	if in != nil && in.Mode != identityv1.ProxyMode_PROXY_MODE_UNSPECIFIED {
		mode = in.Mode
	}

	switch mode {
	case identityv1.ProxyMode_PROXY_MODE_SYSTEM, identityv1.ProxyMode_PROXY_MODE_DIRECT:
		out := &StoredConfig{Mode: mode}
		if prev != nil {
			out.URL = prev.URL
			out.Username = prev.Username
			out.Password = prev.Password
			out.BypassList = append([]string(nil), prev.BypassList...)
		}
		return out, nil

	case identityv1.ProxyMode_PROXY_MODE_CUSTOM:
		if in == nil {
			return nil, errors.New("proxy configuration is required")
		}
		cleanURL, embUser, embPass, err := ParseServerURL(in.Url)
		if err != nil {
			return nil, err
		}

		user := strings.TrimSpace(in.Username)
		pass := in.Password
		if embUser != "" && user == "" {
			user = embUser
		}
		if embPass != "" && pass == "" && (strings.TrimSpace(in.Username) == "" || strings.TrimSpace(in.Username) == embUser) {
			pass = embPass
		}
		if len(user) > maxCredLen || len(pass) > maxCredLen || hasControlChars(user) || hasControlChars(pass) {
			return nil, errors.New("invalid proxy credentials")
		}

		if user == "" {
			pass = ""
		} else if pass == "" && in.KeepPassword {
			if prev == nil || prev.URL != cleanURL || prev.Username != user || prev.Password == "" {
				return nil, errors.New("re-enter password when changing proxy server or username")
			}
			pass = prev.Password
		}

		bypass, err := NormalizeBypassList(in.BypassList)
		if err != nil {
			return nil, err
		}

		return &StoredConfig{
			Mode:       identityv1.ProxyMode_PROXY_MODE_CUSTOM,
			URL:        cleanURL,
			Username:   user,
			Password:   pass,
			BypassList: bypass,
		}, nil

	default:
		return nil, fmt.Errorf("unknown proxy mode %v", mode)
	}
}

// BuildNoProxyValue formats NO_PROXY with mandatory loopback entries plus
// normalized user bypass entries ("*.corp.com" -> ".corp.com").
func BuildNoProxyValue(bypassList []string) string {
	base := []string{"127.0.0.1", "localhost", "::1"}
	seen := map[string]bool{}
	var out []string
	add := func(item string) {
		item = strings.TrimSpace(item)
		if item == "" {
			return
		}
		if strings.HasPrefix(item, "*.") {
			item = item[1:]
		}
		k := strings.ToLower(item)
		if !seen[k] {
			seen[k] = true
			out = append(out, item)
		}
	}
	for _, b := range base {
		add(b)
	}
	for _, b := range bypassList {
		add(b)
	}
	return strings.Join(out, ",")
}

// BuildAuthenticatedURL embeds username/password into a validated scheme://host:port URL.
func BuildAuthenticatedURL(cleanURL, username, password string) string {
	if username == "" {
		return cleanURL
	}
	u, err := url.Parse(cleanURL)
	if err != nil {
		return cleanURL
	}
	if password != "" {
		u.User = url.UserPassword(username, password)
	} else {
		u.User = url.User(username)
	}
	return u.String()
}

// RedactURL strips any userinfo credentials from raw URL strings.
func RedactURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	u.User = nil
	return u.Scheme + "://" + u.Host
}

var urlCredScrubRe = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^\s/@]+@`)

// RedactString scrubs any embedded URL userinfo credentials from error messages.
func RedactString(s string) string {
	return urlCredScrubRe.ReplaceAllString(s, "${1}")
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func hasControlOrSpace(s string) bool {
	for _, r := range s {
		if r <= 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

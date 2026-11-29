//go:build darwin

package shellenv

import (
	"context"
	"net"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	scutilTimeout = 1500 * time.Millisecond
	proxyCacheTTL = 5 * time.Second
)

var proxyCache struct {
	mu     sync.Mutex
	vars   []string
	readAt time.Time
}

// systemProxyVars reads active macOS system proxy settings via `scutil --proxy`
// so GUI-launched daemons and CLI subprocesses (Go, Node, Rust) honor the
// owner's Surge/Clash/system proxy even when ~/.zshrc exports no *_PROXY vars.
func systemProxyVars() []string {
	proxyCache.mu.Lock()
	if !proxyCache.readAt.IsZero() && time.Since(proxyCache.readAt) < proxyCacheTTL {
		out := append([]string(nil), proxyCache.vars...)
		proxyCache.mu.Unlock()
		return out
	}
	proxyCache.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), scutilTimeout)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--proxy").Output()
	var vars []string
	if err == nil {
		vars = parseScutilProxy(string(raw))
	}

	proxyCache.mu.Lock()
	proxyCache.vars = vars
	proxyCache.readAt = time.Now()
	proxyCache.mu.Unlock()
	return append([]string(nil), vars...)
}

func parseScutilProxy(out string) []string {
	kv := map[string]string{}
	var exceptions []string
	inArray := ""

	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || line == "<dictionary> {" {
			continue
		}
		if inArray != "" {
			if line == "}" {
				inArray = ""
				continue
			}
			if _, val, ok := strings.Cut(line, ":"); ok {
				if v := strings.TrimSpace(val); v != "" {
					exceptions = append(exceptions, v)
				}
			}
			continue
		}
		if line == "}" {
			continue
		}
		k, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		val = strings.TrimSpace(val)
		if val == "<array> {" {
			if k == "ExceptionsList" {
				inArray = k
			} else {
				inArray = "other"
			}
			continue
		}
		kv[k] = val
	}

	httpURL := proxyEndpoint("http", kv["HTTPEnable"], kv["HTTPProxy"], kv["HTTPPort"])
	httpsURL := proxyEndpoint("http", kv["HTTPSEnable"], kv["HTTPSProxy"], kv["HTTPSPort"])
	socksURL := proxyEndpoint("socks5", kv["SOCKSEnable"], kv["SOCKSProxy"], kv["SOCKSPort"])

	if httpURL == "" && httpsURL == "" && socksURL == "" {
		return nil
	}

	var res []string
	if httpURL != "" {
		res = append(res, "HTTP_PROXY="+httpURL, "http_proxy="+httpURL)
	}
	if httpsURL != "" {
		res = append(res, "HTTPS_PROXY="+httpsURL, "https_proxy="+httpsURL)
	}
	if socksURL != "" {
		res = append(res, "ALL_PROXY="+socksURL, "all_proxy="+socksURL)
		if httpURL == "" {
			res = append(res, "HTTP_PROXY="+socksURL, "http_proxy="+socksURL)
		}
		if httpsURL == "" {
			res = append(res, "HTTPS_PROXY="+socksURL, "https_proxy="+socksURL)
		}
	}

	noProxy := buildNoProxy(exceptions)
	res = append(res, "NO_PROXY="+noProxy, "no_proxy="+noProxy)
	return res
}

func proxyEndpoint(scheme, enabled, host, port string) string {
	if enabled != "1" || host == "" || port == "" || port == "0" {
		return ""
	}
	host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	return scheme + "://" + net.JoinHostPort(host, port)
}

func buildNoProxy(exceptions []string) string {
	base := []string{"127.0.0.1", "localhost", "::1"}
	seen := map[string]bool{}
	var out []string
	add := func(item string) {
		item = strings.TrimSpace(item)
		if item == "" || item == "<local>" {
			return
		}
		if strings.HasPrefix(item, "*.") {
			item = item[1:] // "*.local" -> ".local" for Go/Node/curl NO_PROXY compatibility
		}
		key := strings.ToLower(item)
		if !seen[key] {
			seen[key] = true
			out = append(out, item)
		}
	}
	for _, b := range base {
		add(b)
	}
	for _, ex := range exceptions {
		add(ex)
	}
	return strings.Join(out, ",")
}

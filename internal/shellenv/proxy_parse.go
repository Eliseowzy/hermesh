package shellenv

import (
	"net"
	"net/url"
	"strings"
)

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
		if item == "" || strings.EqualFold(item, "<local>") {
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

// parseWindowsInternetSettings converts Windows HKCU Internet Settings values
// (ProxyEnable, ProxyServer, ProxyOverride) into standard *_PROXY entries.
// ProxyServer may be either a single "host:port" / "scheme://host:port" value
// or a semicolon-separated list such as "http=127.0.0.1:7890;https=127.0.0.1:7890;socks=127.0.0.1:7891".
func parseWindowsInternetSettings(enable uint64, server, override string) []string {
	server = strings.TrimSpace(server)
	if enable == 0 || server == "" {
		return nil
	}

	var httpURL, httpsURL, socksURL string
	if strings.Contains(server, "=") {
		for _, part := range strings.Split(server, ";") {
			part = strings.TrimSpace(part)
			k, v, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			k = strings.ToLower(strings.TrimSpace(k))
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			switch k {
			case "http":
				httpURL = ensureProxyScheme(v, "http")
			case "https":
				httpsURL = ensureProxyScheme(v, "http")
			case "socks", "socks5":
				socksURL = ensureProxyScheme(v, "socks5")
			}
		}
	} else {
		u := ensureProxyScheme(server, "http")
		if strings.HasPrefix(strings.ToLower(u), "socks") {
			socksURL = u
		} else {
			httpURL = u
			httpsURL = u
		}
	}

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

	var exceptions []string
	for _, item := range strings.Split(override, ";") {
		if s := strings.TrimSpace(item); s != "" {
			exceptions = append(exceptions, s)
		}
	}
	noProxy := buildNoProxy(exceptions)
	res = append(res, "NO_PROXY="+noProxy, "no_proxy="+noProxy)
	return res
}

func ensureProxyScheme(raw, fallbackScheme string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "://") {
		if u, err := url.Parse(raw); err == nil && u.Host != "" {
			return u.Scheme + "://" + u.Host
		}
		return ""
	}
	if _, _, err := net.SplitHostPort(raw); err != nil {
		return ""
	}
	return fallbackScheme + "://" + raw
}

// WithoutFold returns env without any variable matching names case-insensitively
// on all platforms (used for *_PROXY pairs where curl/reqwest/Node read both
// uppercase and lowercase variants).
func WithoutFold(env []string, names ...string) []string {
	drop := make(map[string]struct{}, len(names))
	for _, n := range names {
		drop[strings.ToUpper(n)] = struct{}{}
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if _, ok := drop[strings.ToUpper(name)]; !ok {
			out = append(out, kv)
		}
	}
	return out
}

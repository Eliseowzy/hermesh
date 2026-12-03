//go:build windows

package shellenv

import (
	"sync"
	"time"

	"golang.org/x/sys/windows/registry"
)

const proxyCacheTTL = 5 * time.Second

var proxyCache struct {
	mu     sync.Mutex
	vars   []string
	readAt time.Time
}

func systemProxyVars() []string {
	proxyCache.mu.Lock()
	if !proxyCache.readAt.IsZero() && time.Since(proxyCache.readAt) < proxyCacheTTL {
		out := append([]string(nil), proxyCache.vars...)
		proxyCache.mu.Unlock()
		return out
	}
	proxyCache.mu.Unlock()

	var vars []string
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err == nil {
		enable, _, eErr := k.GetIntegerValue("ProxyEnable")
		server, _, sErr := k.GetStringValue("ProxyServer")
		override, _, _ := k.GetStringValue("ProxyOverride")
		_ = k.Close()
		if eErr == nil && sErr == nil {
			vars = parseWindowsInternetSettings(enable, server, override)
		}
	}

	proxyCache.mu.Lock()
	proxyCache.vars = vars
	proxyCache.readAt = time.Now()
	proxyCache.mu.Unlock()
	return append([]string(nil), vars...)
}

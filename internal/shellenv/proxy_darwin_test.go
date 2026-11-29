//go:build darwin

package shellenv

import (
	"slices"
	"strings"
	"testing"
)

func TestParseScutilProxy(t *testing.T) {
	raw := `<dictionary> {
  ExceptionsList : <array> {
    0 : 127.0.0.1
    1 : 192.168.0.0/16
    2 : localhost
    3 : *.local
  }
  HTTPEnable : 1
  HTTPPort : 8888
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 8888
  HTTPSProxy : 127.0.0.1
  SOCKSEnable : 0
}`
	got := parseScutilProxy(raw)
	for _, want := range []string{
		"HTTP_PROXY=http://127.0.0.1:8888",
		"http_proxy=http://127.0.0.1:8888",
		"HTTPS_PROXY=http://127.0.0.1:8888",
		"https_proxy=http://127.0.0.1:8888",
	} {
		if !slices.Contains(got, want) {
			t.Fatalf("missing %q in %v", want, got)
		}
	}
	var noProxy string
	for _, kv := range got {
		if v, ok := strings.CutPrefix(kv, "NO_PROXY="); ok {
			noProxy = v
		}
	}
	for _, host := range []string{"127.0.0.1", "localhost", "::1", ".local", "192.168.0.0/16"} {
		if !slices.Contains(strings.Split(noProxy, ","), host) {
			t.Fatalf("expected %q in NO_PROXY=%q", host, noProxy)
		}
	}
}

func TestParseScutilProxyDisabledAndSocksOnly(t *testing.T) {
	disabled := `<dictionary> {
  HTTPEnable : 0
  HTTPPort : 8888
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 0
  SOCKSEnable : 0
}`
	if got := parseScutilProxy(disabled); len(got) != 0 {
		t.Fatalf("expected empty vars when disabled, got %v", got)
	}

	socksOnly := `<dictionary> {
  HTTPEnable : 0
  HTTPSEnable : 0
  SOCKSEnable : 1
  SOCKSPort : 1080
  SOCKSProxy : ::1
}`
	got := parseScutilProxy(socksOnly)
	for _, want := range []string{
		"ALL_PROXY=socks5://[::1]:1080",
		"HTTPS_PROXY=socks5://[::1]:1080",
	} {
		if !slices.Contains(got, want) {
			t.Fatalf("missing %q in %v", want, got)
		}
	}
}

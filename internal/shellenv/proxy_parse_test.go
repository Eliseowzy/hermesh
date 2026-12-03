package shellenv

import (
	"slices"
	"testing"
)

func TestParseWindowsInternetSettings(t *testing.T) {
	if got := parseWindowsInternetSettings(0, "127.0.0.1:7890", ""); got != nil {
		t.Fatalf("disabled proxy should return nil, got %v", got)
	}

	got := parseWindowsInternetSettings(1, "127.0.0.1:7890", "*.corp.local;10.0.0.0/8;<local>")
	for _, want := range []string{
		"HTTP_PROXY=http://127.0.0.1:7890",
		"http_proxy=http://127.0.0.1:7890",
		"HTTPS_PROXY=http://127.0.0.1:7890",
		"https_proxy=http://127.0.0.1:7890",
		"NO_PROXY=127.0.0.1,localhost,::1,.corp.local,10.0.0.0/8",
	} {
		if !slices.Contains(got, want) {
			t.Fatalf("missing %q in %v", want, got)
		}
	}

	perProto := parseWindowsInternetSettings(1, "http=127.0.0.1:7890;socks=127.0.0.1:7891", "")
	if !slices.Contains(perProto, "ALL_PROXY=socks5://127.0.0.1:7891") || !slices.Contains(perProto, "HTTPS_PROXY=socks5://127.0.0.1:7891") {
		t.Fatalf("unexpected per-protocol output: %v", perProto)
	}
}

func TestWithoutFold(t *testing.T) {
	in := []string{"PATH=/bin", "https_proxy=http://old:1", "HTTPS_PROXY=http://old:2", "FOO=bar"}
	out := WithoutFold(in, "HTTPS_PROXY")
	if len(out) != 2 || out[0] != "PATH=/bin" || out[1] != "FOO=bar" {
		t.Fatalf("WithoutFold failed: %v", out)
	}
}

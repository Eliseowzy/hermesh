package runtime

import (
	"context"
	"os"
	"os/exec"
	stdruntime "runtime"
	"testing"
)

func TestBuildEnvFromClearsCaseVariantProxyKeys(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"https_proxy=http://stale-lowercase:7890",
		"http_proxy=http://stale-lowercase:7890",
	}
	out := BuildEnvFrom(base, map[string]string{
		"HTTPS_PROXY": "http://override:8080",
	})
	if got := EnvValueFold(out, "HTTPS_PROXY"); got != "http://override:8080" {
		t.Fatalf("expected override to win without stale lowercase shadow, got %q (env=%v)", got, out)
	}
}

func TestDedupEnvLastEntryWinsInChildProcess(t *testing.T) {
	got := DedupEnv([]string{"A=1", "HTTPS_PROXY=http://old:8888", "B=2", "HTTPS_PROXY=http://new:7890"})
	if len(got) != 3 || got[2] != "HTTPS_PROXY=http://new:7890" {
		t.Fatalf("DedupEnv unexpected output: %v", got)
	}
	if stdruntime.GOOS == "windows" {
		return
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not found")
	}
	stdout, _, err := RunCommand(context.Background(), sh, []string{"-c", `printf "%s" "$HTTPS_PROXY"`}, t.TempDir(), []string{
		"HTTPS_PROXY=http://stale-first:8888",
		"HTTPS_PROXY=http://winning-last:7890",
	})
	if err != nil || string(stdout) != "http://winning-last:7890" {
		t.Fatalf("posix_spawn child saw %q (err=%v), want http://winning-last:7890", stdout, err)
	}
}

func TestBinaryOverridePrecedenceAndNormalization(t *testing.T) {
	unset := func(key string) {
		prev, had := os.LookupEnv(key)
		_ = os.Unsetenv(key)
		t.Cleanup(func() {
			if had {
				_ = os.Setenv(key, prev)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
	unset("HERMESH_MINIMAX_BIN")
	unset("HERMESH_QODER_CN_BIN")
	unset("HERMESH_QODER-CN_BIN")

	shellEnv := []string{
		"HERMESH_MINIMAX_BIN=/vol3/.minimax-code/bin/mcode",
		"HERMESH_QODER_CN_BIN=/vol3/qoder-cn/bin/qoderclicn",
	}
	if got := BinaryOverride("minimax", shellEnv); got != "/vol3/.minimax-code/bin/mcode" {
		t.Fatalf("shell HERMESH_MINIMAX_BIN = %q", got)
	}
	if got := BinaryOverride("qoder-cn", shellEnv); got != "/vol3/qoder-cn/bin/qoderclicn" {
		t.Fatalf("shell HERMESH_QODER_CN_BIN = %q", got)
	}

	t.Setenv("HERMESH_MINIMAX_BIN", "/override/mcode")
	if got := BinaryOverride("minimax", shellEnv); got != "/override/mcode" {
		t.Fatalf("process override = %q", got)
	}

	// Explicit empty entry in process environment suppresses login-shell fallback.
	t.Setenv("HERMESH_MINIMAX_BIN", "")
	if got := BinaryOverride("minimax", shellEnv); got != "" {
		t.Fatalf("expected empty process override to clear shell fallback, got %q", got)
	}

	// Legacy hyphenated variable remains supported when POSIX name is unset.
	if got := BinaryOverride("qoder-cn", []string{"HERMESH_QODER-CN_BIN=/legacy/qoderclicn"}); got != "/legacy/qoderclicn" {
		t.Fatalf("legacy hyphenated override = %q", got)
	}
}

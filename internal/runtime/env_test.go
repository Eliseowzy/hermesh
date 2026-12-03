package runtime

import (
	"context"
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

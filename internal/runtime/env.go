package runtime

import (
	goruntime "runtime"
	"strings"

	"github.com/hermeshai/hermesh/internal/shellenv"
)

// EnvValue returns the value of name in env (taking the last entry when
// repeated, case-insensitively on Windows), or "".
func EnvValue(env []string, name string) string {
	val := ""
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if k == name || (goruntime.GOOS == "windows" && strings.EqualFold(k, name)) {
			val = v
		}
	}
	return val
}

// BuildEnv constructs a clean subprocess environment with login-shell PATH plus
// instance-level and per-session overrides.
func BuildEnv(pathEnv string, layers ...map[string]string) []string {
	env := ProbeEnv(pathEnv)
	var dropKeys []string
	for _, m := range layers {
		for k := range m {
			dropKeys = append(dropKeys, k)
		}
	}
	if len(dropKeys) > 0 {
		env = shellenv.Without(env, dropKeys...)
	}
	merged := map[string]string{}
	for _, m := range layers {
		for k, v := range m {
			if strings.TrimSpace(k) != "" {
				merged[k] = v
			}
		}
	}
	for k, v := range merged {
		env = append(env, k+"="+v)
	}
	return env
}

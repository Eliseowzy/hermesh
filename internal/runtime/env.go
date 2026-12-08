package runtime

import (
	"os"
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

// EnvValueFold returns the value of name in env matching case-insensitively on
// all platforms, preferring lowercase when both exist (matching curl/reqwest
// precedence for *_proxy variables).
func EnvValueFold(env []string, name string) string {
	lower := strings.ToLower(name)
	lowerVal, anyVal := "", ""
	hasLower := false
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if k == lower {
			lowerVal = v
			hasLower = true
		} else if strings.EqualFold(k, name) {
			anyVal = v
		}
	}
	if hasLower {
		return lowerVal
	}
	return anyVal
}

func isProxyKey(name string) bool {
	switch strings.ToUpper(name) {
	case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY":
		return true
	default:
		return false
	}
}

// BuildEnv constructs a clean subprocess environment with login-shell PATH plus
// instance-level and per-session overrides.
func BuildEnv(pathEnv string, layers ...map[string]string) []string {
	return BuildEnvFrom(ProbeEnv(pathEnv), layers...)
}

// BuildEnvFrom layers instance and per-session overrides onto baseEnv. When an
// override sets any *_PROXY variable, both uppercase and lowercase forms are
// removed from baseEnv first so a lingering lowercase https_proxy never shadows
// an explicit HTTPS_PROXY override.
func BuildEnvFrom(baseEnv []string, layers ...map[string]string) []string {
	env := append([]string(nil), baseEnv...)
	var dropKeys, foldKeys []string
	for _, m := range layers {
		for k := range m {
			dropKeys = append(dropKeys, k)
			if isProxyKey(k) {
				foldKeys = append(foldKeys, k)
			}
		}
	}
	if len(dropKeys) > 0 {
		env = shellenv.Without(env, dropKeys...)
	}
	if len(foldKeys) > 0 {
		env = shellenv.WithoutFold(env, foldKeys...)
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
	return DedupEnv(env)
}

// DedupEnv removes duplicate environment keys while preserving order of the
// surviving (last-seen) entries, matching Go stdlib os/exec semantics for
// posix_spawn callers where C libc getenv() reads the first matching entry.
func DedupEnv(env []string) []string {
	if len(env) <= 1 {
		return env
	}
	out := make([]string, 0, len(env))
	seen := make(map[string]int, len(env))
	for _, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			out = append(out, kv)
			continue
		}
		norm := k
		if goruntime.GOOS == "windows" {
			norm = strings.ToLower(k)
		}
		if idx, exists := seen[norm]; exists {
			out[idx] = ""
		}
		seen[norm] = len(out)
		out = append(out, kv)
	}
	if len(seen) == len(out) {
		return out
	}
	compact := make([]string, 0, len(seen))
	for _, kv := range out {
		if kv != "" {
			compact = append(compact, kv)
		}
	}
	return compact
}

// BinaryOverrideKeys returns the environment variable names that pin an agent's
// executable path (e.g. "HERMESH_MINIMAX_BIN", or "HERMESH_QODER_CN_BIN" with
// legacy "HERMESH_QODER-CN_BIN" fallback).
func BinaryOverrideKeys(agent string) []string {
	agent = strings.TrimSpace(agent)
	if agent == "" {
		return nil
	}
	upper := strings.ToUpper(agent)
	norm := "HERMESH_" + strings.ReplaceAll(upper, "-", "_") + "_BIN"
	raw := "HERMESH_" + upper + "_BIN"
	if norm == raw {
		return []string{norm}
	}
	return []string{norm, raw}
}

// BinaryOverride returns the explicit binary path configured for agent via
// HERMESH_<AGENT>_BIN. Process environment entries take precedence (an explicit
// empty entry clears any login-shell value); when unset in the process, env is
// consulted if provided.
func BinaryOverride(agent string, env []string) string {
	keys := BinaryOverrideKeys(agent)
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok {
			return strings.TrimSpace(v)
		}
	}
	for _, k := range keys {
		if v := strings.TrimSpace(EnvValue(env, k)); v != "" {
			return v
		}
	}
	return ""
}

// Package shellenv resolves the PATH and environment a new terminal of the
// user would have: the login shell's on Unix, where launchd and systemd
// start daemons with a minimal PATH that misses user-installed CLIs, and
// none of what ~/.profile exports; the registry's PATH on Windows.
package shellenv

import (
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// retryAfter is how long a failed read is kept before the next call reads
// again; timeout bounds the login shell.
const retryAfter = time.Minute

var timeout = 10 * time.Second // shorter in tests

var (
	reading sync.Mutex // held while the login shell runs: one at a time
	mu      sync.Mutex // guards what follows; never held while the shell runs
	path    string
	login   []string // the login shell's variables but PATH
	problem string   // why the login shell's PATH could not be read; "" once it was
	readAt  time.Time
	stale   bool // Reset: read again, though Cached still has what was read
)

// Path returns the login-shell PATH merged with the current one. A read
// that worked is kept; one that failed is tried again a minute later, and
// meanwhile the current PATH and the usual install directories are used.
// A shell that could not start for want of processes is no fault of the
// shell's: it is tried again on the next call.
func Path() string {
	reading.Lock()
	defer reading.Unlock()
	mu.Lock()
	p, stands := path, stands()
	mu.Unlock()
	if stands {
		return p
	}
	p, env, why, short := resolve()
	if short {
		return p
	}
	mu.Lock()
	defer mu.Unlock()
	path, login, problem, readAt, stale = p, nil, why, time.Now(), false
	if why == "" {
		login = env
	}
	return path
}

// stands says whether the last read is still used. Callers hold mu.
func stands() bool {
	return path != "" && !stale && (problem == "" || time.Since(readAt) < retryAfter)
}

// Reset has the next Path or Environ call read the shell's PATH and
// environment again.
func Reset() {
	reading.Lock() // a read under way would put back what it read before
	defer reading.Unlock()
	mu.Lock()
	problem, stale = "", true
	mu.Unlock()
}

// LastProblem says why the login shell's PATH could not be read the last
// time it was tried, or "" when it was (or was not tried yet); it never
// starts the shell.
func LastProblem() string {
	mu.Lock()
	defer mu.Unlock()
	return problem
}

// CachedGetenv returns a variable from the last login-shell read, or "" when
// unset or not read yet; like LastProblem, it never starts the shell.
func CachedGetenv(name string) string {
	mu.Lock()
	extra := login
	mu.Unlock()
	val := ""
	for _, kv := range extra {
		if k, v, ok := strings.Cut(kv, "="); ok && sameName(k, name) {
			val = v
		}
	}
	return val
}

// Environ is a new terminal's environment: this process's, then the login
// shell's variables it lacks (CLAUDE_CONFIG_DIR, ANTHROPIC_BASE_URL, a
// proxy), then active OS proxy variables when none are configured in the
// shell, with the resolved PATH.
func Environ() []string {
	p := Path()
	mu.Lock()
	extra := login
	mu.Unlock()
	return environ(p, extra)
}

// Cached is Environ from the last read of the login shell, for callers that
// can't wait for one: it never starts the shell. ready is false when Environ
// would read it now: what the shell would add may be missing, or out of date.
func Cached() (env []string, ready bool) {
	mu.Lock()
	p, extra, ready := path, login, stands()
	mu.Unlock()
	if p == "" {
		p = os.Getenv("PATH")
	}
	return environ(p, extra), ready
}

// environ is this process's environment with the login shell's variables
// extra, the system's proxy, and p as PATH.
func environ(p string, extra []string) []string {
	env := Without(os.Environ(), "PATH")
	have := map[string]bool{}
	haveUpper := map[string]bool{}
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		have[name] = true
		haveUpper[strings.ToUpper(name)] = true
	}
	for _, kv := range extra {
		if name, _, _ := strings.Cut(kv, "="); !have[name] && (!sameName("a", "A") || !haveUpper[strings.ToUpper(name)]) {
			env = append(env, kv)
			have[name] = true
			haveUpper[strings.ToUpper(name)] = true
		}
	}
	if !haveUpper["HTTP_PROXY"] && !haveUpper["HTTPS_PROXY"] && !haveUpper["ALL_PROXY"] && !haveUpper["HERMESH_DISABLE_SYSTEM_PROXY"] {
		for _, kv := range systemProxyVars() {
			name, _, _ := strings.Cut(kv, "=")
			if strings.EqualFold(name, "NO_PROXY") && haveUpper["NO_PROXY"] {
				continue
			}
			if !have[name] {
				env = append(env, kv)
				have[name] = true
			}
		}
	}
	return append(env, "PATH="+p)
}

// Env returns the environment for a child process: a new terminal's (see
// Environ), and tmpDir as its temp folder.
func Env(tmpDir string) []string {
	env := Without(Environ(), tempVars...)
	if tmpDir != "" {
		for _, v := range tempVars {
			env = append(env, v+"="+tmpDir)
		}
	}
	return env
}

// Without is env without the variables named (on Windows, whatever their
// case: "Path" is PATH there).
func Without(env []string, names ...string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.ContainsFunc(names, func(n string) bool { return sameName(name, n) }) {
			out = append(out, kv)
		}
	}
	return out
}

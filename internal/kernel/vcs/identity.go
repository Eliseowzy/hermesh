package vcs

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// NormalizeRemoteURL canonicalizes a Git remote URL (SSH, SCP-like, HTTPS, HTTP)
// into a scheme-independent lowercase "host/path" identity so two clones of the
// same repository match regardless of whether one uses SSH and the other HTTPS.
// Returns "" for local filesystem paths or unparseable remotes.
func NormalizeRemoteURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Strip trailing slashes and .git suffix.
	trimPath := func(p string) string {
		p = strings.TrimPrefix(p, "/")
		p = strings.TrimSuffix(p, "/")
		p = strings.TrimSuffix(p, ".git")
		p = strings.TrimSuffix(p, "/")
		return p
	}
	// Standard URL with scheme (https://, http://, ssh://, git://).
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Scheme == "file" {
			return ""
		}
		host := strings.ToLower(strings.TrimSpace(u.Hostname()))
		path := trimPath(u.Path)
		if host == "" || path == "" {
			return ""
		}
		return host + "/" + path
	}
	// SCP-like syntax: [user@]host:org/repo[.git]
	// Avoid matching Windows drive paths like C:\foo or C:/foo.
	if idx := strings.IndexByte(s, ':'); idx > 1 {
		hostPart := s[:idx]
		pathPart := s[idx+1:]
		if strings.ContainsAny(hostPart, `/\ `) || strings.HasPrefix(pathPart, `\`) {
			return ""
		}
		if at := strings.LastIndexByte(hostPart, '@'); at >= 0 {
			hostPart = hostPart[at+1:]
		}
		host := strings.ToLower(strings.TrimSpace(hostPart))
		path := trimPath(pathPart)
		if host == "" || path == "" {
			return ""
		}
		return host + "/" + path
	}
	return ""
}

// RepoFingerprint uniquely identifies a Git repository across machines.
type RepoFingerprint struct {
	CanonicalRemote string
	RootCommit      string
}

type repoFingerprintCacheEntry struct {
	fp      RepoFingerprint
	expires time.Time
}

var (
	repoFingerprintMu    sync.Mutex
	repoFingerprintCache = map[string]repoFingerprintCacheEntry{}
)

const repoFingerprintTTL = 30 * time.Second

// ProbeRepoFingerprint reads a repository's normalized origin remote URL and
// initial root commit OID. Results are briefly cached per path so frequent
// MachineService.Watch snapshots stay fast.
func ProbeRepoFingerprint(ctx context.Context, repoPath string) RepoFingerprint {
	if repoPath == "" {
		return RepoFingerprint{}
	}
	key := filepath.Clean(repoPath)
	now := time.Now()
	repoFingerprintMu.Lock()
	if ent, ok := repoFingerprintCache[key]; ok && now.Before(ent.expires) {
		repoFingerprintMu.Unlock()
		return ent.fp
	}
	repoFingerprintMu.Unlock()

	pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	var fp RepoFingerprint
	if out, err := runGit(pctx, repoPath, nil, "config", "--get", "remote.origin.url"); err == nil {
		fp.CanonicalRemote = NormalizeRemoteURL(out)
	}
	if out, err := runGit(pctx, repoPath, nil, "rev-list", "--max-parents=0", "--reverse", "HEAD"); err == nil {
		for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
			line = strings.TrimSpace(line)
			if isOID(line) {
				fp.RootCommit = line
				break
			}
		}
	}

	repoFingerprintMu.Lock()
	repoFingerprintCache[key] = repoFingerprintCacheEntry{fp: fp, expires: now.Add(repoFingerprintTTL)}
	repoFingerprintMu.Unlock()
	return fp
}

// HasGit reports whether a usable git executable is available on this machine.
func HasGit() bool {
	if p, err := exec.LookPath("git"); err == nil && p != "" {
		return true
	}
	if st, err := os.Stat("/usr/bin/git"); err == nil && !st.IsDir() {
		return true
	}
	return false
}

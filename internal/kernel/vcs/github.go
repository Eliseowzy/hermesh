package vcs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	rt "github.com/hermeshai/hermesh/internal/runtime"
	"github.com/hermeshai/hermesh/internal/shellenv"
	"golang.org/x/net/http/httpproxy"
)

const (
	ghTokenTTL         = 30 * time.Minute
	ghMissingBackoff   = 5 * time.Minute
	ghResultCacheTTL   = 10 * time.Second
	ghRichOpenTTL      = 60 * time.Second
	ghRichClosedTTL    = 5 * time.Minute
	ghRichMergedTTL    = 15 * time.Minute
	ghDefaultRateDelay = time.Minute
	ghHTTPTimeout      = 8 * time.Second
	ghTokenCmdTimeout  = 4 * time.Second
	maxPRBatchPerHost  = 32
	maxPRCacheEntries  = 4096
)

// GitHubRepo identifies a repository on github.com or a GitHub Enterprise host.
type GitHubRepo struct {
	Host  string
	Owner string
	Name  string
}

func (r GitHubRepo) Slug() string {
	return r.Owner + "/" + r.Name
}

// WebURL returns the canonical HTTPS repository URL on GitHub or GitHub Enterprise.
func (r GitHubRepo) WebURL() string {
	if r.Host == "" || r.Owner == "" || r.Name == "" {
		return ""
	}
	return fmt.Sprintf("https://%s/%s/%s", r.Host, r.Owner, r.Name)
}

// GitHubPRRef identifies a pull request extracted from a URL or session status.
type GitHubPRRef struct {
	Repo   GitHubRepo
	Number uint32
	URL    string
}

// PRLookup describes one pull request query (by explicit PR number or by pushed branch).
type PRLookup struct {
	Key    string
	Repo   GitHubRepo
	Number uint32
	Branch string
}

// PRInfo holds the resolved state of a GitHub pull request.
type PRInfo struct {
	Number      uint32
	URL         string
	Title       string
	State       sessionv1.PullRequestState
	BaseRefName string
	HeadRefName string
}

var (
	prURLRE     = regexp.MustCompile(`https://([A-Za-z0-9.-]+)/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)/pull/([1-9][0-9]{0,8})\b`)
	scpRemoteRE = regexp.MustCompile(`^(?:[^@/\s]+@)?([A-Za-z0-9.-]+):([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?/?$`)
	validSlugRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

// ExtractGitHubPRURLs extracts candidate pull request URLs from tool output or text.
func ExtractGitHubPRURLs(text string) []GitHubPRRef {
	if !strings.Contains(text, "/pull/") {
		return nil
	}
	matches := prURLRE.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]GitHubPRRef, 0, len(matches))
	for _, m := range matches {
		host := normalizeHost(m[1])
		owner, name := m[2], strings.TrimSuffix(m[3], ".git")
		num, err := strconv.ParseUint(m[4], 10, 32)
		if err != nil || num == 0 || host == "" || owner == "" || name == "" {
			continue
		}
		out = append(out, GitHubPRRef{
			Repo:   GitHubRepo{Host: host, Owner: owner, Name: name},
			Number: uint32(num),
			URL:    fmt.Sprintf("https://%s/%s/%s/pull/%d", host, owner, name, num),
		})
	}
	return out
}

// ParseGitHubPRURL parses a single canonical PR URL.
func ParseGitHubPRURL(raw string) (GitHubPRRef, bool) {
	refs := ExtractGitHubPRURLs(raw)
	if len(refs) == 0 {
		return GitHubPRRef{}, false
	}
	return refs[0], true
}

// ParseGitHubRemote extracts (host, owner, repo) from an HTTPS or SSH Git remote URL.
func ParseGitHubRemote(remote string, knownHosts map[string]bool) (GitHubRepo, bool) {
	s := strings.TrimSpace(remote)
	if s == "" {
		return GitHubRepo{}, false
	}
	var host, owner, name string
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" {
			return GitHubRepo{}, false
		}
		host = normalizeHost(u.Hostname())
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) != 2 {
			return GitHubRepo{}, false
		}
		owner = parts[0]
		name = strings.TrimSuffix(parts[1], ".git")
	} else if m := scpRemoteRE.FindStringSubmatch(s); len(m) == 4 {
		host = normalizeHost(m[1])
		owner = m[2]
		name = strings.TrimSuffix(m[3], ".git")
	} else {
		return GitHubRepo{}, false
	}
	if host == "" || !validSlugRE.MatchString(owner) || !validSlugRE.MatchString(name) {
		return GitHubRepo{}, false
	}
	if !isGitHubHost(host, knownHosts) {
		return GitHubRepo{}, false
	}
	return GitHubRepo{Host: host, Owner: owner, Name: name}, true
}

func isGitHubHost(host string, knownHosts map[string]bool) bool {
	if host == "github.com" || strings.HasPrefix(host, "github.") || strings.Contains(host, ".github.") {
		return true
	}
	if knownHosts[host] {
		return true
	}
	return false
}

func normalizeHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.TrimSuffix(h, ".")
	h = strings.TrimSuffix(h, ":443")
	return h
}

// RemoteGitHubRepo resolves the GitHub repository pointed to by the named Git remote in dir.
func RemoteGitHubRepo(ctx context.Context, dir, remote string, knownHosts map[string]bool) (GitHubRepo, bool) {
	if dir == "" || !dirExists(dir) {
		return GitHubRepo{}, false
	}
	if remote == "" {
		remote = "origin"
	}
	out, err := runGit(ctx, dir, nil, "remote", "get-url", remote)
	if err != nil {
		return GitHubRepo{}, false
	}
	return ParseGitHubRemote(out, knownHosts)
}

// OriginGitHubRepo resolves the GitHub repository pointed to by `origin` in dir.
func OriginGitHubRepo(ctx context.Context, dir string, knownHosts map[string]bool) (GitHubRepo, bool) {
	return RemoteGitHubRepo(ctx, dir, "origin", knownHosts)
}

type cachedToken struct {
	token        string
	expiresAt    time.Time
	missingUntil time.Time
}

type cachedPRResult struct {
	info      PRInfo
	found     bool
	expiresAt time.Time
}

// GitHubChecker batches pull request lookups via GitHub's GraphQL API using
// credentials resolved from the local `gh` CLI or environment variables.
type GitHubChecker struct {
	httpClient *http.Client
	tokenFn    func(ctx context.Context, host string) (string, error)
	graphqlURL func(host string) string
	nowFn      func() time.Time
	cacheTTL   time.Duration
	envFn      func() []string
	log        *slog.Logger

	mu             sync.Mutex
	tokens         map[string]cachedToken
	tokInFlight    map[string]chan struct{}
	rateLimitUntil map[string]time.Time
	cache          map[string]cachedPRResult
	knownHosts     map[string]bool
	hostsReadAt    time.Time
}

// NewGitHubChecker creates a new GitHub PR status checker.
func NewGitHubChecker() *GitHubChecker {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	ttl := ghResultCacheTTL
	if raw := strings.TrimSpace(os.Getenv("HERMESH_GITHUB_CACHE_TTL_MS")); raw != "" {
		if ms, err := strconv.Atoi(raw); err == nil && ms >= 0 {
			ttl = time.Duration(ms) * time.Millisecond
		}
	}
	c := &GitHubChecker{
		httpClient:     &http.Client{Timeout: ghHTTPTimeout, Transport: transport},
		tokenFn:        defaultGhAuthToken,
		graphqlURL:     defaultGraphQLURL,
		nowFn:          time.Now,
		cacheTTL:       ttl,
		log:            slog.Default(),
		tokens:         make(map[string]cachedToken),
		tokInFlight:    make(map[string]chan struct{}),
		rateLimitUntil: make(map[string]time.Time),
		cache:          make(map[string]cachedPRResult),
	}
	transport.Proxy = c.proxyForRequest
	return c
}

// SetEnv configures the workload environment supplier used to resolve outbound
// proxy settings for GitHub GraphQL requests.
func (c *GitHubChecker) SetEnv(fn func() []string) {
	c.mu.Lock()
	c.envFn = fn
	c.mu.Unlock()
}

func (c *GitHubChecker) proxyForRequest(req *http.Request) (*url.URL, error) {
	c.mu.Lock()
	fn := c.envFn
	c.mu.Unlock()
	if fn == nil {
		return shellenvProxy(req)
	}
	env := fn()
	cfg := httpproxy.Config{
		HTTPProxy:  rt.EnvValueFold(env, "HTTP_PROXY"),
		HTTPSProxy: rt.EnvValueFold(env, "HTTPS_PROXY"),
		NoProxy:    rt.EnvValueFold(env, "NO_PROXY"),
	}
	if cfg.HTTPProxy == "" && cfg.HTTPSProxy == "" {
		all := rt.EnvValueFold(env, "ALL_PROXY")
		cfg.HTTPProxy, cfg.HTTPSProxy = all, all
	}
	return cfg.ProxyFunc()(req.URL)
}

// SetLogger configures the diagnostic logger for GitHub PR lookups.
func (c *GitHubChecker) SetLogger(l *slog.Logger) {
	if c == nil || l == nil {
		return
	}
	c.mu.Lock()
	c.log = l
	c.mu.Unlock()
}

// SetCacheTTL overrides the per-PR result cache TTL (intended for tests).
func (c *GitHubChecker) SetCacheTTL(d time.Duration) {
	c.mu.Lock()
	c.cacheTTL = d
	c.mu.Unlock()
}

func shellenvProxy(req *http.Request) (*url.URL, error) {
	if u, err := http.ProxyFromEnvironment(req); u != nil || err != nil {
		return u, err
	}
	host := req.URL.Hostname()
	if strings.EqualFold(host, "localhost") {
		return nil, nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil, nil
	}
	var httpsProxy, httpProxy, allProxy string
	for _, kv := range shellenv.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || v == "" {
			continue
		}
		switch strings.ToUpper(k) {
		case "HTTPS_PROXY":
			if httpsProxy == "" {
				httpsProxy = v
			}
		case "HTTP_PROXY":
			if httpProxy == "" {
				httpProxy = v
			}
		case "ALL_PROXY":
			if allProxy == "" {
				allProxy = v
			}
		}
	}
	raw := httpProxy
	if req.URL.Scheme == "https" && httpsProxy != "" {
		raw = httpsProxy
	}
	if raw == "" {
		raw = allProxy
	}
	if raw == "" {
		return nil, nil
	}
	return url.Parse(raw)
}

func defaultGraphQLURL(host string) string {
	if override := strings.TrimSpace(os.Getenv("HERMESH_GITHUB_GRAPHQL_URL")); override != "" {
		return override
	}
	if host == "" || host == "github.com" {
		return "https://api.github.com/graphql"
	}
	return "https://" + host + "/api/graphql"
}

func defaultGhAuthToken(ctx context.Context, host string) (string, error) {
	if tok := strings.TrimSpace(os.Getenv("HERMESH_GITHUB_TEST_TOKEN")); tok != "" {
		return tok, nil
	}
	env := shellenv.Environ()
	if host == "github.com" {
		for _, kv := range env {
			k, v, ok := strings.Cut(kv, "=")
			if ok && (k == "GH_TOKEN" || k == "GITHUB_TOKEN") && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v), nil
			}
		}
	} else {
		for _, kv := range env {
			k, v, ok := strings.Cut(kv, "=")
			if ok && (k == "GH_ENTERPRISE_TOKEN" || k == "GITHUB_ENTERPRISE_TOKEN") && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v), nil
			}
		}
	}
	ghBin := findBinaryInEnv("gh", env)
	if ghBin == "" {
		return "", fmt.Errorf("gh CLI not found")
	}
	cctx, cancel := context.WithTimeout(ctx, ghTokenCmdTimeout)
	defer cancel()
	stdout, _, err := rt.RunCommandInput(cctx, ghBin, []string{"auth", "token", "--hostname", host}, "", env, "")
	if err != nil {
		if cctx.Err() != nil {
			return "", cctx.Err()
		}
		return "", err
	}
	tok := strings.TrimSpace(string(stdout))
	if tok == "" {
		return "", fmt.Errorf("empty gh token")
	}
	return tok, nil
}

func findBinaryInEnv(name string, env []string) string {
	var pathVal string
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && strings.EqualFold(k, "PATH") {
			pathVal = v
			break
		}
	}
	exts := []string{""}
	if filepath.Separator == '\\' {
		exts = []string{".exe", ".cmd", ".bat", ""}
	}
	for _, dir := range filepath.SplitList(pathVal) {
		if dir == "" {
			continue
		}
		for _, ext := range exts {
			cand := filepath.Join(dir, name+ext)
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand
			}
		}
	}
	return ""
}

// KnownHosts returns configured GitHub hosts from ~/.config/gh/hosts.yml (plus github.com).
func (c *GitHubChecker) KnownHosts() map[string]bool {
	now := c.nowFn()
	c.mu.Lock()
	if c.knownHosts != nil && now.Sub(c.hostsReadAt) < time.Minute {
		cp := make(map[string]bool, len(c.knownHosts))
		for k, v := range c.knownHosts {
			cp[k] = v
		}
		c.mu.Unlock()
		return cp
	}
	c.mu.Unlock()

	hosts := map[string]bool{"github.com": true}
	if ghHost := normalizeHost(os.Getenv("GH_HOST")); ghHost != "" {
		hosts[ghHost] = true
	}
	cfgDir := os.Getenv("GH_CONFIG_DIR")
	if cfgDir == "" {
		if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
			cfgDir = filepath.Join(xdg, "gh")
		} else if home, err := os.UserHomeDir(); err == nil && home != "" {
			cfgDir = filepath.Join(home, ".config", "gh")
		}
	}
	if cfgDir != "" {
		if raw, err := os.ReadFile(filepath.Join(cfgDir, "hosts.yml")); err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				if len(line) > 0 && line[0] != ' ' && line[0] != '\t' && line[0] != '#' {
					if h, ok := strings.CutSuffix(strings.TrimSpace(line), ":"); ok {
						if nh := normalizeHost(h); nh != "" {
							hosts[nh] = true
						}
					}
				}
			}
		}
	}

	c.mu.Lock()
	c.knownHosts = hosts
	c.hostsReadAt = now
	cp := make(map[string]bool, len(hosts))
	for k, v := range hosts {
		cp[k] = v
	}
	c.mu.Unlock()
	return cp
}

func lookupCacheKey(l PRLookup) string {
	if l.Number > 0 {
		return fmt.Sprintf("%s/%s/%s#%d", l.Repo.Host, strings.ToLower(l.Repo.Owner), strings.ToLower(l.Repo.Name), l.Number)
	}
	return fmt.Sprintf("%s/%s/%s@%s", l.Repo.Host, strings.ToLower(l.Repo.Owner), strings.ToLower(l.Repo.Name), l.Branch)
}

func (c *GitHubChecker) getToken(ctx context.Context, host string, bypassNegative bool) (string, bool) {
	for {
		now := c.nowFn()
		c.mu.Lock()
		if until := c.rateLimitUntil[host]; now.Before(until) {
			c.mu.Unlock()
			return "", false
		}
		entry := c.tokens[host]
		if entry.token != "" && now.Before(entry.expiresAt) {
			tok := entry.token
			c.mu.Unlock()
			return tok, true
		}
		if !bypassNegative && now.Before(entry.missingUntil) {
			c.mu.Unlock()
			return "", false
		}
		if waitCh, busy := c.tokInFlight[host]; busy {
			c.mu.Unlock()
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return "", false
			}
		}
		doneCh := make(chan struct{})
		if c.tokInFlight == nil {
			c.tokInFlight = make(map[string]chan struct{})
		}
		c.tokInFlight[host] = doneCh
		c.mu.Unlock()

		tok, err := c.tokenFn(ctx, host)
		finNow := c.nowFn()
		c.mu.Lock()
		log := c.log
		delete(c.tokInFlight, host)
		close(doneCh)
		if err != nil || tok == "" {
			timedOut := errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || ctx.Err() != nil
			if !timedOut {
				c.tokens[host] = cachedToken{missingUntil: finNow.Add(ghMissingBackoff)}
			}
			c.mu.Unlock()
			if log != nil && err != nil {
				log.Debug("github token lookup skipped", "host", host, "timed_out", timedOut, "err", err)
			}
			return "", false
		}
		c.tokens[host] = cachedToken{token: tok, expiresAt: finNow.Add(ghTokenTTL)}
		c.mu.Unlock()
		return tok, true
	}
}

func (c *GitHubChecker) evictToken(host, badToken string) {
	c.mu.Lock()
	if c.tokens[host].token == badToken {
		delete(c.tokens, host)
	}
	c.mu.Unlock()
}

// QueryBatch resolves pull request states for multiple lookups, coalescing all
// lookups per GitHub host into a single GraphQL request.
func (c *GitHubChecker) QueryBatch(ctx context.Context, lookups []PRLookup) map[string]PRInfo {
	return c.queryBatchInternal(ctx, lookups, false, false)
}

// QueryBatchRich resolves pull request states and titles for conversation links,
// applying longer state-aware cache TTLs (15m merged, 5m closed, 60s open/draft).
func (c *GitHubChecker) QueryBatchRich(ctx context.Context, lookups []PRLookup) map[string]PRInfo {
	return c.queryBatchInternal(ctx, lookups, true, false)
}

// QueryBatchOptions resolves pull request states and optionally bypasses the
// short-lived per-PR result and missing-token caches on explicit user refresh.
func (c *GitHubChecker) QueryBatchOptions(ctx context.Context, lookups []PRLookup, bypassCache bool) map[string]PRInfo {
	return c.queryBatchInternal(ctx, lookups, false, bypassCache)
}

func (c *GitHubChecker) queryBatchInternal(ctx context.Context, lookups []PRLookup, tieredTTL, bypassCache bool) map[string]PRInfo {
	if c == nil || len(lookups) == 0 {
		return nil
	}
	now := c.nowFn()
	out := make(map[string]PRInfo, len(lookups))
	byHost := make(map[string][]PRLookup)

	c.mu.Lock()
	for _, l := range lookups {
		if l.Key == "" || l.Repo.Host == "" || l.Repo.Owner == "" || l.Repo.Name == "" || (l.Number == 0 && l.Branch == "") {
			continue
		}
		if !bypassCache {
			ck := lookupCacheKey(l)
			if hit, ok := c.cache[ck]; ok && now.Before(hit.expiresAt) {
				if hit.found {
					out[l.Key] = hit.info
				}
				continue
			}
		}
		if len(byHost[l.Repo.Host]) < maxPRBatchPerHost {
			byHost[l.Repo.Host] = append(byHost[l.Repo.Host], l)
		}
	}
	c.mu.Unlock()

	for host, list := range byHost {
		tok, ok := c.getToken(ctx, host, bypassCache)
		if !ok {
			continue
		}
		res, authFailed := c.queryHostBatch(ctx, host, tok, list, tieredTTL)
		if authFailed {
			c.evictToken(host, tok)
			if freshTok, ok2 := c.getToken(ctx, host, true); ok2 && freshTok != tok {
				res, _ = c.queryHostBatch(ctx, host, freshTok, list, tieredTTL)
			}
		}
		for k, v := range res {
			out[k] = v
		}
	}
	return out
}

type gqlPRNode struct {
	Number      uint32 `json:"number"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	State       string `json:"state"`
	IsDraft     bool   `json:"isDraft"`
	BaseRefName string `json:"baseRefName"`
	HeadRefName string `json:"headRefName"`
}

func (c *GitHubChecker) entryTTL(state sessionv1.PullRequestState, found, tiered bool) time.Duration {
	if !tiered {
		return c.cacheTTL
	}
	var want time.Duration
	if !found {
		want = ghRichOpenTTL
	} else {
		switch state {
		case sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED:
			want = ghRichMergedTTL
		case sessionv1.PullRequestState_PULL_REQUEST_STATE_CLOSED:
			want = ghRichClosedTTL
		default:
			want = ghRichOpenTTL
		}
	}
	if c.cacheTTL > want {
		return c.cacheTTL
	}
	return want
}

func (c *GitHubChecker) queryHostBatch(ctx context.Context, host, token string, list []PRLookup, tieredTTL bool) (map[string]PRInfo, bool) {
	type repoGroup struct {
		owner string
		name  string
		items []int // indices into list
	}
	var groups []repoGroup
	groupIdx := make(map[string]int)
	for i, l := range list {
		rk := strings.ToLower(l.Repo.Owner + "/" + l.Repo.Name)
		idx, exists := groupIdx[rk]
		if !exists {
			idx = len(groups)
			groupIdx[rk] = idx
			groups = append(groups, repoGroup{owner: l.Repo.Owner, name: l.Repo.Name})
		}
		groups[idx].items = append(groups[idx].items, i)
	}

	var varDecls []string
	vars := make(map[string]any, len(groups)*2+len(list))
	var body strings.Builder
	for gi, g := range groups {
		oVar := fmt.Sprintf("o%d", gi)
		nVar := fmt.Sprintf("n%d", gi)
		varDecls = append(varDecls, fmt.Sprintf("$%s: String!", oVar), fmt.Sprintf("$%s: String!", nVar))
		vars[oVar] = g.owner
		vars[nVar] = g.name
		fmt.Fprintf(&body, "  r%d: repository(owner: $%s, name: $%s) {\n", gi, oVar, nVar)
		for _, li := range g.items {
			l := list[li]
			if l.Number > 0 {
				fmt.Fprintf(&body, "    q%d: pullRequest(number: %d) { number url title state isDraft baseRefName headRefName }\n", li, l.Number)
			} else {
				bVar := fmt.Sprintf("b%d", li)
				varDecls = append(varDecls, fmt.Sprintf("$%s: String!", bVar))
				vars[bVar] = l.Branch
				fmt.Fprintf(&body, "    q%d: pullRequests(headRefName: $%s, first: 5, orderBy: {field: CREATED_AT, direction: DESC}) { nodes { number url title state isDraft baseRefName headRefName } }\n", li, bVar)
			}
		}
		body.WriteString("  }\n")
	}

	query := fmt.Sprintf("query(%s) {\n%s}", strings.Join(varDecls, ", "), body.String())
	payload, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return nil, false
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.graphqlURL(host), bytes.NewReader(payload))
	if err != nil {
		return nil, false
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Hermesh/1.0")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.mu.Lock()
		log := c.log
		c.mu.Unlock()
		if log != nil && ctx.Err() == nil {
			log.Debug("github graphql request failed", "host", host, "lookups", len(list), "err", err)
		}
		return nil, false
	}
	defer resp.Body.Close()

	c.observeRateLimit(host, resp)
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, true
	}
	if resp.StatusCode != http.StatusOK {
		c.mu.Lock()
		log := c.log
		c.mu.Unlock()
		if log != nil {
			log.Debug("github graphql non-200 response", "host", host, "status", resp.StatusCode, "lookups", len(list))
		}
		return nil, false
	}

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, false
	}
	var parsed struct {
		Data map[string]map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rawBody, &parsed); err != nil || parsed.Data == nil {
		return nil, false
	}

	now := c.nowFn()
	out := make(map[string]PRInfo, len(list))
	c.mu.Lock()
	defer c.mu.Unlock()
	missTTL := c.entryTTL(sessionv1.PullRequestState_PULL_REQUEST_STATE_UNSPECIFIED, false, tieredTTL)

	for gi, g := range groups {
		repoMap := parsed.Data[fmt.Sprintf("r%d", gi)]
		for _, li := range g.items {
			l := list[li]
			ck := lookupCacheKey(l)
			rawField, exists := repoMap[fmt.Sprintf("q%d", li)]
			if !exists || len(rawField) == 0 || string(rawField) == "null" {
				c.putCacheLocked(ck, cachedPRResult{found: false, expiresAt: now.Add(missTTL)}, now)
				continue
			}
			var chosen *gqlPRNode
			if l.Number > 0 {
				var node gqlPRNode
				if json.Unmarshal(rawField, &node) == nil && node.Number > 0 {
					chosen = &node
				}
			} else {
				var conn struct {
					Nodes []gqlPRNode `json:"nodes"`
				}
				if json.Unmarshal(rawField, &conn) == nil {
					chosen = pickBestBranchPR(conn.Nodes)
				}
			}
			if chosen == nil {
				c.putCacheLocked(ck, cachedPRResult{found: false, expiresAt: now.Add(missTTL)}, now)
				continue
			}
			st := mapGraphQLPRState(chosen.State, chosen.IsDraft)
			ttl := c.entryTTL(st, true, tieredTTL)
			info := PRInfo{
				Number:      chosen.Number,
				URL:         chosen.URL,
				Title:       strings.TrimSpace(chosen.Title),
				State:       st,
				BaseRefName: chosen.BaseRefName,
				HeadRefName: chosen.HeadRefName,
			}
			c.putCacheLocked(ck, cachedPRResult{info: info, found: true, expiresAt: now.Add(ttl)}, now)
			out[l.Key] = info
			if l.Number == 0 && info.Number > 0 {
				numKey := lookupCacheKey(PRLookup{Repo: l.Repo, Number: info.Number})
				c.putCacheLocked(numKey, cachedPRResult{info: info, found: true, expiresAt: now.Add(ttl)}, now)
			}
		}
	}
	return out, false
}

func (c *GitHubChecker) putCacheLocked(ck string, entry cachedPRResult, now time.Time) {
	if _, exists := c.cache[ck]; !exists && len(c.cache) >= maxPRCacheEntries {
		var oldestKey string
		var oldestExp time.Time
		for k, v := range c.cache {
			if !now.Before(v.expiresAt) {
				delete(c.cache, k)
				continue
			}
			if oldestKey == "" || v.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.expiresAt
			}
		}
		if len(c.cache) >= maxPRCacheEntries && oldestKey != "" {
			delete(c.cache, oldestKey)
		}
	}
	c.cache[ck] = entry
}

// pickBestBranchPR prefers an open/draft PR over a merged PR, and a merged PR
// over an unmerged closed PR when multiple historical PRs share a branch name.
func pickBestBranchPR(nodes []gqlPRNode) *gqlPRNode {
	var best *gqlPRNode
	bestRank := 0
	for i := range nodes {
		n := &nodes[i]
		if n.Number == 0 {
			continue
		}
		rank := 1
		switch strings.ToUpper(n.State) {
		case "OPEN":
			rank = 3
		case "MERGED":
			rank = 2
		}
		if rank > bestRank {
			bestRank = rank
			best = n
		}
	}
	return best
}

func mapGraphQLPRState(state string, isDraft bool) sessionv1.PullRequestState {
	switch strings.ToUpper(state) {
	case "MERGED":
		return sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED
	case "CLOSED":
		return sessionv1.PullRequestState_PULL_REQUEST_STATE_CLOSED
	case "OPEN":
		if isDraft {
			return sessionv1.PullRequestState_PULL_REQUEST_STATE_DRAFT
		}
		return sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN
	default:
		return sessionv1.PullRequestState_PULL_REQUEST_STATE_UNSPECIFIED
	}
}

func (c *GitHubChecker) observeRateLimit(host string, resp *http.Response) {
	rem := resp.Header.Get("X-RateLimit-Remaining")
	if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusForbidden && rem != "0" {
		return
	}
	now := c.nowFn()
	until := now.Add(ghDefaultRateDelay)
	if resetStr := resp.Header.Get("X-RateLimit-Reset"); resetStr != "" {
		if sec, err := strconv.ParseInt(resetStr, 10, 64); err == nil {
			if t := time.Unix(sec, 0); t.After(now) && t.Sub(now) <= 2*time.Hour {
				until = t
			}
		}
	}
	c.mu.Lock()
	c.rateLimitUntil[host] = until
	c.mu.Unlock()
}

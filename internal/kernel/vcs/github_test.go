package vcs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

func TestParseGitHubRemoteAndURLs(t *testing.T) {
	known := map[string]bool{"github.com": true, "ghe.corp.internal": true}
	cases := []struct {
		raw  string
		want GitHubRepo
		ok   bool
	}{
		{"https://github.com/hermeshai/hermesh.git", GitHubRepo{"github.com", "hermeshai", "hermesh"}, true},
		{"git@github.com:hermeshai/hermesh-cloud.git", GitHubRepo{"github.com", "hermeshai", "hermesh-cloud"}, true},
		{"ssh://git@ghe.corp.internal:2222/team/service", GitHubRepo{"ghe.corp.internal", "team", "service"}, true},
		{"https://gitlab.com/org/repo.git", GitHubRepo{}, false},
		{"/tmp/local/bare.git", GitHubRepo{}, false},
	}
	for _, tc := range cases {
		got, ok := ParseGitHubRemote(tc.raw, known)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("ParseGitHubRemote(%q) = (%+v, %v), want (%+v, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}

	urls := ExtractGitHubPRURLs("Created PR:\nhttps://github.com/hermeshai/hermesh/pull/71\nand earlier https://github.com/hermeshai/hermesh-cloud/pull/12/files")
	if len(urls) != 2 || urls[0].Number != 71 || urls[0].Repo.Name != "hermesh" || urls[1].Number != 12 {
		t.Fatalf("unexpected extracted URLs: %+v", urls)
	}
}

func TestGitHubCheckerBatchCoalescingAndFallback(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if got := r.Header.Get("Authorization"); got != "Bearer test-tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var body struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode graphql: %v", err)
		}
		// Ensure all 3 lookups across 2 repos arrived in a single GraphQL request.
		if !strings.Contains(body.Query, "r0: repository") || !strings.Contains(body.Query, "r1: repository") {
			t.Errorf("expected multi-repo batch query, got:\n%s", body.Query)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{
			"data": {
				"r0": {
					"q0": {
						"number": 71,
						"url": "https://github.com/hermeshai/hermesh/pull/71",
						"title": "Her: polish routine failure copy",
						"state": "MERGED",
						"isDraft": false,
						"baseRefName": "main",
						"headRefName": "her/routine-failure-ux"
					},
					"q1": {
						"nodes": [
							{"number": 69, "url": "https://github.com/hermeshai/hermesh/pull/69", "title": "Old retry", "state": "CLOSED", "isDraft": false, "baseRefName": "main", "headRefName": "feat/retry"},
							{"number": 72, "url": "https://github.com/hermeshai/hermesh/pull/72", "title": "Feat: exponential retry", "state": "OPEN", "isDraft": true, "baseRefName": "main", "headRefName": "feat/retry"}
						]
					}
				},
				"r1": {
					"q2": {
						"number": 15,
						"url": "https://github.com/hermeshai/hermesh-cloud/pull/15",
						"state": "CLOSED",
						"isDraft": false,
						"baseRefName": "main",
						"headRefName": "chore/old"
					}
				}
			}
		}`)
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	checker := NewGitHubChecker()
	checker.nowFn = func() time.Time { return now }
	checker.tokenFn = func(_ context.Context, _ string) (string, error) { return "test-tok", nil }
	checker.graphqlURL = func(_ string) string { return srv.URL }

	lookups := []PRLookup{
		{Key: "s1", Repo: GitHubRepo{"github.com", "hermeshai", "hermesh"}, Number: 71},
		{Key: "s2", Repo: GitHubRepo{"github.com", "hermeshai", "hermesh"}, Branch: "feat/retry"},
		{Key: "s3", Repo: GitHubRepo{"github.com", "hermeshai", "hermesh-cloud"}, Number: 15},
	}
	res := checker.QueryBatch(context.Background(), lookups)
	if hits.Load() != 1 {
		t.Fatalf("expected 1 batched GraphQL request, got %d", hits.Load())
	}
	if res["s1"].State != sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED || res["s1"].BaseRefName != "main" || res["s1"].Title != "Her: polish routine failure copy" {
		t.Fatalf("unexpected s1: %+v", res["s1"])
	}
	// Branch lookup prefers OPEN/DRAFT (#72) over historical CLOSED (#69).
	if res["s2"].Number != 72 || res["s2"].State != sessionv1.PullRequestState_PULL_REQUEST_STATE_DRAFT || res["s2"].Title != "Feat: exponential retry" {
		t.Fatalf("unexpected s2: %+v", res["s2"])
	}
	if res["s3"].State != sessionv1.PullRequestState_PULL_REQUEST_STATE_CLOSED {
		t.Fatalf("unexpected s3: %+v", res["s3"])
	}

	// Within the 10s debounce window, repeated queries hit cache with 0 HTTP calls.
	now = now.Add(3 * time.Second)
	resCached := checker.QueryBatch(context.Background(), lookups)
	if hits.Load() != 1 || resCached["s1"].State != sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED {
		t.Fatalf("expected cache hit without HTTP request, hits=%d", hits.Load())
	}
}

func TestGitHubCheckerMissingTokenNegativeCache(t *testing.T) {
	var tokenCalls atomic.Int32
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	checker := NewGitHubChecker()
	checker.nowFn = func() time.Time { return now }
	checker.tokenFn = func(_ context.Context, _ string) (string, error) {
		tokenCalls.Add(1)
		return "", fmt.Errorf("gh not installed")
	}
	lookups := []PRLookup{{Key: "s1", Repo: GitHubRepo{"github.com", "hermeshai", "hermesh"}, Number: 71}}
	if got := checker.QueryBatch(context.Background(), lookups); len(got) != 0 {
		t.Fatalf("expected empty result without gh, got %+v", got)
	}
	now = now.Add(time.Minute)
	_ = checker.QueryBatch(context.Background(), lookups)
	if tokenCalls.Load() != 1 {
		t.Fatalf("expected missing gh token to be negative-cached for 5m, got %d calls", tokenCalls.Load())
	}

	// Explicit force (bypassCache) penetrates the negative cache immediately once gh is logged in.
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"data":{}}`)
	}))
	defer okSrv.Close()
	checker.graphqlURL = func(_ string) string { return okSrv.URL }
	checker.tokenFn = func(_ context.Context, _ string) (string, error) {
		tokenCalls.Add(1)
		return "fresh-tok", nil
	}
	_ = checker.QueryBatchOptions(context.Background(), lookups, true)
	if tokenCalls.Load() != 2 {
		t.Fatalf("expected bypassCache=true to retry token lookup immediately, got %d calls", tokenCalls.Load())
	}
}

func TestGitHubCheckerTimeoutDoesNotTriggerMissingBackoff(t *testing.T) {
	var tokenCalls atomic.Int32
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	checker := NewGitHubChecker()
	checker.nowFn = func() time.Time { return now }
	checker.tokenFn = func(_ context.Context, _ string) (string, error) {
		n := tokenCalls.Add(1)
		if n == 1 {
			return "", context.DeadlineExceeded
		}
		return "", fmt.Errorf("transient timeout: %w", context.DeadlineExceeded)
	}
	lookups := []PRLookup{{Key: "s1", Repo: GitHubRepo{"github.com", "hermeshai", "hermesh"}, Number: 71}}
	_ = checker.QueryBatch(context.Background(), lookups)
	now = now.Add(2 * time.Second)
	_ = checker.QueryBatch(context.Background(), lookups)
	if tokenCalls.Load() != 2 {
		t.Fatalf("expected transient token timeout NOT to trigger 5m missing backoff, got %d calls", tokenCalls.Load())
	}
}

func TestQueryBatchRichTieredCacheTTL(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": {
				"r0": {
					"q0": {"number": 10, "url": "https://github.com/acme-corp/orbit-engine/pull/10", "title": "Merged feature", "state": "MERGED", "isDraft": false, "baseRefName": "main", "headRefName": "feat/merged"},
					"q1": {"number": 11, "url": "https://github.com/acme-corp/orbit-engine/pull/11", "title": "Closed spike", "state": "CLOSED", "isDraft": false, "baseRefName": "main", "headRefName": "spike/closed"},
					"q2": {"number": 12, "url": "https://github.com/acme-corp/orbit-engine/pull/12", "title": "Open work", "state": "OPEN", "isDraft": false, "baseRefName": "main", "headRefName": "feat/open"},
					"q3": null
				}
			}
		}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	checker := NewGitHubChecker()
	checker.nowFn = func() time.Time { return now }
	checker.tokenFn = func(_ context.Context, _ string) (string, error) { return "test-tok", nil }
	checker.graphqlURL = func(_ string) string { return srv.URL }

	repo := GitHubRepo{Host: "github.com", Owner: "acme-corp", Name: "orbit-engine"}
	all := []PRLookup{
		{Key: "merged", Repo: repo, Number: 10},
		{Key: "closed", Repo: repo, Number: 11},
		{Key: "open", Repo: repo, Number: 12},
		{Key: "miss", Repo: repo, Number: 999},
	}
	res := checker.QueryBatchRich(context.Background(), all)
	if hits.Load() != 1 || len(res) != 3 {
		t.Fatalf("initial QueryBatchRich hits=%d len=%d, want 1 and 3", hits.Load(), len(res))
	}

	// At +45s: OPEN, CLOSED, MERGED, and negative-cached miss all remain cached -> 0 HTTP requests.
	now = now.Add(45 * time.Second)
	_ = checker.QueryBatchRich(context.Background(), all)
	if hits.Load() != 1 {
		t.Fatalf("expected all entries cached at +45s, hits=%d", hits.Load())
	}

	// At +2m: MERGED (15m) and CLOSED (5m) remain cached; querying only them makes 0 HTTP requests.
	now = now.Add(75 * time.Second) // total +2m
	_ = checker.QueryBatchRich(context.Background(), all[:2])
	if hits.Load() != 1 {
		t.Fatalf("expected MERGED and CLOSED cached at +2m, hits=%d", hits.Load())
	}

	// At +6m: MERGED (15m) remains cached; querying only MERGED makes 0 HTTP requests, while CLOSED re-queries.
	now = now.Add(4 * time.Minute) // total +6m
	_ = checker.QueryBatchRich(context.Background(), all[:1])
	if hits.Load() != 1 {
		t.Fatalf("expected MERGED cached at +6m, hits=%d", hits.Load())
	}
	_ = checker.QueryBatchRich(context.Background(), all[1:2])
	if hits.Load() != 2 {
		t.Fatalf("expected CLOSED to re-query after 5m TTL, hits=%d", hits.Load())
	}
}

func TestGitHubCheckerHonorsDynamicWorkloadProxy(t *testing.T) {
	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"data":{"r0":{"q0":{"number":88,"url":"https://github.com/hermeshai/hermesh/pull/88","state":"OPEN","isDraft":false,"baseRefName":"main","headRefName":"feat/proxy"}}}}`)
	}))
	defer proxySrv.Close()

	var currentEnv []string
	checker := NewGitHubChecker()
	checker.SetCacheTTL(0)
	checker.tokenFn = func(_ context.Context, _ string) (string, error) { return "test-tok", nil }
	checker.graphqlURL = func(_ string) string { return "http://github-api.proxy-test.invalid/graphql" }
	checker.SetEnv(func() []string { return currentEnv })

	lookup := []PRLookup{{Key: "k1", Repo: GitHubRepo{"github.com", "hermeshai", "hermesh"}, Number: 88}}

	// 1. Under Direct mode (NO_PROXY=*), unresolvable host fails without hitting proxySrv.
	currentEnv = []string{"NO_PROXY=*", "no_proxy=*"}
	if got := checker.QueryBatch(context.Background(), lookup); len(got) != 0 || proxyHits.Load() != 0 {
		t.Fatalf("expected Direct mode to bypass proxy and fail DNS, got=%+v hits=%d", got, proxyHits.Load())
	}

	// 2. Switching workload env to HTTP_PROXY routes GraphQL batch query through proxySrv.
	currentEnv = []string{"HTTP_PROXY=" + proxySrv.URL, "NO_PROXY=127.0.0.1,localhost"}
	got := checker.QueryBatch(context.Background(), lookup)
	if got["k1"].State != sessionv1.PullRequestState_PULL_REQUEST_STATE_OPEN || proxyHits.Load() != 1 {
		t.Fatalf("expected proxied GraphQL lookup to resolve PR #88 OPEN, got=%+v hits=%d", got, proxyHits.Load())
	}

	// 3. Matching NO_PROXY rule (*.proxy-test.invalid -> .proxy-test.invalid) bypasses proxySrv.
	currentEnv = []string{"HTTP_PROXY=" + proxySrv.URL, "NO_PROXY=127.0.0.1,.proxy-test.invalid"}
	if gotBypass := checker.QueryBatch(context.Background(), lookup); len(gotBypass) != 0 || proxyHits.Load() != 1 {
		t.Fatalf("expected NO_PROXY domain match to bypass proxySrv, got=%+v hits=%d", gotBypass, proxyHits.Load())
	}
}

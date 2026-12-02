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
						"state": "MERGED",
						"isDraft": false,
						"baseRefName": "main",
						"headRefName": "her/routine-failure-ux"
					},
					"q1": {
						"nodes": [
							{"number": 69, "url": "https://github.com/hermeshai/hermesh/pull/69", "state": "CLOSED", "isDraft": false, "baseRefName": "main", "headRefName": "feat/retry"},
							{"number": 72, "url": "https://github.com/hermeshai/hermesh/pull/72", "state": "OPEN", "isDraft": true, "baseRefName": "main", "headRefName": "feat/retry"}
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
	if res["s1"].State != sessionv1.PullRequestState_PULL_REQUEST_STATE_MERGED || res["s1"].BaseRefName != "main" {
		t.Fatalf("unexpected s1: %+v", res["s1"])
	}
	// Branch lookup prefers OPEN/DRAFT (#72) over historical CLOSED (#69).
	if res["s2"].Number != 72 || res["s2"].State != sessionv1.PullRequestState_PULL_REQUEST_STATE_DRAFT {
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
}

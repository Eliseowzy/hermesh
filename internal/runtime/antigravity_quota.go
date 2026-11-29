package runtime

import (
	"regexp"
	"strings"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// Antigravity sends these provider notices as assistant text followed by end_turn.
const (
	AntigravityQuotaNotice      = "⚠ Individual quota reached. Please upgrade your subscription to increase your limits."
	AntigravityNetworkNotice    = "⚠ There was a network issue connecting to the server, please try again."
	AntigravityTrafficNotice    = "⚠ Our servers are experiencing high traffic right now, please try again in a minute."
	AntigravityImageQuotaNotice = "⚠ Your image generation quota has been exceeded. Please try again later."
)

var antigravityErrorBannerRE = regexp.MustCompile(`(?i)^⚠\s*(?:there was a (?:network|server|connection) (?:issue|error)[^\r\n]*|(?:rate limit|server overloaded|service unavailable)[^\r\n]*please try again\.?)$`)

func normalizeWarningPrefix(s string) string {
	if rest, ok := strings.CutPrefix(s, "⚠\ufe0f"); ok {
		return "⚠" + rest
	}
	return s
}

func AntigravityQuotaFailure(text string) *Failure {
	msg := strings.TrimSpace(text)
	suffix, ok := strings.CutPrefix(normalizeWarningPrefix(msg), AntigravityQuotaNotice)
	if !ok {
		return nil
	}
	f := &Failure{Kind: sessionv1.FailureKind_FAILURE_KIND_QUOTA, Message: msg}
	if suffix == "" {
		return f
	}
	reset, ok := strings.CutPrefix(suffix, " Resets in ")
	if !ok {
		return nil
	}
	delay, err := time.ParseDuration(strings.TrimSuffix(reset, "."))
	if err != nil || delay <= 0 {
		return nil
	}
	f.RetryAfter = delay
	return f
}

// AntigravityStreamedFailure recognizes single-line ⚠ error banners that
// Antigravity streams as assistant text before completing a turn with end_turn.
func AntigravityStreamedFailure(text string) *Failure {
	msg := strings.TrimSpace(text)
	if msg == "" || strings.ContainsAny(msg, "\r\n") {
		return nil
	}
	if f := AntigravityQuotaFailure(msg); f != nil {
		return f
	}
	norm := normalizeWarningPrefix(msg)
	switch norm {
	case AntigravityNetworkNotice:
		return &Failure{Kind: sessionv1.FailureKind_FAILURE_KIND_NETWORK, Message: msg}
	case AntigravityTrafficNotice:
		return &Failure{Kind: sessionv1.FailureKind_FAILURE_KIND_RATE_LIMIT, Message: msg, RetryAfter: time.Minute}
	case AntigravityImageQuotaNotice:
		return &Failure{Kind: sessionv1.FailureKind_FAILURE_KIND_QUOTA, Message: msg}
	}
	if antigravityErrorBannerRE.MatchString(norm) {
		k := Classify(norm)
		if k == sessionv1.FailureKind_FAILURE_KIND_UNKNOWN {
			k = sessionv1.FailureKind_FAILURE_KIND_PROVIDER_ERROR
		}
		return &Failure{Kind: k, Message: msg}
	}
	return nil
}

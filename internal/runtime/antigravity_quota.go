package runtime

import (
	"regexp"
	"strconv"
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

var (
	antigravityErrorBannerRE    = regexp.MustCompile(`(?i)^⚠\s*(?:there was a (?:network|server|connection) (?:issue|error)[^\r\n]*|(?:rate limit|server overloaded|service unavailable|no capacity|at capacity)[^\r\n]*please try again\.?)$`)
	antigravityGRPCBannerRE     = regexp.MustCompile(`^⚠\s*(CANCELLED|UNKNOWN|INVALID_ARGUMENT|DEADLINE_EXCEEDED|NOT_FOUND|ALREADY_EXISTS|PERMISSION_DENIED|RESOURCE_EXHAUSTED|FAILED_PRECONDITION|ABORTED|OUT_OF_RANGE|UNIMPLEMENTED|INTERNAL|UNAVAILABLE|DATA_LOSS|UNAUTHENTICATED)\s+\(code\s+([1-5][0-9]{2})\):\s*((?:[^.!\r\n]|\.\S|\b(?:e\.g|i\.e)\.)+[.!]?(?:\s+(?:[Pp]lease|[Tt]ry|[Ww]ait|[Cc]ontact|[Ee]xpected)\b(?:[^.!\r\n]|\.\S)+[.!]?)?)$`)
	antigravityExecutorBannerRE = regexp.MustCompile(`(?i)^⚠\s*agent executor error:\s*(?:[^.!\r\n]|\.\S)+[.!]?$`)
)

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
	if msg == "" || len(msg) >= 256 || strings.ContainsAny(msg, "\r\n") {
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
	if m := antigravityGRPCBannerRE.FindStringSubmatch(norm); m != nil {
		grpcCode, detail := m[1], m[3]
		status, _ := strconv.Atoi(m[2])
		k := Classify(detail)
		if k == sessionv1.FailureKind_FAILURE_KIND_UNKNOWN {
			switch {
			case strings.EqualFold(strings.TrimSuffix(detail, "."), "requested entity was not found"),
				grpcCode == "DEADLINE_EXCEEDED":
				k = sessionv1.FailureKind_FAILURE_KIND_NETWORK
			case status == 404:
				k = sessionv1.FailureKind_FAILURE_KIND_PROVIDER_ERROR
			default:
				k = FromHTTPStatus(status, detail)
				if k == sessionv1.FailureKind_FAILURE_KIND_UNSPECIFIED {
					k = sessionv1.FailureKind_FAILURE_KIND_PROVIDER_ERROR
				}
			}
		}
		return &Failure{Kind: k, Message: msg, HTTPStatus: status}
	}
	if antigravityExecutorBannerRE.MatchString(norm) {
		k := Classify(norm)
		if k == sessionv1.FailureKind_FAILURE_KIND_UNKNOWN {
			k = sessionv1.FailureKind_FAILURE_KIND_PROVIDER_ERROR
		}
		return &Failure{Kind: k, Message: msg}
	}
	return nil
}

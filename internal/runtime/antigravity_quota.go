package runtime

import (
	"strings"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// Antigravity sends this account notice as assistant text followed by end_turn.
const AntigravityQuotaNotice = "⚠ Individual quota reached. Please upgrade your subscription to increase your limits."

func AntigravityQuotaFailure(text string) *Failure {
	msg := strings.TrimSpace(text)
	suffix, ok := strings.CutPrefix(msg, AntigravityQuotaNotice)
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

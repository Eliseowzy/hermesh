package acp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

func (s *session) handleQwenPawPermission(ctx context.Context, params json.RawMessage, reply func(any), replyErr func(int, string)) {
	var p struct {
		ToolCall struct {
			Title    string          `json:"title"`
			RawInput json.RawMessage `json:"rawInput"`
			Meta     struct {
				ExpiresAt *float64 `json:"qwenpaw.approval_expires_at"`
			} `json:"_meta"`
		} `json:"toolCall"`
		Options []struct {
			OptionID string `json:"optionId"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	if json.Unmarshal(params, &p) != nil {
		replyErr(-32602, "Invalid QwenPaw approval")
		return
	}
	cancel := func() { reply(map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}) }
	var reqExpiry time.Time
	if expiresAt := p.ToolCall.Meta.ExpiresAt; expiresAt != nil && !math.IsNaN(*expiresAt) && !math.IsInf(*expiresAt, 0) && *expiresAt > 0 && *expiresAt < 1e12 {
		sec, frac := math.Modf(*expiresAt)
		reqExpiry = time.Unix(int64(sec), int64(frac*float64(time.Second)))
		var stop context.CancelFunc
		ctx, stop = context.WithDeadline(ctx, reqExpiry)
		defer stop()
	}
	if ctx.Err() != nil {
		cancel()
		return
	}

	name, _, _ := strings.Cut(p.ToolCall.Title, " requires approval")
	var command, path, preview string
	switch name {
	case "Grep", "Glob":
		var input struct {
			Path           string `json:"path"`
			Pattern        string `json:"pattern"`
			IsRegex        bool   `json:"is_regex"`
			IncludePattern string `json:"include_pattern"`
		}
		if err := json.Unmarshal(p.ToolCall.RawInput, &input); err != nil {
			replyErr(-32602, "Invalid QwenPaw search approval")
			return
		}
		path = cmp.Or(input.Path, s.spec.Workdir)
		if path == "" || input.Pattern == "" {
			const message = "QwenPaw approval blocked: the search requires a path and pattern."
			s.emit(runtime.Event{Kind: runtime.EventNotice, Text: message})
			replyErr(-32602, message)
			return
		}
		preview = fmt.Sprintf("Path: %q\nPattern: %q", path, input.Pattern)
		if name == "Grep" {
			if input.IsRegex {
				preview += "\nMode: regular expression"
			}
			if input.IncludePattern != "" {
				preview += "\nInclude: " + strconv.Quote(input.IncludePattern)
			}
		}
	default:
		var input struct {
			Command            string `json:"command"`
			Cwd                string `json:"cwd"`
			FilePath           string `json:"file_path"`
			Path               string `json:"path"`
			ApproveExactTarget string `json:"approve_exact_target"`
		}
		if len(p.ToolCall.RawInput) != 0 && json.Unmarshal(p.ToolCall.RawInput, &input) != nil {
			replyErr(-32602, "Invalid QwenPaw approval")
			return
		}
		switch {
		case strings.TrimSpace(input.Command) != "":
			command, path, preview = input.Command, input.Cwd, input.Cwd
		case strings.TrimSpace(input.FilePath) != "":
			path, preview = input.FilePath, input.FilePath
		default:
			path = strings.TrimSpace(input.Path)
			preview = formatQwenPawToolInput(p.ToolCall.RawInput, input.ApproveExactTarget)
			if preview == "" {
				const message = "QwenPaw approval blocked: the request has no command or file path."
				s.emit(runtime.Event{Kind: runtime.EventNotice, Text: message})
				replyErr(-32602, message)
				return
			}
		}
	}

	// QwenPaw's older allow_once option could persist a rule for the session.
	const once = "allow_this_call"
	var supportsOnce bool
	var reject string
	for _, option := range p.Options {
		if option.Kind == "allow_once" && option.OptionID == once {
			supportsOnce = true
		}
		if option.Kind == "reject_once" {
			reject = option.OptionID
		}
	}
	if !supportsOnce {
		const message = "QwenPaw approval blocked: update QwenPaw to a version that supports one-time approvals in Hermesh."
		s.emit(runtime.Event{Kind: runtime.EventNotice, Text: message})
		replyErr(-32602, message)
		return
	}

	if s.spec.Gate == nil || ctx.Err() != nil {
		cancel()
		return
	}
	res, err := s.spec.Gate(ctx, runtime.ToolGateRequest{
		Delegated: true,
		Kind:      sessionv1.RuntimeRequestKind_RUNTIME_REQUEST_KIND_TOOL_APPROVAL,
		ExpiresAt: reqExpiry,
		Approval: &sessionv1.ToolApprovalPayload{
			ToolCategory: runtime.QwenPawApprovalCategory,
			ToolName:     name,
			Command:      command,
			TargetPath:   path,
			DiffPreview:  preview,
			Reason:       p.ToolCall.Title,
		},
	})
	deadline, hasDeadline := ctx.Deadline()
	if err != nil || ctx.Err() != nil || (hasDeadline && !time.Now().Before(deadline)) ||
		res.CancelTurn || (!res.Allowed && reject == "") {
		cancel()
		return
	}
	chosen := reject
	if res.Allowed {
		chosen = once
	}
	reply(map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": chosen}})
}

func formatQwenPawToolInput(raw json.RawMessage, exactTarget string) string {
	var fields map[string]any
	if len(raw) == 0 || json.Unmarshal(raw, &fields) != nil || len(fields) == 0 {
		return ""
	}
	cleaned := make(map[string]any, len(fields))
	for k, v := range fields {
		switch x := v.(type) {
		case nil:
			continue
		case string:
			if strings.TrimSpace(x) == "" {
				continue
			}
		case []any:
			if len(x) == 0 {
				continue
			}
		case map[string]any:
			if len(x) == 0 {
				continue
			}
		}
		cleaned[k] = v
	}
	if len(cleaned) == 0 {
		return ""
	}
	if len(cleaned) == 1 && cleaned["approve_exact_target"] != nil {
		return strings.TrimSpace(exactTarget)
	}
	var lines []string
	for _, k := range slices.Sorted(maps.Keys(cleaned)) {
		v := cleaned[k]
		if str, ok := v.(string); ok {
			if strings.Contains(str, "\n") {
				lines = append(lines, k+":\n"+str)
			} else {
				lines = append(lines, k+": "+str)
			}
			continue
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if enc.Encode(v) == nil {
			lines = append(lines, k+": "+strings.TrimSpace(buf.String()))
		}
	}
	return strings.Join(lines, "\n")
}

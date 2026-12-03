package codex

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

// appServerFor runs one app-server as the instance's sessions do: its binary, launch
// arguments and environment (a CODEX_HOME of its own reads its own threads).
func (d *Driver) appServerFor(ctx context.Context, cfg *sessionv1.ProviderInstanceConfig, do func(call func(method string, params, v any) error) error) error {
	bin := d.resolveBinary(cfg)
	if !runtime.Exists(bin) {
		return errors.New("codex not found")
	}
	args := []string{"app-server"}
	if len(cfg.GetLaunchArgs()) > 0 {
		args = slices.Clone(cfg.GetLaunchArgs())
	}
	return appServerArgs(ctx, runtime.BuildEnv(d.PathEnv, cfg.GetEnv()), bin, args, do)
}

type codexThread struct {
	ID             string  `json:"id"`
	Name           *string `json:"name"`
	Preview        string  `json:"preview"`
	Cwd            string  `json:"cwd"`
	CreatedAt      int64   `json:"createdAt"`
	UpdatedAt      int64   `json:"updatedAt"`
	Originator     *string `json:"originator"`
	ParentThreadID *string `json:"parentThreadId"`
	Ephemeral      bool    `json:"ephemeral"`
	Model          *string `json:"model"`
	Effort         *string `json:"reasoningEffort"`
}

// ListNativeSessions lists the threads Codex keeps from its index (thread/list with
// useStateDbOnly, newest first, a page of 100 at a time), leaving out those Hermesh started
// (their originator is hermesh's clientInfo name), sub-agents' and ephemeral ones.
func (d *Driver) ListNativeSessions(ctx context.Context, cfg *sessionv1.ProviderInstanceConfig, opts runtime.NativeListOptions) ([]runtime.NativeSession, bool, error) {
	var out []runtime.NativeSession
	capped := false
	err := d.appServerFor(ctx, cfg, func(call func(string, any, any) error) error {
		params := map[string]any{"sortKey": "updated_at", "limit": 100, "useStateDbOnly": true}
		for {
			var res struct {
				Data       []codexThread `json:"data"`
				NextCursor *string       `json:"nextCursor"`
			}
			if err := call("thread/list", params, &res); err != nil {
				return err
			}
			for _, t := range res.Data {
				if !opts.Since.IsZero() && t.UpdatedAt < opts.Since.Unix() {
					return nil
				}
				if t.ID == "" || t.Ephemeral || t.ParentThreadID != nil ||
					t.Originator != nil && strings.HasPrefix(*t.Originator, "hermesh") {
					continue
				}
				if opts.Max > 0 && len(out) == opts.Max {
					capped = true
					return nil
				}
				out = append(out, t.native())
			}
			if res.NextCursor == nil || *res.NextCursor == "" {
				return nil
			}
			params["cursor"] = *res.NextCursor
		}
	})
	return out, capped, err
}

func (t codexThread) native() runtime.NativeSession {
	title := ""
	if t.Name != nil {
		title = strings.TrimSpace(*t.Name)
	}
	s := runtime.NativeSession{
		ID:        t.ID,
		Title:     title,
		Preview:   strings.TrimSpace(t.Preview),
		Cwd:       t.Cwd,
		CreatedAt: time.Unix(t.CreatedAt, 0),
		UpdatedAt: time.Unix(t.UpdatedAt, 0),
	}
	if t.Model != nil {
		s.Model = *t.Model
	}
	if t.Effort != nil {
		s.Effort = *t.Effort
	}
	return s
}

// ReadNativeSession reads a thread (thread/read) and its latest turns with thread/turns/list's
// summary view: each turn's message from the owner and Codex's answer, without its commands
// and reasoning.
func (d *Driver) ReadNativeSession(ctx context.Context, cfg *sessionv1.ProviderInstanceConfig, id string, maxTurns int) (*runtime.NativeConversation, error) {
	var thread struct {
		Thread codexThread `json:"thread"`
	}
	var res struct {
		Data []struct {
			ID          string `json:"id"`
			Status      string `json:"status"`
			StartedAt   *int64 `json:"startedAt"`
			CompletedAt *int64 `json:"completedAt"`
			Items       []struct {
				Type    string `json:"type"`
				Text    string `json:"text"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"items"`
		} `json:"data"`
		NextCursor *string `json:"nextCursor"`
	}
	err := d.appServerFor(ctx, cfg, func(call func(string, any, any) error) error {
		if err := call("thread/read", map[string]any{"threadId": id}, &thread); err != nil {
			return err
		}
		return call("thread/turns/list", map[string]any{
			"threadId": id, "limit": maxTurns, "itemsView": "summary", "sortDirection": "desc",
		}, &res)
	})
	if err != nil {
		return nil, err
	}
	conv := &runtime.NativeConversation{
		NativeSession: thread.Thread.native(),
		Turns:         make([]runtime.NativeTurn, 0, len(res.Data)),
		Earlier:       res.NextCursor != nil && *res.NextCursor != "",
	}
	for _, t := range slices.Backward(res.Data) {
		turn := runtime.NativeTurn{ID: t.ID, Status: turnStatus(t.Status)}
		if t.StartedAt != nil {
			turn.StartedAt = time.Unix(*t.StartedAt, 0)
		}
		if t.CompletedAt != nil {
			turn.CompletedAt = time.Unix(*t.CompletedAt, 0)
		}
		var prompt []string
		for _, it := range t.Items {
			switch it.Type {
			case "userMessage":
				for _, c := range it.Content {
					if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
						prompt = append(prompt, c.Text)
					}
				}
			case "agentMessage":
				if strings.TrimSpace(it.Text) != "" {
					turn.Replies = append(turn.Replies, it.Text)
				}
			}
		}
		turn.Prompt = strings.Join(prompt, "\n\n")
		conv.Turns = append(conv.Turns, turn)
	}
	return conv, nil
}

func turnStatus(s string) sessionv1.RunStatus {
	switch s {
	case "interrupted":
		return sessionv1.RunStatus_RUN_STATUS_INTERRUPTED
	case "failed":
		return sessionv1.RunStatus_RUN_STATUS_FAILED
	default:
		return sessionv1.RunStatus_RUN_STATUS_COMPLETED
	}
}

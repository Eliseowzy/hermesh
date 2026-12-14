package feishu

import (
	"encoding/json"
	"strings"

	"github.com/hermeshai/hermesh/internal/channel"
)

// Every message the bot sends is a card (JSON 2.0): it shows Markdown, carries buttons, and can
// be changed after it is sent (update_multi), as progress and approvals are.

// card is m as a card's JSON.
func card(m channel.Out, place channel.Place) string {
	elements := []any{}
	if t := strings.TrimSpace(m.Text); t != "" {
		if m.Muted && m.Title == "" {
			t = "<font color='grey'>" + t + "</font>"
		}
		elements = append(elements, map[string]any{"tag": "markdown", "content": t})
	}
	if len(m.Buttons) > 0 {
		var cols []any
		for _, b := range m.Buttons {
			kind := "default"
			switch b.Style {
			case channel.Primary:
				kind = "primary_filled"
			case channel.Danger:
				kind = "danger"
			}
			cols = append(cols, map[string]any{
				"tag": "button", "type": kind, "width": "default",
				"text":      map[string]any{"tag": "plain_text", "content": b.Label},
				"behaviors": []any{map[string]any{"type": "callback", "value": buttonValue{Token: b.Token, Place: place.ID, DM: place.Kind == channel.DM}}},
			})
		}
		elements = append(elements, map[string]any{"tag": "column_set", "flex_mode": "flow", "horizontal_spacing": "small",
			"columns": columns(cols)})
	}
	c := map[string]any{
		"schema": "2.0",
		"config": map[string]any{"update_multi": true, "width_mode": "fill"},
		"body":   map[string]any{"elements": elements},
	}
	if m.Title != "" {
		c["header"] = map[string]any{"title": map[string]any{"tag": "plain_text", "content": m.Title}, "template": template(m)}
	}
	b, _ := json.Marshal(c)
	return string(b)
}

// columns puts each button in a column of its own, so that they sit side by side.
func columns(buttons []any) []any {
	out := make([]any, len(buttons))
	for i, b := range buttons {
		out[i] = map[string]any{"tag": "column", "width": "auto", "elements": []any{b}}
	}
	return out
}

// template is the header's color.
func template(m channel.Out) string {
	switch {
	case m.Muted:
		return "grey"
	case m.Kind == channel.Approval:
		return "orange"
	case m.Kind == channel.Progress:
		return "blue"
	}
	return "default"
}

// splitText cuts Markdown into pieces of at most limit bytes: between paragraphs, then lines,
// then characters, keeping a code block's fence on each piece of it.
func splitText(md string, limit int) []string {
	if len(md) <= limit {
		return []string{md}
	}
	var out []string
	var cur strings.Builder
	fence := "" // the fence of the code block open at the end of cur
	flush := func() {
		s := cur.String()
		if fence != "" {
			s += "\n```"
		}
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
		cur.Reset()
		if fence != "" {
			cur.WriteString(fence + "\n")
		}
	}
	for _, line := range strings.SplitAfter(md, "\n") {
		for len(line) > limit-16 {
			cut := limit - 16
			for cut > 0 && !utf8Start(line[cut]) {
				cut--
			}
			if cur.Len() > 0 {
				flush()
			}
			cur.WriteString(line[:cut])
			flush()
			line = line[cut:]
		}
		if cur.Len()+len(line)+8 > limit {
			flush()
		}
		cur.WriteString(line)
		if t := strings.TrimSpace(line); strings.HasPrefix(t, "```") {
			if fence == "" {
				fence = t
			} else {
				fence = ""
			}
		}
	}
	fence = ""
	flush()
	return out
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

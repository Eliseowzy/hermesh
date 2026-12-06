package acp

import (
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

var (
	acpTaskNotifBlockRE    = regexp.MustCompile(`(?s)<task-notification>(.*?)</task-notification>`)
	acpSummaryExitCodeRE   = regexp.MustCompile(`(?i)\bexit code\s+(-?\d+)\b`)
	acpClaudeBgAckRE       = regexp.MustCompile(`(?i)(?:Command running in background with ID:|moved to(?: the)? background[^()\n]*\(ID:|Workflow launched in background\.\s*Task ID:)\s*([A-Za-z0-9_-]+)`)
	acpClaudePSTaskRE      = regexp.MustCompile(`(?i)(?:running in the background|moved to the background)\s*\(task\s+([A-Za-z0-9_-]+)\)`)
	acpClaudeAgentAckIDRE  = regexp.MustCompile(`(?m)^agentId:\s*([A-Za-z0-9_-]+)`)
	acpClaudeOutFileRE     = regexp.MustCompile(`(?i)Output is being written to:\s*([^\r\n]+)`)
	acpClaudeAgentOutRE    = regexp.MustCompile(`(?m)^output_file:\s*(\S+)`)
	acpGenericStoppedOutRE = regexp.MustCompile(`(?i)(?:Successfully\s+)?(?:stopped|killed|terminated)\s+(?:task|shell|job)[:\s]+"?([A-Za-z0-9_./:-]+)"?`)
)

func cleanACPTaskLogPath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if idx := strings.Index(p, " You will be notified"); idx >= 0 {
		p = strings.TrimSpace(p[:idx])
	}
	p = strings.TrimRight(p, ".")
	if p == "" || !filepath.IsAbs(p) {
		return ""
	}
	clean := filepath.Clean(p)
	if st, err := os.Lstat(clean); err == nil && !st.Mode().IsRegular() {
		return ""
	}
	return clean
}

func extractClaudeStyleAsyncAck(outText string) (isAsync bool, taskID string, logPath string, cleanedOut string) {
	trimmed := strings.TrimSpace(outText)
	if trimmed == "" {
		return false, "", "", outText
	}
	if strings.HasPrefix(trimmed, "{") {
		var j struct {
			Status           string `json:"status"`
			IsAsync          bool   `json:"isAsync"`
			BackgroundTaskID string `json:"backgroundTaskId"`
			TaskID           string `json:"taskId"`
			TaskIDSnake      string `json:"task_id"`
			BashID           string `json:"bash_id"`
			AgentID          string `json:"agentId"`
			OutputFile       string `json:"outputFile"`
			OutputFileSnake  string `json:"output_file"`
		}
		if json.Unmarshal([]byte(trimmed), &j) == nil {
			if j.Status == "async_launched" || j.IsAsync || j.BackgroundTaskID != "" {
				id := strings.TrimSpace(cmp.Or(j.BackgroundTaskID, j.TaskID, j.TaskIDSnake, j.BashID, j.AgentID))
				lp := cleanACPTaskLogPath(cmp.Or(j.OutputFile, j.OutputFileSnake))
				return true, id, lp, ""
			}
		}
	}
	if m := acpClaudeOutFileRE.FindStringSubmatch(trimmed); len(m) >= 2 {
		logPath = cleanACPTaskLogPath(m[1])
	} else if m := acpClaudeAgentOutRE.FindStringSubmatch(trimmed); len(m) >= 2 {
		logPath = cleanACPTaskLogPath(m[1])
	}
	if m := acpClaudeBgAckRE.FindStringSubmatch(trimmed); len(m) >= 2 {
		return true, strings.TrimSpace(m[1]), logPath, stripClaudeAsyncAckText(outText)
	}
	if m := acpClaudePSTaskRE.FindStringSubmatch(trimmed); len(m) >= 2 {
		return true, strings.TrimSpace(m[1]), logPath, stripClaudeAsyncAckText(outText)
	}
	if strings.Contains(trimmed, "Async agent launched") || strings.Contains(trimmed, "async_launched") {
		if m := acpClaudeAgentAckIDRE.FindStringSubmatch(trimmed); len(m) >= 2 {
			return true, strings.TrimSpace(m[1]), logPath, ""
		}
		return true, "", logPath, ""
	}
	return false, "", "", outText
}

func stripClaudeAsyncAckText(out string) string {
	var kept []string
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		lower := strings.ToLower(t)
		if strings.HasPrefix(lower, "command running in background with id:") ||
			strings.Contains(lower, "moved to background") ||
			strings.Contains(lower, "moved to the background") ||
			strings.Contains(lower, "running in the background (task ") ||
			strings.HasPrefix(lower, "workflow launched in background.") ||
			strings.HasPrefix(lower, "output is being written to:") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

func extractMetaTerminalInfo(meta json.RawMessage) (termData string, exitCode *int32) {
	if len(meta) == 0 {
		return "", nil
	}
	var m struct {
		TerminalOutput *struct {
			Data string `json:"data"`
		} `json:"terminal_output"`
		TerminalExit *struct {
			ExitCode *int32 `json:"exit_code"`
			ExitAlt  *int32 `json:"exitCode"`
		} `json:"terminal_exit"`
	}
	if json.Unmarshal(meta, &m) != nil {
		return "", nil
	}
	if m.TerminalOutput != nil {
		termData = m.TerminalOutput.Data
	}
	if m.TerminalExit != nil {
		if m.TerminalExit.ExitCode != nil {
			exitCode = m.TerminalExit.ExitCode
		} else if m.TerminalExit.ExitAlt != nil {
			exitCode = m.TerminalExit.ExitAlt
		}
	}
	return termData, exitCode
}

func extractACPXMLTag(block, tag string) string {
	openTag := "<" + tag + ">"
	closeTag := "</" + tag + ">"
	i := strings.Index(block, openTag)
	if i < 0 {
		return ""
	}
	rest := block[i+len(openTag):]
	j := strings.Index(rest, closeTag)
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:j])
}

func mapACPTaskNotificationStatus(status, summary string) (sessionv1.BackgroundTaskStatus, int32, bool) {
	var parsedCode *int32
	if m := acpSummaryExitCodeRE.FindStringSubmatch(summary); len(m) >= 2 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			c := int32(n)
			parsedCode = &c
		}
	}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "succeeded", "done":
		code := int32(0)
		if parsedCode != nil {
			code = *parsedCode
		}
		if code != 0 {
			return sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED, code, true
		}
		return sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED, 0, true
	case "failed", "errored", "error":
		code := int32(1)
		if parsedCode != nil && *parsedCode != 0 {
			code = *parsedCode
		}
		return sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED, code, true
	case "killed", "stopped", "cancelled", "canceled", "interrupted":
		code := int32(130)
		if parsedCode != nil {
			code = *parsedCode
		}
		return sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_STOPPED, code, true
	default:
		return 0, 0, false
	}
}

func parseACPPolledTaskStatus(outText string) (sessionv1.BackgroundTaskStatus, int32, string, bool) {
	trimmed := strings.TrimSpace(outText)
	if trimmed == "" {
		return 0, 0, "", false
	}
	if stTag := extractACPXMLTag(trimmed, "status"); stTag != "" {
		if st, code, ok := mapACPTaskNotificationStatus(stTag, trimmed); ok {
			out := cmp.Or(extractACPXMLTag(trimmed, "output"), extractACPXMLTag(trimmed, "stdout"), trimmed)
			return st, code, out, true
		}
	}
	if strings.HasPrefix(trimmed, "{") {
		var j struct {
			Status   string `json:"status"`
			ExitCode *int32 `json:"exitCode"`
			ExitAlt  *int32 `json:"exit_code"`
			Output   string `json:"output"`
			Stdout   string `json:"stdout"`
		}
		if json.Unmarshal([]byte(trimmed), &j) == nil && j.Status != "" {
			if st, code, ok := mapACPTaskNotificationStatus(j.Status, trimmed); ok {
				if j.ExitCode != nil {
					code = *j.ExitCode
				} else if j.ExitAlt != nil {
					code = *j.ExitAlt
				}
				return st, code, cmp.Or(j.Output, j.Stdout, trimmed), true
			}
		}
	}
	if m := agyExitCodeRE.FindStringSubmatch(trimmed); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			code := int32(n)
			st := sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_COMPLETED
			if code != 0 {
				st = sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED
			}
			return st, code, stripAntigravityAsyncWrapper(trimmed), true
		}
	}
	return 0, 0, "", false
}

func (s *session) transcriptFlavorKeyLocked() string {
	for _, cand := range []string{
		s.spec.Instance.GetAcpFlavor(),
		s.spec.Instance.GetInstanceId(),
	} {
		cand = strings.ToLower(strings.TrimSpace(cand))
		if _, ok := transcriptHomes[cand]; ok {
			return cand
		}
	}
	if s.prov != nil {
		if name := strings.ToLower(strings.TrimSpace(s.prov.Name())); transcriptHomes[name] != "" {
			return name
		}
	}
	base := strings.ToLower(filepath.Base(s.bin))
	switch {
	case strings.Contains(base, "qoder-cn"):
		return "qoder-cn"
	case strings.Contains(base, "qoder"):
		return "qoder"
	}
	return ""
}

func (s *session) transcriptConfigDirLocked() string {
	allArgs := append([]string(nil), s.args...)
	if s.spec.Instance != nil {
		allArgs = append(allArgs, s.spec.Instance.GetLaunchArgs()...)
	}
	flavor := s.transcriptFlavorKeyLocked()
	for i, a := range allArgs {
		if a == "--config-dir" && i+1 < len(allArgs) && strings.TrimSpace(allArgs[i+1]) != "" {
			return strings.TrimSpace(allArgs[i+1])
		}
		if dir, ok := strings.CutPrefix(a, "--config-dir="); ok && strings.TrimSpace(dir) != "" {
			return strings.TrimSpace(dir)
		}
	}
	if flavor == "" {
		return ""
	}
	if envDir := strings.TrimSpace(cmp.Or(runtime.EnvValue(s.env, "QODER_CONFIG_DIR"), runtime.EnvValue(s.env, "CLAUDE_CONFIG_DIR"))); envDir != "" {
		return envDir
	}
	homeSubdir := transcriptHomes[flavor]
	if homeSubdir == "" {
		return ""
	}
	home := strings.TrimSpace(cmp.Or(runtime.EnvValue(s.env, "HOME"), runtime.EnvValue(s.env, "USERPROFILE")))
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, homeSubdir)
}

func (s *session) canWatchTranscriptTasksLocked() bool {
	if s.transcriptPath != "" {
		return true
	}
	return strings.TrimSpace(s.sessionID) != "" && s.transcriptConfigDirLocked() != ""
}

func (s *session) initTranscriptSession(resumed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.transcriptFromResume = resumed
	p := s.resolveTranscriptPathLocked()
	if p != "" && resumed {
		if st, err := os.Stat(p); err == nil {
			s.transcriptOffset = st.Size()
		}
		s.transcriptInitDone = true
	}
}

func (s *session) resolveTranscriptPathLocked() string {
	if s.transcriptPath != "" {
		return s.transcriptPath
	}
	// Derive <configDir>/projects/<slug>/<sid>.jsonl directly if any background
	// task's .output path lives under .../projects/<slug>/<sid>/tasks/<id>.output
	// (covers custom Claude-engine ACP forks even without transcriptHomes entries).
	for _, bg := range s.bgTasks {
		if bg == nil || bg.logPath == "" {
			continue
		}
		tasksDir := filepath.Dir(bg.logPath)
		if filepath.Base(tasksDir) == "tasks" {
			sessDir := filepath.Dir(tasksDir)
			if filepath.Base(filepath.Dir(sessDir)) == "projects" {
				cand := sessDir + ".jsonl"
				if st, err := os.Stat(cand); err == nil && st.Mode().IsRegular() {
					s.transcriptPath = cand
					if !s.transcriptInitDone {
						if s.transcriptFromResume {
							s.transcriptOffset = st.Size()
						}
						s.transcriptInitDone = true
					}
					return s.transcriptPath
				}
			}
		}
	}
	sid := strings.TrimSpace(s.sessionID)
	if sid == "" {
		return ""
	}
	cfgDir := s.transcriptConfigDirLocked()
	if cfgDir == "" {
		return ""
	}
	matches, _ := filepath.Glob(filepath.Join(cfgDir, "projects", "*", sid+".jsonl"))
	if len(matches) == 0 {
		return ""
	}
	s.transcriptPath = matches[0]
	if !s.transcriptInitDone {
		if s.transcriptFromResume {
			if st, err := os.Stat(s.transcriptPath); err == nil {
				s.transcriptOffset = st.Size()
			}
		} else {
			s.transcriptOffset = 0
		}
		s.transcriptInitDone = true
	}
	return s.transcriptPath
}

type transcriptTaskEvent struct {
	taskID      string
	toolUseID   string
	outputFile  string
	status      sessionv1.BackgroundTaskStatus
	exitCode    int32
	isTerminal  bool
	summary     string
	eventText   string
	resultText  string
	completedAt time.Time
}

func parseTranscriptTimestamp(ts string, endEpoch int64) time.Time {
	if endEpoch > 0 {
		if endEpoch > 1e11 {
			return time.UnixMilli(endEpoch)
		}
		return time.Unix(endEpoch, 0)
	}
	ts = strings.TrimSpace(ts)
	if ts == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, ts); err == nil {
		return t
	}
	return time.Time{}
}

func extractTranscriptNotifsFromXML(text string, lineTime time.Time) []transcriptTaskEvent {
	matches := acpTaskNotifBlockRE.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	var out []transcriptTaskEvent
	for _, m := range matches {
		body := m[1]
		taskID := extractACPXMLTag(body, "task-id")
		toolUseID := extractACPXMLTag(body, "tool-use-id")
		outFile := cleanACPTaskLogPath(extractACPXMLTag(body, "output-file"))
		statusStr := extractACPXMLTag(body, "status")
		summary := extractACPXMLTag(body, "summary")
		eventText := extractACPXMLTag(body, "event")
		resultText := extractACPXMLTag(body, "result")
		if taskID == "" && toolUseID == "" && outFile == "" {
			continue
		}
		st, exitCode, isTerm := mapACPTaskNotificationStatus(statusStr, summary)
		out = append(out, transcriptTaskEvent{
			taskID:      taskID,
			toolUseID:   toolUseID,
			outputFile:  outFile,
			status:      st,
			exitCode:    exitCode,
			isTerminal:  isTerm,
			summary:     summary,
			eventText:   eventText,
			resultText:  resultText,
			completedAt: lineTime,
		})
	}
	return out
}

func parseTranscriptTaskLine(line []byte) []transcriptTaskEvent {
	if !bytes.Contains(line, []byte("task-notification")) &&
		!bytes.Contains(line, []byte("task_notification")) &&
		!bytes.Contains(line, []byte("task_updated")) {
		return nil
	}
	var rec struct {
		Type       string          `json:"type"`
		Subtype    string          `json:"subtype"`
		Operation  string          `json:"operation"`
		Timestamp  string          `json:"timestamp"`
		TaskID     string          `json:"task_id"`
		ToolUseID  string          `json:"tool_use_id"`
		Status     string          `json:"status"`
		Summary    string          `json:"summary"`
		OutputFile string          `json:"output_file"`
		Content    json.RawMessage `json:"content"`
		Attachment *struct {
			Type   string `json:"type"`
			Prompt string `json:"prompt"`
		} `json:"attachment"`
		Message *struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Patch *struct {
			Status  string `json:"status"`
			Error   string `json:"error"`
			EndTime int64  `json:"end_time"`
		} `json:"patch"`
	}
	if json.Unmarshal(line, &rec) != nil {
		return nil
	}
	lineTime := parseTranscriptTimestamp(rec.Timestamp, 0)

	switch rec.Type {
	case "attachment":
		if rec.Attachment != nil && strings.Contains(rec.Attachment.Prompt, "<task-notification>") {
			return extractTranscriptNotifsFromXML(rec.Attachment.Prompt, lineTime)
		}
	case "queue-operation":
		if rec.Operation == "enqueue" || rec.Operation == "" {
			var s string
			if json.Unmarshal(rec.Content, &s) == nil && strings.Contains(s, "<task-notification>") {
				return extractTranscriptNotifsFromXML(s, lineTime)
			}
		}
	case "user":
		if rec.Message != nil && len(rec.Message.Content) > 0 {
			var s string
			if json.Unmarshal(rec.Message.Content, &s) == nil {
				if strings.Contains(s, "<task-notification>") {
					return extractTranscriptNotifsFromXML(s, lineTime)
				}
			} else {
				var blocks []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				}
				if json.Unmarshal(rec.Message.Content, &blocks) == nil {
					var all []transcriptTaskEvent
					for _, b := range blocks {
						if b.Type == "text" && strings.Contains(b.Text, "<task-notification>") {
							all = append(all, extractTranscriptNotifsFromXML(b.Text, lineTime)...)
						}
					}
					return all
				}
			}
		}
	case "system":
		switch rec.Subtype {
		case "task_notification":
			st, code, isTerm := mapACPTaskNotificationStatus(rec.Status, rec.Summary)
			if !isTerm || (rec.TaskID == "" && rec.ToolUseID == "") {
				return nil
			}
			return []transcriptTaskEvent{{
				taskID:      strings.TrimSpace(rec.TaskID),
				toolUseID:   strings.TrimSpace(rec.ToolUseID),
				outputFile:  cleanACPTaskLogPath(rec.OutputFile),
				status:      st,
				exitCode:    code,
				isTerminal:  true,
				summary:     strings.TrimSpace(rec.Summary),
				completedAt: lineTime,
			}}
		case "task_updated":
			if rec.Patch == nil || strings.TrimSpace(rec.TaskID) == "" {
				return nil
			}
			st, code, isTerm := mapACPTaskNotificationStatus(rec.Patch.Status, rec.Patch.Error)
			if !isTerm {
				return nil
			}
			return []transcriptTaskEvent{{
				taskID:      strings.TrimSpace(rec.TaskID),
				toolUseID:   strings.TrimSpace(rec.ToolUseID),
				status:      st,
				exitCode:    code,
				isTerminal:  true,
				summary:     strings.TrimSpace(rec.Patch.Error),
				completedAt: parseTranscriptTimestamp(rec.Timestamp, rec.Patch.EndTime),
			}}
		}
	}
	return nil
}

func (s *session) matchTranscriptBgTaskLocked(ev transcriptTaskEvent) *acpBgTask {
	if ev.toolUseID != "" {
		if bg := s.bgTasks[ev.toolUseID]; bg != nil && bg.running {
			return bg
		}
		for _, cand := range s.bgTasks {
			if cand != nil && cand.running && cand.itemID == ev.toolUseID {
				return cand
			}
		}
	}
	if ev.taskID != "" {
		if bg := s.bgTasks[ev.taskID]; bg != nil && bg.running {
			return bg
		}
		for _, cand := range s.bgTasks {
			if cand != nil && cand.running && cand.agentID == ev.taskID {
				return cand
			}
		}
	}
	if ev.outputFile != "" {
		for _, cand := range s.bgTasks {
			if cand != nil && cand.running && cand.logPath != "" && cand.logPath == ev.outputFile {
				return cand
			}
		}
	}
	if ev.taskID != "" {
		var unbound []*acpBgTask
		for _, cand := range s.bgTasks {
			if cand != nil && cand.running && cand.asyncLaunch && cand.agentID == "" {
				unbound = append(unbound, cand)
			}
		}
		if len(unbound) == 1 {
			unbound[0].agentID = ev.taskID
			return unbound[0]
		}
	}
	return nil
}

func isTranscriptAssistantEndTurn(line []byte) bool {
	if !bytes.Contains(line, []byte(`"end_turn"`)) {
		return false
	}
	var rec struct {
		Type    string `json:"type"`
		Message *struct {
			Role       string `json:"role"`
			StopReason string `json:"stop_reason"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &rec) != nil || rec.Type != "assistant" || rec.Message == nil {
		return false
	}
	return rec.Message.Role == "assistant" && rec.Message.StopReason == "end_turn"
}

func (s *session) syncTranscriptCompletionsLocked() []runtime.Event {
	path := s.resolveTranscriptPathLocked()
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil
	}
	size := st.Size()
	if size < s.transcriptOffset {
		s.transcriptOffset = 0
	}
	if size == s.transcriptOffset {
		return nil
	}
	if _, err := f.Seek(s.transcriptOffset, io.SeekStart); err != nil {
		return nil
	}
	chunk, err := io.ReadAll(io.LimitReader(f, size-s.transcriptOffset))
	if err != nil || len(chunk) == 0 {
		return nil
	}
	lastNL := bytes.LastIndexByte(chunk, '\n')
	if lastNL < 0 {
		return nil
	}
	complete := chunk[:lastNL+1]

	hasRunningBg := false
	for _, bg := range s.bgTasks {
		if bg != nil && bg.running {
			hasRunningBg = true
			break
		}
	}
	if !hasRunningBg {
		// Wait to advance offset if an async tool is mid-launch in s.tools so we
		// don't consume its notification before bgTasks registers it.
		for _, ts := range s.tools {
			if ts != nil && ts.asyncLaunch && (ts.status == "pending" || ts.status == "in_progress") {
				return nil
			}
		}
	}
	s.transcriptOffset += int64(len(complete))

	var out []runtime.Event
	for len(complete) > 0 {
		nl := bytes.IndexByte(complete, '\n')
		var line []byte
		if nl >= 0 {
			line = bytes.TrimSpace(complete[:nl])
			complete = complete[nl+1:]
		} else {
			line = bytes.TrimSpace(complete)
			complete = nil
		}
		if len(line) == 0 {
			continue
		}
		if !s.inPrompt && s.wakeSteps.Active() && isTranscriptAssistantEndTurn(line) {
			s.wakeSteps.NoteUsageOrEnd()
			s.rearmOutOfTurnTimerLocked()
		}
		for _, tev := range parseTranscriptTaskLine(line) {
			bg := s.matchTranscriptBgTaskLocked(tev)
			if bg == nil {
				continue
			}
			if tev.outputFile != "" && bg.logPath == "" {
				bg.logPath = tev.outputFile
			}
			if bg.logPath != "" {
				if tail, _, _, rErr := readFileTailUTF8(bg.logPath, 16384); rErr == nil && tail != "" {
					bg.output = tail
				}
			}
			if !tev.isTerminal {
				progressText := cmp.Or(tev.eventText, tev.summary)
				if bg.output == "" && progressText != "" {
					bg.output = tailUTF8(progressText, 16384)
				}
				if tst := s.tools[bg.itemID]; tst != nil && bg.output != "" {
					tst.output = bg.output
				}
				out = append(out, runtime.Event{
					Kind:                runtime.EventBackgroundTask,
					TaskID:              bg.taskID,
					ItemID:              bg.itemID,
					ToolName:            bg.title,
					Command:             bg.command,
					Output:              bg.output,
					Text:                progressText,
					BackgroundKind:      bg.kind,
					BackgroundStatus:    sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_RUNNING,
					BackgroundStopScope: bg.stopScope,
					BackgroundAwaited:   bg.awaited,
				})
				continue
			}

			bg.running = false
			if bg.output == "" {
				bg.output = tailUTF8(cmp.Or(tev.resultText, tev.summary), 16384)
			}
			if tst := s.tools[bg.itemID]; tst != nil {
				if tev.status == sessionv1.BackgroundTaskStatus_BACKGROUND_TASK_STATUS_FAILED {
					tst.status = "failed"
				} else {
					tst.status = "completed"
				}
				if bg.output != "" {
					tst.output = bg.output
				}
			}
			kept, _ := runtime.KeepOutput(bg.output)
			out = append(out,
				runtime.Event{
					Kind:                  runtime.EventBackgroundTask,
					TaskID:                bg.taskID,
					ItemID:                bg.itemID,
					ToolName:              bg.title,
					Command:               bg.command,
					Output:                bg.output,
					Text:                  tev.summary,
					ExitCode:              tev.exitCode,
					HasExitCode:           true,
					BackgroundKind:        bg.kind,
					BackgroundStatus:      tev.status,
					BackgroundStopScope:   bg.stopScope,
					BackgroundAwaited:     bg.awaited,
					BackgroundCompletedAt: tev.completedAt,
				},
				runtime.Event{
					Kind:        runtime.EventToolCompleted,
					ItemID:      bg.itemID,
					ToolName:    bg.title,
					Command:     bg.command,
					ExitCode:    tev.exitCode,
					HasExitCode: true,
					Output:      kept,
				},
			)
		}
	}
	return out
}

package runtime

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ProcExitOutcome describes the OS-observed termination of a tracked descendant.
type ProcExitOutcome struct {
	ExitedAt    time.Time
	ExitCode    int32
	HasExitCode bool
}

// TaskDescendant is a live non-sidecar descendant process of an agent Proc.
type TaskDescendant struct {
	PID     int
	PPID    int
	Start   int64
	Args    []string
	Command string
}

// TaskProcessWatchSpec configures OS process-tree monitoring for a local
// COMMAND or DAEMON background task.
type TaskProcessWatchSpec struct {
	Command       string
	PreExisting   map[int]int64
	DiscoveryWait time.Duration
	ProtocolGrace time.Duration
	IsStillActive func() bool
	OnExited      func(ProcExitOutcome)
}

func formatDescendantArgs(args []string) string {
	if len(args) == 0 {
		return ""
	}
	head := filepath.Base(args[0])
	if len(args) == 1 {
		return head
	}
	return head + " " + strings.Join(args[1:], " ")
}

// parseLinuxProcStat parses a Linux /proc/<pid>/stat record (handling comm
// names with embedded spaces or parentheses via the rightmost ')'), returning
// the process state character, ppid, start-time ticks, and utime+stime ticks.
func parseLinuxProcStat(raw []byte) (state byte, ppid int, start int64, cpuTicks uint64, ok bool) {
	s := string(raw)
	i := strings.LastIndexByte(s, ')')
	if i < 0 || i+1 >= len(s) {
		return 0, 0, 0, 0, false
	}
	f := strings.Fields(s[i+1:]) // f[0]=state(3), f[1]=ppid(4), f[11]=utime(14), f[12]=stime(15), f[19]=starttime(22)
	if len(f) < 20 || len(f[0]) == 0 {
		return 0, 0, 0, 0, false
	}
	ppidVal, pErr := strconv.Atoi(f[1])
	startVal, sErr := strconv.ParseInt(f[19], 10, 64)
	if pErr != nil || sErr != nil {
		return 0, 0, 0, 0, false
	}
	utime, uErr := strconv.ParseUint(f[11], 10, 64)
	stime, stErr := strconv.ParseUint(f[12], 10, 64)
	var cpu uint64
	if uErr == nil && stErr == nil {
		cpu = utime + stime
	}
	return f[0][0], ppidVal, startVal, cpu, true
}

// splitWindowsCmdLine splits a raw Windows command-line string into tokens
// while preserving quoted segments (such as "C:\Program Files\Python\python.exe").
func splitWindowsCmdLine(s string) []string {
	var args []string
	var cur strings.Builder
	inQuotes := false
	hasToken := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == '"':
			inQuotes = !inQuotes
			hasToken = true
		case (ch == ' ' || ch == '\t') && !inQuotes:
			if hasToken {
				args = append(args, cur.String())
				cur.Reset()
				hasToken = false
			}
		default:
			cur.WriteByte(ch)
			hasToken = true
		}
	}
	if hasToken {
		args = append(args, cur.String())
	}
	return args
}

func pollPidExitFallback(ctx context.Context, pid int, start int64) (ProcExitOutcome, bool) {
	if cur, ok := procStartOf(pid); !ok || (start > 0 && cur != start) {
		return ProcExitOutcome{ExitedAt: time.Now()}, true
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ProcExitOutcome{}, false
		case <-ticker.C:
			if cur, ok := procStartOf(pid); !ok || (start > 0 && cur != start) {
				return ProcExitOutcome{ExitedAt: time.Now()}, true
			}
		}
	}
}

// SnapshotTaskPreExisting captures the currently alive non-sidecar task
// descendants before or at task launch so WatchTaskProcess can distinguish
// newly spawned task processes from older sibling background tasks.
func (p *Proc) SnapshotTaskPreExisting() map[int]int64 {
	live := p.LiveTaskDescendants()
	if len(live) == 0 {
		return nil
	}
	out := make(map[int]int64, len(live))
	for _, d := range live {
		out[d.PID] = d.Start
	}
	return out
}

// HasLiveTaskMatching reports whether p currently has any live non-sidecar
// descendant matching cmd (or any live task descendant when cmd is empty).
func (p *Proc) HasLiveTaskMatching(cmd string) bool {
	if p == nil {
		return false
	}
	live := p.LiveTaskDescendants()
	if len(live) == 0 {
		return false
	}
	if strings.TrimSpace(cmd) == "" {
		return true
	}
	for _, d := range live {
		if matchesTaskCommand(cmd, d) {
			return true
		}
	}
	return false
}

func (p *Proc) isTaskPIDClaimed(pid int, start int64) bool {
	p.claimedMu.Lock()
	defer p.claimedMu.Unlock()
	if len(p.claimed) == 0 {
		return false
	}
	st, ok := p.claimed[pid]
	return ok && st == start
}

func (p *Proc) claimTaskPIDs(bound map[int]int64) {
	if len(bound) == 0 {
		return
	}
	p.claimedMu.Lock()
	if p.claimed == nil {
		p.claimed = make(map[int]int64, len(bound))
	}
	for pid, st := range bound {
		p.claimed[pid] = st
	}
	p.claimedMu.Unlock()
}

func (p *Proc) releaseTaskPIDs(bound map[int]int64) {
	if len(bound) == 0 {
		return
	}
	p.claimedMu.Lock()
	for pid, st := range bound {
		if cur, ok := p.claimed[pid]; ok && cur == st {
			delete(p.claimed, pid)
		}
	}
	p.claimedMu.Unlock()
}

func cmdBaseToken(raw string) string {
	s := strings.Trim(raw, `"'`+"`"+`();&|`)
	if s == "" {
		return ""
	}
	lastSlash := strings.LastIndexByte(s, '/')
	lastBack := strings.LastIndexByte(s, '\\')
	if sep := max(lastSlash, lastBack); sep >= 0 {
		s = s[sep+1:]
	}
	s = strings.ToLower(s)
	for _, ext := range []string{".exe", ".cmd", ".bat", ".ps1"} {
		if strings.HasSuffix(s, ext) && len(s) > len(ext) {
			s = s[:len(s)-len(ext)]
			break
		}
	}
	return s
}

func normalizeCmdToken(base string) string {
	if strings.HasPrefix(base, "python2") || strings.HasPrefix(base, "python3") {
		return "python"
	}
	return base
}

func descHasToken(d TaskDescendant, want string) bool {
	if want == "" {
		return false
	}
	wantNorm := normalizeCmdToken(want)
	checkWord := func(w string) bool {
		b := cmdBaseToken(w)
		if b == "" {
			return false
		}
		return b == want || normalizeCmdToken(b) == wantNorm
	}
	for _, arg := range d.Args {
		low := strings.ToLower(strings.TrimSpace(arg))
		if low == "" {
			continue
		}
		if low == want || checkWord(low) {
			return true
		}
		if strings.ContainsAny(low, " \t;'\"&|()") {
			for _, sub := range strings.Fields(low) {
				if checkWord(sub) {
					return true
				}
			}
		}
	}
	if d.Command != "" {
		for _, sub := range strings.Fields(strings.ToLower(d.Command)) {
			if checkWord(sub) {
				return true
			}
		}
	}
	return false
}

func extractTaskSigTokens(taskCmd string) []string {
	fields := strings.Fields(taskCmd)
	hasCompoundSep := strings.Contains(taskCmd, "&&") || strings.Contains(taskCmd, ";")
	var sigTokens []string
	skipUntilSep := false
	skipNext := false
	for _, raw := range fields {
		if skipNext {
			skipNext = false
			continue
		}
		if skipUntilSep {
			if raw == "&&" || raw == ";" || raw == "||" || strings.HasSuffix(raw, ";") {
				skipUntilSep = false
			}
			continue
		}
		trimmed := strings.Trim(raw, `"'`+"`"+`()`)
		if trimmed == "" {
			continue
		}
		// Stop collecting target arguments once redirection, piping, or backgrounding begins.
		if trimmed == "|" || trimmed == "||" || trimmed == "&" || trimmed == "&&" ||
			strings.HasPrefix(trimmed, ">") || strings.HasPrefix(trimmed, "<") ||
			strings.HasPrefix(trimmed, "1>") || strings.HasPrefix(trimmed, "2>") || strings.HasPrefix(trimmed, "&>") {
			if len(sigTokens) > 0 {
				break
			}
			continue
		}
		trimmed = strings.TrimRight(trimmed, ";&|")
		if trimmed == "" || strings.Contains(trimmed, "=") || strings.ContainsAny(trimmed, "*?") {
			continue
		}
		lowFlag := strings.ToLower(trimmed)
		if lowFlag == "-executionpolicy" || lowFlag == "-n" || lowFlag == "-k" {
			skipNext = true
			continue
		}
		if strings.HasPrefix(lowFlag, "-") || lowFlag == "/c" || lowFlag == "/k" {
			continue
		}
		base := cmdBaseToken(trimmed)
		if base == "" {
			continue
		}
		if len(sigTokens) == 0 && hasCompoundSep {
			switch base {
			case "cd", "pushd", "popd", "export", "unset", "set", "source", ".", "ulimit", "umask", "chcp", "true":
				if strings.HasSuffix(raw, ";") {
					continue
				}
				skipUntilSep = true
				continue
			}
		}
		switch base {
		case "sh", "bash", "zsh", "dash", "ksh", "fish", "cmd", "powershell", "pwsh", "env", "nohup", "nice", "time", "stdbuf", "setsid":
			continue
		}
		sigTokens = append(sigTokens, base)
		if len(sigTokens) >= 2 {
			break
		}
	}
	return sigTokens
}

func containsWholeCmd(haystack, needle string) bool {
	if haystack == "" || needle == "" {
		return false
	}
	for off := 0; off <= len(haystack)-len(needle); {
		idx := strings.Index(haystack[off:], needle)
		if idx < 0 {
			return false
		}
		pos := off + idx
		end := pos + len(needle)
		leftOK := pos == 0 || strings.ContainsRune(" \t/\\\"'`(", rune(haystack[pos-1]))
		rightOK := end == len(haystack) || strings.ContainsRune(" \t\"'`);&|", rune(haystack[end]))
		if leftOK && rightOK {
			return true
		}
		off = pos + 1
	}
	return false
}

func matchesTaskCommand(taskCmd string, d TaskDescendant) bool {
	taskCmd = strings.ToLower(strings.TrimSpace(taskCmd))
	if taskCmd == "" {
		return false
	}
	fullArgs := strings.ToLower(strings.Join(d.Args, " "))
	descCmd := strings.ToLower(d.Command)
	if containsWholeCmd(fullArgs, taskCmd) || containsWholeCmd(descCmd, taskCmd) {
		return true
	}
	sigTokens := extractTaskSigTokens(taskCmd)
	if len(sigTokens) == 0 {
		return false
	}
	for _, tok := range sigTokens {
		if !descHasToken(d, tok) {
			return false
		}
	}
	return true
}

// WatchTaskProcess binds a COMMAND or DAEMON background task to its OS child
// process subtree under p and invokes spec.OnExited with the exact OS exit
// timestamp if the subtree exits and the provider protocol has not settled the
// task within ProtocolGrace. If no matching OS descendant is ever observed
// (e.g. a mocked or remote virtual task), WatchTaskProcess exits quietly.
func (p *Proc) WatchTaskProcess(ctx context.Context, spec TaskProcessWatchSpec) {
	if p == nil || p.tree == nil || spec.OnExited == nil {
		return
	}
	discoveryWait := spec.DiscoveryWait
	if discoveryWait <= 0 {
		discoveryWait = 600 * time.Millisecond
	}
	protocolGrace := spec.ProtocolGrace
	if protocolGrace <= 0 {
		protocolGrace = 400 * time.Millisecond
	}
	stillActive := func() bool {
		if spec.IsStillActive != nil && !spec.IsStillActive() {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-p.done:
			return false
		default:
			return true
		}
	}

	go func() {
		bound := map[int]int64{} // pid -> start
		defer func() {
			p.releaseTaskPIDs(bound)
		}()

		absorbSubtree := func(live []TaskDescendant, allowPreExisting bool) {
			byPID := make(map[int]TaskDescendant, len(live))
			for _, d := range live {
				byPID[d.PID] = d
			}
			// 1. Seed initial bound processes if empty (preferring fresh unclaimed processes):
			if len(bound) == 0 {
				var fresh []TaskDescendant
				for _, d := range live {
					if p.isTaskPIDClaimed(d.PID, d.Start) {
						continue
					}
					if prevSt, existed := spec.PreExisting[d.PID]; existed && prevSt == d.Start {
						continue
					}
					fresh = append(fresh, d)
				}
				for _, d := range fresh {
					if matchesTaskCommand(spec.Command, d) {
						bound[d.PID] = d.Start
					}
				}
				if len(bound) == 0 && strings.TrimSpace(spec.Command) == "" && len(fresh) > 0 {
					for _, d := range fresh {
						bound[d.PID] = d.Start
					}
				}
				// Only inspect unclaimed pre-existing processes after giving freshly-forked
				// children time to execve (handles providers that spawn right before emitting tool_call).
				if len(bound) == 0 && allowPreExisting && strings.TrimSpace(spec.Command) != "" {
					for _, d := range live {
						if p.isTaskPIDClaimed(d.PID, d.Start) {
							continue
						}
						if matchesTaskCommand(spec.Command, d) {
							bound[d.PID] = d.Start
						}
					}
				}
			}
			// 2. Transitively include any live children/ancestors connected to bound PIDs:
			if len(bound) > 0 {
				changed := true
				for changed {
					changed = false
					for _, d := range live {
						if _, ok := bound[d.PID]; ok {
							if parent, pOK := byPID[d.PPID]; pOK {
								if _, bOK := bound[parent.PID]; !bOK && !p.isTaskPIDClaimed(parent.PID, parent.Start) {
									if prevSt, existed := spec.PreExisting[parent.PID]; !existed || prevSt != parent.Start {
										bound[parent.PID] = parent.Start
										changed = true
									}
								}
							}
							continue
						}
						if _, parentBound := bound[d.PPID]; parentBound && !p.isTaskPIDClaimed(d.PID, d.Start) {
							bound[d.PID] = d.Start
							changed = true
						}
					}
				}
				p.claimTaskPIDs(bound)
			}
		}

		// Phase A: Discover OS child process subtree within discoveryWait.
		startScan := time.Now()
		preExistingDelay := min(80*time.Millisecond, discoveryWait/3)
		deadline := startScan.Add(discoveryWait)
		for {
			if !stillActive() {
				return
			}
			now := time.Now()
			allowPre := now.Sub(startScan) >= preExistingDelay || now.After(deadline)
			absorbSubtree(p.LiveTaskDescendants(), allowPre)
			if len(bound) > 0 || now.After(deadline) {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-p.done:
				return
			case <-time.After(25 * time.Millisecond):
			}
		}
		if len(bound) == 0 {
			// Virtual / remote / ultra-short task with no observed OS process: do not guess here.
			return
		}

		// Phase B: Event-driven wait until EVERY process in the bound subtree has exited.
		var lastOutcome ProcExitOutcome
		for {
			if !stillActive() {
				return
			}
			var targetPID int
			var targetStart int64
			for pid, st := range bound {
				if cur, ok := procStartOf(pid); ok && cur == st {
					targetPID = pid
					targetStart = st
					break
				}
			}
			if targetPID == 0 {
				// Re-scan once to catch any child forked right before its parent shell exited.
				absorbSubtree(p.LiveTaskDescendants(), false)
				for pid, st := range bound {
					if cur, ok := procStartOf(pid); ok && cur == st {
						targetPID = pid
						targetStart = st
						break
					}
				}
				if targetPID == 0 {
					break
				}
			}
			out, exited := waitPidExit(ctx, targetPID, targetStart)
			if !exited {
				return
			}
			lastOutcome = out
		}
		if lastOutcome.ExitedAt.IsZero() {
			lastOutcome.ExitedAt = time.Now()
		}

		// Phase C: Give closed-loop protocols a brief window to deliver rich status/exitCode first.
		timer := time.NewTimer(protocolGrace)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-p.done:
			return
		case <-timer.C:
		}
		if !stillActive() {
			return
		}
		spec.OnExited(lastOutcome)
	}()
}

package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	stdruntime "runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// TerminalProc is a non-interactive child command running in its own process
// group / Windows job object (and Linux cgroup scope when available) with
// merged stdout/stderr and full descendant cleanup on Stop or exit.
type TerminalProc struct {
	pid      int
	env      []string
	cg       *cgroupScope
	tree     *tracked
	stopOnce sync.Once
	done     chan struct{}
	exitCode int
	err      error
}

// StartTerminal starts bin with args in dir and env, streaming merged stdout
// and stderr to out (when non-nil).
func StartTerminal(bin string, args []string, dir string, env []string, out io.Writer) (*TerminalProc, error) {
	var err error
	bin, args, err = startable(bin, args)
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	runBin, runArgs, cg := wrapCgroup(bin, args, dir, env)
	cmd := exec.Command(runBin, runArgs...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = outW
	cmd.Stderr = outW
	setGroup(cmd)
	if err := cmd.Start(); err != nil {
		outR.Close()
		outW.Close()
		return nil, err
	}
	outW.Close()
	if err := joinGroup(cmd); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		outR.Close()
		return nil, err
	}
	pid := cmd.Process.Pid
	tp := &TerminalProc{
		pid:  pid,
		env:  env,
		cg:   cg,
		tree: track(pid),
		done: make(chan struct{}),
	}
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, 8192)
		for {
			n, rErr := outR.Read(buf)
			if n > 0 && out != nil {
				_, _ = out.Write(buf[:n])
			}
			if rErr != nil {
				return
			}
		}
	}()
	go func() {
		waitErr := cmd.Wait()
		tp.tree.snapshotNow()
		_ = tp.cg.oomKilled(pid, env, true)
		_ = killGroup(pid)
		tp.cg.cleanup(pid, env)
		tp.tree.stop()
		releaseGroup(pid)
		select {
		case <-readDone:
		case <-time.After(drainGrace):
			_ = outR.Close()
			<-readDone
		}
		_ = outR.Close()
		if waitErr == nil {
			tp.exitCode = 0
		} else {
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) {
				tp.exitCode = exitErr.ExitCode()
			} else {
				tp.exitCode = -1
				tp.err = waitErr
			}
		}
		close(tp.done)
	}()
	return tp, nil
}

// Stop terminates the command, its process group, any Linux cgroup scope
// members, and any tracked descendants that entered their own process groups.
func (tp *TerminalProc) Stop() {
	if tp == nil {
		return
	}
	tp.stopOnce.Do(func() {
		tp.cg.markStopping()
		tp.tree.snapshotNow()
		_ = killGroup(tp.pid)
		tp.cg.cleanup(tp.pid, tp.env)
		tp.tree.stop()
	})
}

func (tp *TerminalProc) Done() <-chan struct{} { return tp.done }

func (tp *TerminalProc) Wait() (int, error) {
	<-tp.done
	return tp.exitCode, tp.err
}

func (tp *TerminalProc) OOMKilled() bool {
	if tp == nil || tp.cg == nil {
		return false
	}
	select {
	case <-tp.done:
		return tp.cg.oomKilled(0, tp.env, true)
	default:
		return tp.cg.oomKilled(tp.pid, tp.env, false)
	}
}

type chunkWriter func([]byte)

func (fn chunkWriter) Write(p []byte) (int, error) {
	if fn != nil {
		fn(p)
	}
	return len(p), nil
}

// RunShellStreaming executes command in the machine's shell in dir with merged
// stdout/stderr streamed to onChunk. stdin is /dev/null (non-interactive), and
// cancelling ctx terminates the whole process group / cgroup scope / descendant tree.
func RunShellStreaming(ctx context.Context, command, dir string, env []string, onChunk func([]byte)) (int, error) {
	var bin string
	var args []string
	if stdruntime.GOOS == "windows" {
		bin = "powershell.exe"
		args = []string{"-NoProfile", "-NonInteractive", "-Command", command}
	} else {
		bin = os.Getenv("SHELL")
		if bin == "" {
			bin = "/bin/sh"
		}
		args = []string{"-c", command}
	}
	var w io.Writer
	if onChunk != nil {
		w = chunkWriter(onChunk)
	}
	tp, err := StartTerminal(bin, args, dir, env, w)
	if err != nil {
		return -1, err
	}
	if ctx.Err() != nil {
		tp.Stop()
	}
	stopCancel := context.AfterFunc(ctx, tp.Stop)
	defer stopCancel()
	return tp.Wait()
}

// CappedBuffer bounds captured command output in memory to at most limit bytes
// (defaulting to and capped at KeptOutput = 1 MiB). Up to limit bytes are kept
// verbatim; beyond limit, the first half and rolling last half are retained on
// UTF-8 rune boundaries so multi-GB command output cannot exhaust daemon RAM.
type CappedBuffer struct {
	mu       sync.Mutex
	limit    int
	headCap  int
	tailCap  int
	head     []byte
	tailRing []byte
	tailPos  int
	tailLen  int
	total    uint64
}

func NewCappedBuffer(limit int) *CappedBuffer {
	if limit <= 0 || limit > KeptOutput {
		limit = KeptOutput
	}
	if limit < 64 {
		limit = 64
	}
	headCap := limit / 2
	tailCap := limit - headCap
	return &CappedBuffer{
		limit:   limit,
		headCap: headCap,
		tailCap: tailCap,
	}
}

func (b *CappedBuffer) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	origLen := len(p)
	b.total += uint64(origLen)

	// Before overflow: accumulate into head up to limit, then split into headCap + tailRing.
	if b.tailRing == nil {
		if len(b.head)+len(p) <= b.limit {
			b.head = append(b.head, p...)
			return origLen, nil
		}
		// Transition from contiguous <=limit buffer to headCap + rolling tailRing.
		combined := make([]byte, 0, min(len(b.head)+len(p), b.headCap+b.tailCap+len(p)))
		combined = append(combined, b.head...)
		combined = append(combined, p...)
		b.head = append([]byte(nil), combined[:b.headCap]...)
		b.tailRing = make([]byte, b.tailCap)
		rest := combined[b.headCap:]
		b.appendTailLocked(rest)
		return origLen, nil
	}
	b.appendTailLocked(p)
	return origLen, nil
}

func (b *CappedBuffer) appendTailLocked(p []byte) {
	if len(p) >= b.tailCap {
		copy(b.tailRing, p[len(p)-b.tailCap:])
		b.tailPos = 0
		b.tailLen = b.tailCap
		return
	}
	for _, c := range p {
		if b.tailLen < b.tailCap {
			b.tailRing[(b.tailPos+b.tailLen)%b.tailCap] = c
			b.tailLen++
		} else {
			b.tailRing[b.tailPos] = c
			b.tailPos = (b.tailPos + 1) % b.tailCap
		}
	}
}

func (b *CappedBuffer) tailBytesLocked() []byte {
	if b.tailLen == 0 {
		return nil
	}
	out := make([]byte, b.tailLen)
	first := min(b.tailLen, b.tailCap-b.tailPos)
	copy(out, b.tailRing[b.tailPos:b.tailPos+first])
	if first < b.tailLen {
		copy(out[first:], b.tailRing[:b.tailLen-first])
	}
	return out
}

func (b *CappedBuffer) Reset() {
	b.mu.Lock()
	b.head = b.head[:0]
	b.tailRing = nil
	b.tailPos = 0
	b.tailLen = 0
	b.total = 0
	b.mu.Unlock()
}

func (b *CappedBuffer) Truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.tailRing != nil
}

func (b *CappedBuffer) TotalBytes() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.total
}

// PreviewBytes returns up to maxBytes from the start of the captured output
// without copying or formatting the full buffer.
func (b *CappedBuffer) PreviewBytes(maxBytes int) []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := min(len(b.head), maxBytes)
	out := make([]byte, n)
	copy(out, b.head[:n])
	return out
}

// TailString returns up to maxBytes of valid UTF-8 from the end of the output
// without allocating the full formatted string.
func (b *CappedBuffer) TailString(maxBytes int) string {
	b.mu.Lock()
	var raw []byte
	if b.tailRing == nil {
		if len(b.head) <= maxBytes {
			raw = append([]byte(nil), b.head...)
		} else {
			raw = append([]byte(nil), b.head[len(b.head)-maxBytes:]...)
		}
	} else {
		tb := b.tailBytesLocked()
		if len(tb) >= maxBytes {
			raw = tb[len(tb)-maxBytes:]
		} else {
			needHead := min(len(b.head), maxBytes-len(tb))
			raw = make([]byte, 0, needHead+len(tb))
			raw = append(raw, b.head[len(b.head)-needHead:]...)
			raw = append(raw, tb...)
		}
	}
	b.mu.Unlock()
	s := strings.ReplaceAll(string(raw), "\x00", "")
	if len(s) <= maxBytes {
		i := 0
		for i < len(s) && !utf8.RuneStart(s[i]) {
			i++
		}
		return s[i:]
	}
	i := len(s) - maxBytes
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return s[i:]
}

func (b *CappedBuffer) String() string {
	b.mu.Lock()
	if b.tailRing == nil {
		s := strings.ReplaceAll(string(b.head), "\x00", "")
		b.mu.Unlock()
		return s
	}
	head := append([]byte(nil), b.head...)
	tail := b.tailBytesLocked()
	total := b.total
	b.mu.Unlock()

	hEnd := len(head)
	// Trim any trailing incomplete multi-byte UTF-8 sequence at the head cut.
	for back := 1; back <= 3 && back <= hEnd; back++ {
		c := head[hEnd-back]
		if c < 0x80 {
			break
		}
		if utf8.RuneStart(c) {
			if !utf8.FullRune(head[hEnd-back : hEnd]) {
				hEnd -= back
			}
			break
		}
	}
	tStart := 0
	for tStart < len(tail) && !utf8.RuneStart(tail[tStart]) {
		tStart++
	}
	headStr := strings.ReplaceAll(string(head[:hEnd]), "\x00", "")
	tailStr := strings.ReplaceAll(string(tail[tStart:]), "\x00", "")
	omitted := uint64(0)
	kept := uint64(hEnd + (len(tail) - tStart))
	if total > kept {
		omitted = total - kept
	}
	return fmt.Sprintf("%s\n… %d bytes left out …\n%s", headStr, omitted, tailStr)
}

func (b *CappedBuffer) Bytes() []byte {
	b.mu.Lock()
	if b.tailRing == nil {
		out := append([]byte(nil), b.head...)
		b.mu.Unlock()
		return out
	}
	b.mu.Unlock()
	return []byte(b.String())
}

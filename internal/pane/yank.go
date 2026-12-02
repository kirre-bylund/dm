package pane

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"dm/internal/vt"
	"dm/internal/wire"
)

// yankTailLocked returns the stream bytes the last command produced, plus the
// pane's size. The copy starts at the command start mark when the shell sends
// one, because a prompt that repaints the line on Enter puts bytes between the
// anchor and the output that are not output. Without a mark it starts after the
// echoed command line: either the text dm wrote, or the line end the pty
// echoes at the anchor. The end is the command end mark, or the prompt that
// follows, so the trailing prompt is not copied. ok is false when no Enter has
// been recorded. The caller holds p.mu and owns the returned copy.
func (p *paneProc) yankTailLocked() (tail []byte, cols, h int, ok bool) {
	cols, h = p.vt.Grid().Size()
	if !p.anchorSet || p.ring.Len() == 0 {
		return nil, cols, h, false
	}
	ringStart := p.produced - int64(p.ring.Len())
	head, marked := p.anchor, false
	if start, has := p.vt.CommandStart(); has && start >= p.anchor {
		head, marked = start, true
	}
	tailEnd := p.produced
	ended := false
	if end, has := p.vt.CommandEnd(); has && end >= head {
		tailEnd, ended = end, true
	}
	from, to := int(head-ringStart), int(tailEnd-ringStart)
	if from < 0 {
		// The ring dropped the anchor's bytes. Start at the oldest row held.
		from = 0
	}
	if to > p.ring.Len() {
		to = p.ring.Len()
	}
	if from > to {
		from = to
	}
	if !marked {
		// Drop the echo of the command dm wrote, then the line end after it.
		if n := len(p.echo); n > 0 && to-from >= n && bytes.Equal(p.ring.slice(from, from+n), p.echo) {
			from += n
		}
		// The pty normally echoes an Enter as "\r\n" at the anchor, so the copy
		// starts after it. A pane whose Enter is not echoed puts its first
		// output row right at the anchor; skipping a newline that has text
		// before it would drop that row.
		if nl := p.ring.indexByte('\n', from); nl >= 0 && nl < to && onlyLineEnds(p.ring, from, nl) {
			from = nl + 1
		}
	}
	if !ended {
		if prompt, has := p.vt.PromptStart(); has {
			if cut := int(prompt - ringStart); cut >= from && cut <= to {
				to = cut
			}
		}
	}
	return p.ring.slice(from, to), cols, h, true
}

// onlyLineEnds reports whether ring[from:to] holds only CR and LF, the bytes a
// pty echoes for an Enter.
func onlyLineEnds(r *scrollRing, from, to int) bool {
	for i := from; i < to; i++ {
		if c := r.at(i); c != '\r' && c != '\n' {
			return false
		}
	}
	return true
}

// yankRows turns a yank tail into the row space the client places. lines holds
// every replayed row, start is the first row with content, and rows is the
// total. The client slices lines at start and drops trailing blank rows, so
// leading blank rows after the prompt are not copied.
func yankRows(tail []byte, cols, h int) (lines []string, start, rows int) {
	all := vt.ReplayRows(tail, cols, h, 0)
	rows = len(all)
	start = 0
	for start < rows && vt.BlankRow(all[start]) {
		start++
	}
	lines = make([]string, rows)
	for y := range all {
		lines[y] = vt.PlainRow(all[y])
	}
	return lines, start, rows
}

// childrenAt samples a pid's foreground children through the pane's sampler:
// the test's stand-in when one is set, else the real /proc read.
func (p *paneProc) childrenAt(pid int) []int {
	if p.children != nil {
		return p.children(pid)
	}
	return shellChildren(pid)
}

// shellPID is the pane shell's pid, or 0 when the pane has no command.
func (p *paneProc) shellPID() int {
	_, cmd := p.shellProc()
	if cmd == nil || cmd.Process == nil {
		return 0
	}
	return cmd.Process.Pid
}

// shellChildren reads the shell's direct child pids from /proc, the file
// watchShell's shell runs by.
func shellChildren(pid int) []int {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/task/%d/children", pid, pid))
	if err != nil {
		return nil
	}
	var kids []int
	for _, f := range strings.Fields(string(b)) {
		if n, err := strconv.Atoi(f); err == nil {
			kids = append(kids, n)
		}
	}
	return kids
}

// waitReply is a wait's final frame: the exit code when one was observed and
// the reason the wait ended.
func waitReply(id int, exit *int, reason string) wire.Msg {
	return wire.Msg{Type: "resp", ID: id, OK: true, Exit: exit, WaitReason: reason}
}

// waitEndLocked ends the pane's wait when it is finished: the shell died, or
// a command end mark at or after the wait's start anchor arrived. The caller
// holds p.mu. ok is false while the wait keeps running; otherwise the wait is
// cleared and the returned reply goes to the waiting connection.
func (p *paneProc) waitEndLocked() (sc *subConn, reply wire.Msg, ok bool) {
	w := p.waiter
	if w == nil {
		return nil, wire.Msg{}, false
	}
	if p.dead {
		p.waiter = nil
		close(w.done)
		return w.sc, waitReply(w.id, nil, "dead"), true
	}
	if w.mark {
		if end, marked := p.vt.CommandEnd(); marked && end >= w.anchor {
			p.waiter = nil
			close(w.done)
			// The exit comes from the most recent coded D mark at or after
			// the anchor, not from the latest D mark: one read of the stream
			// can hold the command's coded mark and the prompt hook's bare D
			// behind it, and the wait that ends on that read must still
			// answer the code the command reported.
			var exit *int
			if code, coded := p.vt.CommandExitFrom(w.anchor); coded {
				exit = &code
			}
			return w.sc, waitReply(w.id, exit, "mark"), true
		}
	}
	return nil, wire.Msg{}, false
}

// waitPollEvery is how often the children fallback samples the shell, the
// same cadence the shell watcher runs on.
const waitPollEvery = cwdEvery

// pollWaitChildren runs the wait's no-marks fallback: it samples the shell's
// foreground children until one sample finds some and the next finds none,
// which is the command returning with an unobservable exit code. It returns
// when the wait ends for another reason or the waiter disconnects.
func (p *paneProc) pollWaitChildren(w *waitReq) {
	pid := p.shellPID()
	ticker := time.NewTicker(waitPollEvery)
	defer ticker.Stop()
	for {
		select {
		case <-w.done:
			return
		case <-ticker.C:
		}
		kids := p.childrenAt(pid)
		p.mu.Lock()
		if p.waiter != w {
			p.mu.Unlock()
			return
		}
		if sc, reply, ok := p.waitEndLocked(); ok {
			p.mu.Unlock()
			_ = sc.send(reply)
			return
		}
		if len(kids) > 0 {
			w.childSeen = true
		} else if w.childSeen || w.looseStart {
			// The child set emptied after holding children, or the wait lost
			// its marks to a reflow and no child is running: the command came
			// back and nothing observed its exit code.
			// The child set emptied after holding children: the command came
			// back and nothing observed its exit code.
			p.waiter = nil
			p.mu.Unlock()
			_ = w.sc.send(waitReply(w.id, nil, "children"))
			return
		}
		p.mu.Unlock()
	}
}

func splitLines(s string) []string {
	lines := bytes.Split([]byte(s), []byte("\n"))
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, string(bytes.TrimRight(l, " \x00")))
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

func jsonRaw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func init() {
	log.SetFlags(log.Ltime)
}

func writePID(path string) {
	_ = os.WriteFile(path, fmt.Appendf(nil, "%d\n", os.Getpid()), 0o600)
}

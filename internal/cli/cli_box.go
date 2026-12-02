package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"dm/internal/box"
	"dm/internal/cells"
	"dm/internal/clidoc"
	"dm/internal/transport"
	"dm/internal/wire"

	"golang.org/x/term"
)

// runBox dispatches the msg verbs. Each one is a thin wrapper on one box
// action: the shapes come from box.go, so the CLI carries no wire of its own.
func runBox(c *cmdFlags) error {
	if len(c.args) == 0 {
		fmt.Print(clidoc.MsgSubcommands())
		return nil
	}
	if len(c.args) > 1 {
		return fmt.Errorf("msg %s: unexpected argument %q", c.args[0], c.args[1])
	}
	switch c.args[0] {
	case "post":
		return boxPostVerb(c)
	case "list":
		return boxListVerb(c)
	case "show":
		return boxShowVerb(c)
	case "wait":
		return boxWaitVerb(c)
	case "sub":
		return boxSubVerb(c)
	case "clear":
		return boxClearVerb(c)
	case "watchers":
		return boxWatchersVerb(c)
	case "schema":
		return boxSchemaVerb(c)
	}
	return fmt.Errorf("msg: unknown verb %q: want post, list, show, wait, sub, clear, watchers or schema", c.args[0])
}

// runPlugin dispatches the bare plugin verb.
func runPlugin(c *cmdFlags) error {
	if len(c.args) == 0 {
		fmt.Print(clidoc.PluginSubcommands())
		return nil
	}
	if len(c.args) > 2 {
		return fmt.Errorf("plugin %s: unexpected argument %q", c.args[0], c.args[2])
	}
	switch c.args[0] {
	case "list":
		if len(c.args) != 1 {
			return fmt.Errorf("plugin list: unexpected argument %q", c.args[1])
		}
		return pluginList(c)
	case "start":
		if len(c.args) != 2 {
			return fmt.Errorf("plugin start needs a name")
		}
		return pluginStart(c, c.args[1])
	}
	return fmt.Errorf("plugin: unknown verb %q: want list or start", c.args[0])
}

// pluginList prints the declarations the server loaded, one row each, or the
// server's JSON with --json.
func pluginList(c *cmdFlags) error {
	if c.jsonOut {
		return printRPC(c.session, wire.Msg{Action: "plugin-list"})
	}
	m, err := transport.RPC(c.session, wire.Msg{Action: "plugin-list"})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	var res struct {
		Plugins []struct {
			Name  string   `json:"name"`
			Exec  []string `json:"exec"`
			Cwd   string   `json:"cwd"`
			Where string   `json:"where"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(m.Res, &res); err != nil {
		return err
	}
	if len(res.Plugins) == 0 {
		fmt.Println("no plugins")
		return nil
	}
	for _, p := range res.Plugins {
		fmt.Printf("%s\t%s\t%s\t%s\n", p.Name, p.Where, strings.Join(p.Exec, " "), p.Cwd)
	}
	return nil
}

// pluginStart opens a plugin pane. The declaration's placement wins unless a
// flag names the other one for this launch; the server refuses the rest.
func pluginStart(c *cmdFlags, name string) error {
	if c.pluginSplit && c.pluginWindow {
		return fmt.Errorf("plugin start: --split and --window are exclusive")
	}
	where := ""
	if c.pluginSplit {
		where = "split"
	}
	if c.pluginWindow {
		where = "window"
	}
	res, _ := json.Marshal(map[string]string{"name": name, "where": where, "source": "cli"})
	m, err := transport.RPC(c.session, wire.Msg{Action: "run-plugin", Target: c.target, Res: res})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	var out struct {
		Pane string `json:"pane"`
	}
	_ = json.Unmarshal(m.Res, &out)
	fmt.Println(out.Pane)
	return nil
}

// boxBody resolves the body the post carries: --body wins, --body-file reads
// a path or stdin, and naming both is ambiguous.
func boxBody(c *cmdFlags) (string, error) {
	if c.body != "" && c.bodyFile != "" {
		return "", fmt.Errorf("msg: --body and --body-file are exclusive")
	}
	if c.bodyFile == "" {
		return c.body, nil
	}
	if c.bodyFile == "-" {
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			return "", fmt.Errorf("msg: read body: %w", err)
		}
		return string(b), nil
	}
	b, err := os.ReadFile(c.bodyFile)
	if err != nil {
		return "", fmt.Errorf("msg: read body: %w", err)
	}
	return string(b), nil
}

// boxPostVerb posts one entry and prints it as the server stored it.
func boxPostVerb(c *cmdFlags) error {
	st, err := box.ParseState(c.state)
	if err != nil {
		return err
	}
	body, err := boxBody(c)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(box.PostReq{Key: c.key, State: st, Msg: c.msg, Body: body, From: boxFrom(c.session)})
	if err != nil {
		return err
	}
	m, err := transport.RPC(c.session, wire.Msg{Action: "msg-post", Res: raw})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	var rep box.PostReply
	if err := json.Unmarshal(m.Res, &rep); err != nil {
		return err
	}
	boxPrint([]box.Entry{rep.Entry}, 0)
	return nil
}

// boxListVerb prints the box newest first, or the reply unchanged on --json.
// With --after the rows are what the cursor has not seen, and a dropped gap is
// reported on stderr.
func boxListVerb(c *cmdFlags) error {
	raw, err := json.Marshal(box.ListReq{
		Key: c.key, KeyPrefix: c.keyPrefix,
		Limit: c.limit, AfterSeq: c.boxCursor(), From: boxFrom(c.session),
	})
	if err != nil {
		return err
	}
	m, err := transport.RPC(c.session, wire.Msg{Action: "msg-list", Res: raw})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	if c.jsonOut {
		fmt.Println(string(m.Res))
		return nil
	}
	var rep box.ListReply
	if err := json.Unmarshal(m.Res, &rep); err != nil {
		return err
	}
	boxPrint(rep.Entries, boxTermWidth())
	if rep.Trimmed {
		fmt.Fprintln(os.Stderr, "dm: entries between the cursor and the oldest kept row are gone")
	}
	return nil
}

// boxShowVerb prints one entry's body to stdout, raw, or the entry's summary
// line when it carries no body. The pick is deterministic: the topic's newest
// entry, or the one --seq names, or the newest one --from posted. Naming both
// a seq and a pane is ambiguous, so it is refused.
func boxShowVerb(c *cmdFlags) error {
	if c.key == "" {
		return fmt.Errorf("msg show needs --key")
	}
	if c.seq >= 0 && c.from != "" {
		return fmt.Errorf("msg: --seq and --from are exclusive")
	}
	// The whole topic, always: a show picks one entry, so an explicit
	// --limit must not be able to hide the row --seq or --from is after.
	raw, err := json.Marshal(box.ListReq{Key: c.key})
	if err != nil {
		return err
	}
	m, err := transport.RPC(c.session, wire.Msg{Action: "msg-list", Res: raw})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	var rep box.ListReply
	if err := json.Unmarshal(m.Res, &rep); err != nil {
		return err
	}
	e, found := pickShowEntry(rep.Entries, c.seq, c.from)
	if !found {
		switch {
		case c.seq >= 0:
			return fmt.Errorf("box: key %q has no entry at seq %d", c.key, c.seq)
		case c.from != "":
			return fmt.Errorf("box: key %q has no entry from %q", c.key, c.from)
		default:
			return fmt.Errorf("box: key %q has no entry", c.key)
		}
	}
	text := showText(e)
	fmt.Print(text)
	if !strings.HasSuffix(text, "\n") {
		fmt.Println()
	}
	return nil
}

// showText is the text a show prints: the body raw, or the summary line when
// the entry carries no body.
func showText(e box.Entry) string {
	if e.Body != "" {
		return e.Body
	}
	return e.Msg
}

// pickShowEntry chooses the entry a show prints: the seq's row, the newest row
// the pane posted, or the topic's newest row. Entries arrive newest first.
func pickShowEntry(entries []box.Entry, seq int, from string) (box.Entry, bool) {
	for _, e := range entries {
		if seq >= 0 && e.Seq != seq {
			continue
		}
		if from != "" && e.From != from {
			continue
		}
		return e, true
	}
	return box.Entry{}, false
}

// boxWaitVerb blocks until the read finds an entry and prints it. Without
// --after it waits for the topic's newest entry to carry --state, which is the
// status board. With --after it returns the oldest entry past the cursor, so a
// subscriber sees every message in order. The reply arrives only when the wait
// ends, so it needs a deadline of its own: the one rpc sets is ten seconds,
// and a wait may run for an hour.
func boxWaitVerb(c *cmdFlags) error {
	var st box.State
	if c.state != "" {
		parsed, err := box.ParseState(c.state)
		if err != nil {
			return err
		}
		st = parsed
	}
	raw, err := json.Marshal(box.WaitReq{
		Key: c.key, KeyPrefix: c.keyPrefix,
		State: st, TimeoutMs: int(c.timeout / time.Millisecond),
		AfterSeq: c.boxCursor(), From: boxFrom(c.session),
	})
	if err != nil {
		return err
	}
	m, err := rpcWithin(c.session, wire.Msg{Action: "msg-wait", Res: raw}, c.timeout+time.Minute)
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	if c.jsonOut {
		fmt.Println(string(m.Res))
		return nil
	}
	var rep box.WaitReply
	if err := json.Unmarshal(m.Res, &rep); err != nil {
		return err
	}
	boxPrint([]box.Entry{rep.Entry}, 0)
	if rep.Trimmed {
		fmt.Fprintln(os.Stderr, "dm: entries between the cursor and the oldest kept row are gone")
	}
	return nil
}

// The redial delays of a subscription whose connection went: 100 ms, doubling
// to a 2 s cap.
const (
	boxSubMin = 100 * time.Millisecond
	boxSubMax = 2 * time.Second
)

// errBoxSubEnded reports a subscription connection that went away. The verb
// answers it with a redial, not an exit, so a server restart is invisible.
var errBoxSubEnded = errors.New("box: sub connection ended")

// boxSubVerb streams entries until the process is killed. Each entry prints as
// one row, or as its own JSON object on one line under --json, so a reader can
// parse NDJSON. The cursor follows every printed seq; when the connection ends
// the verb redials with backoff and resends that cursor, so no entry is lost
// across a restart. A resp with an Error is not retried: it prints and exits
// nonzero, because a refused request will be refused again.
func boxSubVerb(c *cmdFlags) error {
	var st box.State
	if c.state != "" {
		parsed, err := box.ParseState(c.state)
		if err != nil {
			return err
		}
		st = parsed
	}
	// From travels the way list and wait send it, so a sub inside a pane of
	// the target session is a watcher of the filter it names.
	req := box.SubReq{
		From: boxFrom(c.session), Key: c.key, KeyPrefix: c.keyPrefix,
		State: st, AfterSeq: c.boxCursor(),
	}
	backoff := boxSubMin
	for {
		live, err := boxSubStream(c.session, &req, c.jsonOut)
		if !errors.Is(err, errBoxSubEnded) {
			return err
		}
		if live {
			backoff = boxSubMin
		}
		time.Sleep(backoff)
		backoff = min(2*backoff, boxSubMax)
	}
}

// boxSubStream holds one subscription open: it dials, sends the one request and
// reads frames until the connection ends. It reports whether the connection was
// established, so a caller can tell a refusal to dial from a stream that ran
// and then went. A frame advances the request's cursor as it is printed, so the
// same request resumes the stream after a redial.
func boxSubStream(session string, req *box.SubReq, jsonOut bool) (bool, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return false, err
	}
	c, err := transport.Dial(session)
	if err != nil {
		// A dial that cannot succeed is not a dropped stream: hand the real
		// error up, so the caller stops instead of redialing forever.
		return false, err
	}
	defer func() { _ = c.Close() }()
	if err := c.Send(wire.Msg{Type: "req", Action: "msg-sub", ID: 1, Res: raw}); err != nil {
		return true, errBoxSubEnded
	}
	for {
		m, err := wire.ReadMsg(c.Conn)
		if err != nil {
			return true, errBoxSubEnded
		}
		// A stream has no completion reply: a resp is either the refusal that
		// ends the process or, if it somehow carries OK, nothing to print.
		if m.Type == "resp" {
			if !m.OK {
				return true, fmt.Errorf("%s", m.Error)
			}
			continue
		}
		var frame box.SubFrame
		if err := json.Unmarshal(m.Res, &frame); err != nil {
			return true, errBoxSubEnded
		}
		e := frame.Entry
		if jsonOut {
			b, err := json.Marshal(e)
			if err != nil {
				return true, err
			}
			fmt.Println(string(b))
		} else {
			boxPrint([]box.Entry{e}, 0)
		}
		seq := e.Seq
		req.AfterSeq = &seq
		// The server sets trimmed on the first frame of a stream whose cursor
		// sat behind the oldest kept row and clears it after, so this is one
		// note per gap, not one per entry.
		if frame.Trimmed {
			fmt.Fprintln(os.Stderr, "dm: entries between the cursor and the oldest kept row are gone")
		}
	}
}

// boxCursor turns the -after flag into the request cursor. A negative flag is
// absent: the request carries no afterSeq, so the read is the status board.
func (c *cmdFlags) boxCursor() *int {
	if c.after < 0 {
		return nil
	}
	n := c.after
	return &n
}

// boxClearVerb clears one key, or every key under a prefix, or the whole box
// when neither is given, and prints how many entries went.
func boxClearVerb(c *cmdFlags) error {
	if c.key != "" && c.keyPrefix != "" {
		return fmt.Errorf("box: key and keyPrefix are exclusive")
	}
	raw, err := json.Marshal(box.ClearReq{Key: c.key, KeyPrefix: c.keyPrefix})
	if err != nil {
		return err
	}
	m, err := transport.RPC(c.session, wire.Msg{Action: "msg-clear", Res: raw})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	var rep box.ClearReply
	if err := json.Unmarshal(m.Res, &rep); err != nil {
		return err
	}
	fmt.Println(rep.Cleared)
	return nil
}

// boxWatchersVerb prints the live watches as PANE FILTER CURSOR WAIT. FILTER is
// the key, or the branch prefix with a trailing star. WAIT is "wait" while a
// msg-wait is parked on the filter, and "-" otherwise.
func boxWatchersVerb(c *cmdFlags) error {
	m, err := transport.RPC(c.session, wire.Msg{Action: "msg-watchers"})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	if c.jsonOut {
		fmt.Println(string(m.Res))
		return nil
	}
	var rep box.WatchersReply
	if err := json.Unmarshal(m.Res, &rep); err != nil {
		return err
	}
	boxPrintWatchers(rep.Watchers)
	return nil
}

// boxPrintWatchers writes one row per watch, each column padded to the widest
// row. The filter is what the reader asked for: a key, or a prefix and a star.
func boxPrintWatchers(ws []box.Watch) {
	if len(ws) == 0 {
		return
	}
	paneW, filterW, cursorW := 0, 0, 1
	filters := make([]string, len(ws))
	for i, w := range ws {
		filters[i] = boxFilter(w)
		paneW = max(paneW, cells.Cells(w.Pane))
		filterW = max(filterW, cells.Cells(filters[i]))
		cursorW = max(cursorW, len(strconv.Itoa(w.Cursor)))
	}
	for i, w := range ws {
		wait := "-"
		if w.Parked {
			wait = "wait"
		}
		line := fmt.Sprintf("%s %s %*d %s", cells.Pad(w.Pane, paneW),
			cells.Pad(filters[i], filterW), cursorW, w.Cursor, wait)
		fmt.Println(strings.TrimRight(line, " "))
	}
}

// boxFilter is one watch's filter as a reader names it.
func boxFilter(w box.Watch) string {
	if w.KeyPrefix != "" {
		return w.KeyPrefix + "*"
	}
	return w.Key
}

// boxSchemaVerb prints the schema the running server serves, so the CLI holds
// no copy of the wire.
func boxSchemaVerb(c *cmdFlags) error {
	m, err := transport.RPC(c.session, wire.Msg{Action: "msg-schema"})
	if err != nil {
		return err
	}
	if !m.OK {
		return fmt.Errorf("%s", m.Error)
	}
	var rep box.SchemaReply
	if err := json.Unmarshal(m.Res, &rep); err != nil {
		return err
	}
	b, err := json.MarshalIndent(rep.Schema, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

// rpcWithin is rpc with a read deadline the caller sets, because a blocking
// wait replies long after the ten seconds rpc allows.
func rpcWithin(name string, req wire.Msg, wait time.Duration) (wire.Msg, error) {
	c, err := transport.Ensure(name)
	if err != nil {
		return wire.Msg{}, err
	}
	defer func() { _ = c.Close() }()
	req.Type = "req"
	req.ID = 1
	if err := wire.WriteMsg(c, req); err != nil {
		return wire.Msg{}, err
	}
	_ = c.SetReadDeadline(time.Now().Add(wait))
	for {
		got, err := wire.ReadMsg(c)
		if err != nil {
			return wire.Msg{}, err
		}
		if got.Type == "resp" {
			return got, nil
		}
	}
}

// boxFrom is the sender's pane id. A pane exports DM_PANE and DM_SESSION; from
// is only meaningful when that session is the one being written to, so a shell
// elsewhere posts with an empty from.
func boxFrom(session string) string {
	if os.Getenv("DM_SESSION") != session {
		return ""
	}
	return os.Getenv("DM_PANE")
}

// boxTermWidth is the columns a list row may use: the terminal, else $COLUMNS,
// else zero, which means no limit.
func boxTermWidth() int {
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 {
		return w
	}
	if n, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && n > 0 {
		return n
	}
	return 0
}

// boxPrint writes entries one per row as SEQ KEY STATE FROM MSG. A width above
// zero cuts the message to fit, with an cells.Ellipsis where it was cut.
func boxPrint(entries []box.Entry, width int) {
	if len(entries) == 0 {
		return
	}
	seqW, keyW, stateW, fromW := 1, 0, 0, 0
	for _, e := range entries {
		seqW = max(seqW, len(strconv.Itoa(e.Seq)))
		keyW = max(keyW, cells.Cells(e.Key))
		stateW = max(stateW, cells.Cells(string(e.State)))
		fromW = max(fromW, cells.Cells(e.From))
	}
	msgW := -1 // no limit
	if width > 0 {
		msgW = max(width-(seqW+keyW+stateW+fromW+4), 0)
	}
	for _, e := range entries {
		msg := e.Msg
		if msgW >= 0 {
			msg = cells.Elide(msg, msgW)
		}
		line := fmt.Sprintf("%*d %s %s %s %s", seqW, e.Seq,
			cells.Pad(e.Key, keyW), cells.Pad(string(e.State), stateW), cells.Pad(e.From, fromW), msg)
		fmt.Println(strings.TrimRight(line, " "))
	}
}

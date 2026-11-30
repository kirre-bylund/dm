package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"dm/internal/paths"
	"dm/internal/viewer"
	"dm/internal/wire"
)

// dm watch prints one session as NDJSON, one JSON object per line.
//
// By default the lines are the pane record stream: the pane's content as ordered
// records, so a reader draws it at any width with no terminal parser of its own.
// A record is printed exactly as the session sent it, and the state lane is
// composed into a record of the same shape.
//
// --raw prints the session's frames, which is what watch printed before the
// record stream existed.

// watchLine is one NDJSON line dm watch --raw prints. type is the lane frame, and
// the rest of the line is the frame's payload: the whole session for a snapshot,
// the pane id with base64 data for a screen or bytes frame, the pane id for an
// exit. The screen's data is its visible terminal state as base64 of the vt
// snapshot JSON, so a reader in any language decodes a screen and not a byte
// replay.
type watchLine struct {
	Type     string         `json:"type"`
	Snapshot *wire.Snapshot `json:"snapshot,omitempty"`
	Pane     string         `json:"pane,omitempty"`
	Data     string         `json:"data,omitempty"`
}

// watchDialTimeout bounds one dial of the session socket. A watch that made no
// connection retries, so a socket that hangs must not hang the verb with it.
const watchDialTimeout = 2 * time.Second

// runWatch streams one session as NDJSON on stdout, one object per line, after
// its own consumer takes the connection: a viewer attaches with no input rights
// and never sizes anything. Diagnostics go to stderr and a pane's death is a
// line of its own, so the output pipes straight into jq.
func runWatch(c *cmdFlags) error {
	return runWatchAt(os.Stdout, c)
}

// runWatchAt is runWatch with the stream it writes to, so a test reads the
// NDJSON without touching the process streams.
func runWatchAt(out io.Writer, c *cmdFlags) error {
	name := c.session
	if len(c.args) > 0 {
		name = c.args[0]
	}
	if !paths.ValidSessionName(name) {
		return fmt.Errorf("watch: invalid session name %q", name)
	}
	sock := paths.ServerSockAt(c.root, name)
	write := func(ev viewer.Event) error { return printWatchLine(out, ev) }
	records := &watchRecords{out: out, exited: map[string]bool{}}
	if !c.raw {
		write = records.line
	}
	v, err := viewer.New(viewer.Config{
		// A plain dial, never transport.Dial: watching a session that is not
		// there must not start one.
		Dial: func() (net.Conn, error) {
			return net.DialTimeout("unix", sock, watchDialTimeout)
		},
		Records: !c.raw,
		OnEvent: write,
	})
	if err != nil {
		return err
	}
	return v.Run(context.Background())
}

// printWatchLine writes one frame as one line of JSON, the shape --raw keeps. A
// write error ends the watch: a consumer that closed the pipe cannot take the
// next frame.
func printWatchLine(out io.Writer, ev viewer.Event) error {
	line := watchLine{Type: ev.Type, Pane: ev.Pane}
	switch ev.Type {
	case viewer.EventSnapshot:
		line.Snapshot = ev.Snap
	case viewer.EventScreen:
		b, err := json.Marshal(ev.Screen)
		if err != nil {
			return err
		}
		line.Data = base64.StdEncoding.EncodeToString(b)
	case viewer.EventBytes:
		line.Data = base64.StdEncoding.EncodeToString(ev.Data)
	}
	b, err := json.Marshal(line)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(b))
	return err
}

// watchRecords writes the record stream: one record per line, one flat object
// each. A pane's record keeps its own fields and gains the pane id beside its
// version and type, because the seq counter and the style table are per pane: a
// reader that follows a session groups records by pane before it decodes them.
// The state lane and a pane's death are composed into records of the same shape,
// so a reader draws the session and its panes from one vocabulary.
type watchRecords struct {
	out io.Writer
	// exited names the panes whose exit record went out already, so a pane is
	// named once however many lanes report its death.
	exited map[string]bool
}

// line writes one event as one record.
func (w *watchRecords) line(ev viewer.Event) error {
	switch ev.Type {
	case viewer.EventRecord:
		rec := paneRecord(ev.Pane, ev.Rec)
		if recordType(ev.Rec) == "exit" {
			return w.exitOnce(ev.Pane, rec)
		}
		return w.write(rec)
	case viewer.EventSnapshot:
		// The state lane's topology, as a record: a renderer needs to know
		// which pane is which before it draws one.
		return w.encode(map[string]any{
			"v": wire.RecordVersion, "t": "snapshot", "snap": ev.Snap,
		})
	case viewer.EventExit:
		if ev.Pane == "" {
			return nil
		}
		return w.exitOnce(ev.Pane, w.marshal(map[string]any{
			"v": wire.RecordVersion, "t": "exit", "pane": ev.Pane,
		}))
	case viewer.EventScreen, viewer.EventBytes:
		// The cell lanes belong to --raw. A session that still sends one to a
		// record subscriber is telling a reader nothing it can draw from.
		return nil
	}
	return nil
}

// exitOnce writes one pane's death, the first time it is told. A pane that
// reaches its own end sends an exit record on the lane, and the session sends an
// exit frame for the same death: two lanes, one news, so the pane is named once.
func (w *watchRecords) exitOnce(pane string, rec []byte) error {
	if pane == "" {
		return w.write(rec)
	}
	if w.exited[pane] {
		return nil
	}
	w.exited[pane] = true
	return w.write(rec)
}

// recordType is one record's t field, or empty when it carries none.
func recordType(rec []byte) string {
	var head struct {
		T string `json:"t"`
	}
	if err := json.Unmarshal(rec, &head); err != nil {
		return ""
	}
	return head.T
}

// paneRecord puts the pane id on one record, flat beside its version and type,
// the way the exit record already carries it. The record is the pane's own object,
// so its fields stay as the pane wrote them; the id is the only addition.
func paneRecord(pane string, rec []byte) []byte {
	if pane == "" || len(rec) == 0 {
		return rec
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rec, &fields); err != nil {
		return rec
	}
	id, err := json.Marshal(pane)
	if err != nil {
		return rec
	}
	fields["pane"] = id
	out, err := json.Marshal(fields)
	if err != nil {
		return rec
	}
	return out
}

// encode writes one composed record as a JSON line.
func (w *watchRecords) encode(rec map[string]any) error {
	return w.write(w.marshal(rec))
}

// marshal encodes one composed record, empty when it cannot be encoded.
func (w *watchRecords) marshal(rec map[string]any) []byte {
	b, err := json.Marshal(rec)
	if err != nil {
		return nil
	}
	return b
}

// write writes one record and its newline.
func (w *watchRecords) write(rec []byte) error {
	if _, err := w.out.Write(rec); err != nil {
		return err
	}
	if _, err := w.out.Write([]byte("\n")); err != nil {
		return err
	}
	return nil
}

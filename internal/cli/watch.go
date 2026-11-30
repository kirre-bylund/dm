package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"time"

	"dm/internal/paths"
	"dm/internal/viewer"
	"dm/internal/wire"
)

// watchLine is one NDJSON line dm watch prints. type is the lane frame, and the
// rest of the line is the frame's payload: the whole session for a snapshot, the
// pane id with base64 data for a screen or bytes frame, the pane id for an exit.
// The screen's data is its visible terminal state as base64 of the vt snapshot
// JSON, so a reader in any language decodes a picture and not a byte replay.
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
	name := c.session
	if len(c.args) > 0 {
		name = c.args[0]
	}
	if !paths.ValidSessionName(name) {
		return fmt.Errorf("watch: invalid session name %q", name)
	}
	sock := paths.ServerSockAt(c.root, name)
	v, err := viewer.New(viewer.Config{
		// A plain dial, never transport.Dial: watching a session that is not
		// there must not start one.
		Dial: func() (net.Conn, error) {
			return net.DialTimeout("unix", sock, watchDialTimeout)
		},
		OnEvent: printWatchLine,
	})
	if err != nil {
		return err
	}
	return v.Run(context.Background())
}

// printWatchLine writes one frame as one line of JSON. A write error ends the
// watch: a consumer that closed the pipe cannot take the next frame.
func printWatchLine(ev viewer.Event) error {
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
	_, err = fmt.Fprintln(os.Stdout, string(b))
	return err
}

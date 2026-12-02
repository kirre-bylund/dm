package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"dm/internal/pane"
	"dm/internal/paths"
	"dm/internal/wire"
)

// siblingDialTimeout bounds one dial to a sibling session's server or pane
// socket. A dead socket refuses at once; the timeout only bounds a socket
// that answers slowly.
const siblingDialTimeout = 100 * time.Millisecond

// coverRoundtripTimeout bounds one cover request to a sibling server: the
// write and the wait for its reply.
const coverRoundtripTimeout = 2 * time.Second

// coverSiblings asks every other session's live server to scrub this
// session's values in its own panes. A push from here cannot reach a pane
// another server adopted, and the set must not stop at this session's border:
// the endpoint a value rides answers on loopback, so a pane in any session
// can echo it. The origin session owns its values: it pushes every change and
// the withdrawal, and the sibling folds the set into every push its own
// panes hear, so one writer stays in charge of each pane's list. The caller
// holds secretPush, so the covers leave in the same order as the pushes to
// this session's own panes. A sibling whose server never answers is no
// failure when nothing of it is live; one with live panes and no server is
// named instead of pushed, because a push to an orphaned pane has no writer
// left to keep its list in step.
func (s *server) coverSiblings() map[string]error {
	s.mu.Lock()
	s.secretEnsure()
	values, _, _ := s.secretValuesLocked()
	var root, own string
	if s.st != nil {
		root, own = s.st.Dir(), s.st.Name
	}
	s.mu.Unlock()
	if root == "" {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(root, "sessions"))
	if err != nil {
		return nil
	}
	failed := map[string]error{}
	for _, e := range entries {
		name := e.Name()
		if name == own || !e.IsDir() || !paths.ValidSessionName(name) {
			continue
		}
		if err := s.coverSession(root, own, name, values); err != nil {
			failed[name] = err
		}
	}
	return failed
}

// coverSession covers one sibling session: through its live server when it
// has one, since that server folds the set into every push its panes hear,
// now and on every later push and adoption.
func (s *server) coverSession(root, own, name string, values []string) error {
	c, err := net.DialTimeout("unix", paths.ServerSockAt(root, name), siblingDialTimeout)
	if err == nil {
		defer func() { _ = c.Close() }()
		return coverRoundtrip(c, own, values)
	}
	live := livePaneSockets(root, name)
	if live == 0 {
		return nil
	}
	if live == 1 {
		return errors.New("no live server; 1 live pane uncovered")
	}
	return fmt.Errorf("no live server; %d live panes uncovered", live)
}

// livePaneSockets counts the pane sockets a session still serves: a socket
// that dials is a live pane, a stale one answers nothing.
func livePaneSockets(root, name string) int {
	panes, err := os.ReadDir(filepath.Join(root, "sessions", name, "panes"))
	if err != nil {
		return 0
	}
	live := 0
	for _, pe := range panes {
		id, ok := strings.CutSuffix(pe.Name(), ".sock")
		if !ok {
			continue
		}
		c, err := net.DialTimeout("unix", paths.PaneSockAt(root, name, id), siblingDialTimeout)
		if err != nil {
			continue
		}
		_ = c.Close()
		live++
	}
	return live
}

// coverRoundtrip sends one secret-cover and waits for the reply. The reply is
// the confirmation: a sibling that never answers reads as uncovered, never as
// covered. A cover that deadlocks against a sibling whose own push waits on
// this server unwinds here, on the deadline, and reads as uncovered, the safe
// side.
func coverRoundtrip(c net.Conn, own string, values []string) error {
	body, err := json.Marshal(map[string]any{
		"session": own, "values": values, "valuesB64": secretWireValues(values),
	})
	if err != nil {
		return err
	}
	_ = c.SetDeadline(time.Now().Add(coverRoundtripTimeout))
	if err := wire.WriteMsg(c, wire.Msg{Type: "req", Action: "secret-cover", ID: 1, Res: json.RawMessage(body)}); err != nil {
		return err
	}
	rep, err := wire.ReadMsg(c)
	if err != nil {
		return err
	}
	if !rep.OK {
		if rep.Error == "" {
			return errors.New("cover refused")
		}
		return errors.New(rep.Error)
	}
	// The reply counts the values the sibling's panes' cap dropped: a cover
	// that reports success while values fell out of the list would leave the
	// sender promising coverage it does not have.
	var res struct {
		Panes   int `json:"panes"`
		Dropped int `json:"dropped"`
	}
	if err := json.Unmarshal(rep.Res, &res); err != nil {
		return fmt.Errorf("cover reply: %w", err)
	}
	if res.Dropped > 0 {
		return fmt.Errorf("covered with %d of %d values dropped at the panes' cap", res.Dropped, len(values))
	}
	return nil
}

// secretBoundsWarning returns one line when the pane stage cannot redact a
// value: too short to match safely, or too long. The line names the secret
// and its length, never the value.
func secretBoundsWarning(name, value string) string {
	switch {
	case len(value) < pane.MinSecretLen:
		return fmt.Sprintf("secret %s: value is %d bytes; panes do not redact values under %d bytes, so it will echo unredacted", name, len(value), pane.MinSecretLen)
	case len(value) > pane.MaxSecretLen:
		return fmt.Sprintf("secret %s: value is %d bytes; panes do not redact values over %d bytes, so it will echo unredacted", name, len(value), pane.MaxSecretLen)
	}
	return ""
}

// secretCapWarning names the secrets the cap left off the panes' lists, so
// the operator knows exactly which values ride unredacted. The cut is
// deterministic: the panes keep the first MaxSecrets registered names in name
// order.
func secretCapWarning(dropped []string) string {
	if len(dropped) == 0 {
		return ""
	}
	shown := dropped
	if len(shown) > 5 {
		shown = shown[:5]
	}
	more := ""
	if len(dropped) > 5 {
		more = fmt.Sprintf(" and %d more", len(dropped)-5)
	}
	return fmt.Sprintf("the panes hold %d values; these ride unredacted until some are revoked: %s%s",
		pane.MaxSecrets, strings.Join(shown, ", "), more)
}

// secretFileCapWarning counts the file donations the panes' cap left off the
// list. It names no key: a file key is untrusted input and can equal the
// value beside it. Registered secrets never lose their place, so this count
// is the room a file block could not have.
func secretFileCapWarning(dropped int) string {
	if dropped == 0 {
		return ""
	}
	return fmt.Sprintf("the panes hold %d values; %d file values did not fit and ride unredacted", pane.MaxSecrets, dropped)
}

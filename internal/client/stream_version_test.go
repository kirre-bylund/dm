package client

import (
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"dm/internal/layout"
	"dm/internal/testutil"
	"dm/internal/transport"
	"dm/internal/wire"
)

// TestAttachConnChecksStreamVersion: a snapshot in a version this client speaks
// runs, and one it does not is refused with the version it saw.
func TestAttachConnChecksStreamVersion(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version int
		refused bool
	}{
		{"version 1", wire.StreamVersion, false},
		{"no version", 0, false},
		{"unknown version", wire.StreamVersion + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := attachWithSnapshot(t, tc.version)
			if tc.refused {
				if err == nil {
					t.Fatal("an unknown stream version was accepted")
				}
				if want := fmt.Sprintf("version %d", wire.StreamVersion+1); !strings.Contains(err.Error(), want) {
					t.Fatalf("the refusal %q does not name %q", err, want)
				}
				return
			}
			if err != nil {
				t.Fatalf("a snapshot in version %d was refused: %v", tc.version, err)
			}
		})
	}
}

// attachWithSnapshot runs one attach against a fake server that answers the
// attach frame with a snapshot in the given version, then closes its end.
func attachWithSnapshot(t *testing.T, version int) error {
	t.Helper()
	// Attach loads the keymap and the prefs from the config and state trees,
	// so keep the operator's own files out of it.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("DM_STATE", t.TempDir())

	out := &syncBuffer{}
	size := &fakeSize{cols: 80, rows: 24}
	keys := make(chan []byte, 1)
	winch := make(chan os.Signal, 1)
	clientConn, serverConn := net.Pipe()
	t.Cleanup(func() {
		_ = clientConn.Close()
		_ = serverConn.Close()
	})

	server := func() {
		if _, err := wire.ReadMsg(serverConn); err != nil {
			return
		}
		snap := testutil.TestSnapshot(&layout.Node{Pane: "a"}, 80, 24, nil)
		snap.Session, snap.Workspace, snap.Focus = "test", "main", "a"
		snap.Version = version
		_ = wire.WriteMsg(serverConn, wire.Msg{Type: "snapshot", Snap: snap})
		// One snapshot is all this harness sends, so the close is the detach
		// an accepted version ends on. A refused version never reads this far.
		_ = serverConn.Close()
	}
	served := make(chan struct{})
	go func() {
		defer close(served)
		server()
	}()

	_, err := attachConn(&transport.Conn{Conn: clientConn}, Harness{
		Out: out, Keys: keys, Winch: winch, Size: size.get, Session: "test",
	}, &pacer{})
	// Join the fake server, so a frame it sends lands inside the test.
	select {
	case <-served:
	case <-time.After(5 * time.Second):
		t.Fatal("the fake server goroutine did not return")
	}
	return err
}

package cli

import (
	"encoding/json"
	"net"
	"strings"
	"testing"

	"dm/internal/clidoc"
	"dm/internal/testutil"
	"dm/internal/wire"
)

// sizeServer answers every request with cols x rows and records what it got,
// so a test proves both the wire request and the printed line.
func sizeServer(t *testing.T, cols, rows int, rec *recorder) {
	t.Helper()
	startFakeServer(t, "main", func(c net.Conn, req wire.Msg) (wire.Msg, bool) {
		rec.handler()(c, req)
		res, _ := json.Marshal(map[string]int{"cols": cols, "rows": rows})
		return wire.Msg{OK: true, Res: res}, true
	})
}

// TestSizePrintsTheSize proves dm size prints COLSxROWS and sends a read.
func TestSizePrintsTheSize(t *testing.T) {
	rec := &recorder{}
	sizeServer(t, 133, 43, rec)
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"size"}); err != nil {
			t.Fatalf("dm size: %v", err)
		}
	})
	if out != "133x43\n" {
		t.Fatalf("dm size printed %q, want 133x43", out)
	}
	if got := rec.last(); got.Action != "size" || got.Cols != 0 || got.Rows != 0 {
		t.Fatalf("dm size sent %+v, want a size request with no cols or rows", got)
	}
}

// TestSizeSetsTheSize proves dm size COLSxROWS sends both and prints the size
// the session landed on.
func TestSizeSetsTheSize(t *testing.T) {
	rec := &recorder{}
	sizeServer(t, 133, 43, rec)
	out := testutil.CaptureStdout(t, func() {
		if err := Run([]string{"size", "133x43"}); err != nil {
			t.Fatalf("dm size 133x43: %v", err)
		}
	})
	if out != "133x43\n" {
		t.Fatalf("dm size 133x43 printed %q", out)
	}
	if got := rec.last(); got.Action != "size" || got.Cols != 133 || got.Rows != 43 {
		t.Fatalf("dm size sent %+v, want size 133x43", got)
	}
}

// TestSizeRefusesAGarbledSize proves a malformed argument never reaches the
// server.
func TestSizeRefusesAGarbledSize(t *testing.T) {
	t.Parallel()
	for _, arg := range []string{"133", "bigx43", "133x", "x43", "0x43", "133x0"} {
		if err := Run([]string{"size", arg}); err == nil || !strings.Contains(err.Error(), "COLSxROWS") {
			t.Fatalf("dm size %q = %v, want the COLSxROWS form refused", arg, err)
		}
	}
}

// TestSizeRefusalIsOneLine proves the server's refusal reaches the operator
// unchanged.
func TestSizeRefusalIsOneLine(t *testing.T) {
	const refusal = "size: a sizing client owns the size at 110x30; detach it to set the size"
	startFakeServer(t, "main", refuseHandler(refusal))
	err := Run([]string{"size", "133x43"})
	if err == nil {
		t.Fatal("dm size was accepted while a sizing client draws")
	}
	if err.Error() != refusal {
		t.Fatalf("dm size printed %q, want the server's one line", err.Error())
	}
	if strings.Contains(err.Error(), "\n") {
		t.Fatalf("refusal is not one line: %q", err.Error())
	}
}

// TestSizeIsInTheUsageText proves the verb is part of the surface the help and
// the three snapshots render.
func TestSizeIsInTheUsageText(t *testing.T) {
	t.Parallel()
	if !strings.Contains(clidoc.UsageText(), "dm size [COLSxROWS]") {
		t.Fatal("the usage text does not carry dm size")
	}
	for _, verb := range clidoc.Verbs() {
		if verb == "size" {
			return
		}
	}
	t.Fatal("the clidoc table has no size row")
}

package cli

// The record lane as an operator uses it: two processes, the real binary, a real
// session, a real pane. This is the gate the record stream has to pass, and it
// exists because the lane's other tests drive fixtures: a fake pane, an
// in-process viewer, or a write made by the test through the session socket.
// Each of those hides the shape below, where dm watch and dm write-to are two
// separate client connections to a session that dm new spawned.

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// liveEnv is the environment one dm process gets: a private state root and a
// plain shell, so the pane behaves the same on every host.
func liveEnv(root string) []string {
	env := make([]string, 0, len(os.Environ())+2)
	for _, e := range os.Environ() {
		switch {
		case strings.HasPrefix(e, "DM_STATE="), strings.HasPrefix(e, "SHELL="), strings.HasPrefix(e, "XDG_STATE_HOME="):
			continue
		}
		env = append(env, e)
	}
	return append(env, "DM_STATE="+root, "SHELL=/bin/sh")
}

// buildDM builds this module's binary, so the test drives what an operator runs.
func buildDM(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("module root: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "dm")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build dm: %v\n%s", err, out)
	}
	return bin
}

// TestWatchStreamsALineFromASeparateWrite is the gate: watch subscribes, an
// operator types from another process, and the typed line arrives as a record.
func TestWatchStreamsALineFromASeparateWrite(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a session and two dm processes")
	}
	bin := buildDM(t)
	root := t.TempDir()
	env := liveEnv(root)
	const sess = "watchlive"
	const marker = "MARKER-LIVE"

	start := exec.Command(bin, "new", "-s", sess)
	start.Env = env
	if out, err := start.CombinedOutput(); err != nil {
		t.Fatalf("dm new: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		kill := exec.Command(bin, "kill", "-s", sess)
		kill.Env = env
		_ = kill.Run()
	})

	watch := exec.Command(bin, "watch", "-s", sess)
	watch.Env = env
	stdout, err := watch.StdoutPipe()
	if err != nil {
		t.Fatalf("watch stdout: %v", err)
	}
	if err := watch.Start(); err != nil {
		t.Fatalf("watch start: %v", err)
	}
	t.Cleanup(func() {
		_ = watch.Process.Kill()
		_ = watch.Wait()
	})

	subscribed := make(chan struct{})
	found := make(chan string, 1)
	go func() {
		var once bool
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
		for sc.Scan() {
			line := sc.Text()
			if !once && strings.Contains(line, `"t":"snapshot"`) {
				once = true
				close(subscribed)
			}
			if strings.Contains(line, `"t":"line"`) && strings.Contains(line, marker) {
				select {
				case found <- line:
				default:
				}
			}
		}
	}()

	select {
	case <-subscribed:
	case <-time.After(20 * time.Second):
		t.Fatal("dm watch never reached a subscribed stream")
	}
	// A quiet moment, so the write lands after the burst and not inside it.
	time.Sleep(2 * time.Second)

	write := exec.Command(bin, "write-to", "w1p1", "-s", sess, "--msg", "echo "+marker, "--enter")
	write.Env = env
	if out, err := write.CombinedOutput(); err != nil {
		t.Fatalf("dm write-to: %v\n%s", err, out)
	}

	select {
	case line := <-found:
		t.Logf("the record arrived: %s", line)
	case <-time.After(15 * time.Second):
		t.Fatalf("dm watch received no line record carrying %q: the lane is not live for a separate write", marker)
	}
}

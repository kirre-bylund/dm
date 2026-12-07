package dev

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// fakeProc builds a procfs tree under t.TempDir() and returns its root.
func fakeProc(t *testing.T, rows ...string) string {
	t.Helper()
	root := t.TempDir()
	table := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	for _, row := range rows {
		table += row + "\n"
	}
	writeFile(t, root, "net/tcp", table)
	return root
}

func writeFile(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func writeSymlink(t *testing.T, root, rel, target string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatalf("symlink %s: %v", path, err)
	}
}

// tcpRow renders one /proc/net/tcp line.
func tcpRow(sl int, localAddr, state string, inode int) string {
	return fmt.Sprintf("%4d: %-14s 00000000:0000 %s 00000000:00000000 00:00000000 00000000  1000        0 %d 1",
		sl, localAddr, state, inode)
}

// addFd gives pid a file descriptor pointing at target.
func addFd(t *testing.T, root string, pid int, fd string, inode int) {
	t.Helper()
	writeSymlink(t, root, fmt.Sprintf("%d/fd/%s", pid, fd), fmt.Sprintf("socket:[%d]", inode))
}

func addChild(t *testing.T, root string, pid, child int) {
	t.Helper()
	writeFile(t, root, fmt.Sprintf("%d/task/%d/children", pid, pid), fmt.Sprintf("%d ", child))
}

func TestReadPortsFindsListener(t *testing.T) {
	root := fakeProc(t, tcpRow(0, "0100007F:1F90", "0A", 1111))
	addFd(t, root, 100, "3", 1111)

	got, ok := readPorts(root, 100)
	if !ok {
		t.Fatal("readPorts reported unknown for a readable table")
	}
	if len(got) != 1 || got[0] != 8080 {
		t.Fatalf("ports = %v, want [8080]", got)
	}
}

func TestReadPortsSkipsConnectedSocket(t *testing.T) {
	root := fakeProc(t,
		tcpRow(0, "0100007F:1F90", "0A", 1111),
		tcpRow(1, "0100007F:2382", "01", 2222),
	)
	addFd(t, root, 100, "3", 1111)
	addFd(t, root, 100, "4", 2222)

	got, ok := readPorts(root, 100)
	if !ok {
		t.Fatal("readPorts reported unknown for a readable table")
	}
	if len(got) != 1 || got[0] != 8080 {
		t.Fatalf("ports = %v, want [8080] with the connected socket skipped", got)
	}
}

func TestReadPortsWalksChildrenAndSorts(t *testing.T) {
	root := fakeProc(t,
		tcpRow(0, "0100007F:1F90", "0A", 1111),
		tcpRow(1, "0100007F:01BB", "0A", 5555),
	)
	addFd(t, root, 100, "3", 1111)
	addFd(t, root, 100, "4", 5555)
	addChild(t, root, 100, 101)
	// The child's listener lives in the v6 table only.
	writeFile(t, root, "net/tcp6", "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"+
		tcpRow(0, "0000000000000000:0BB8", "0A", 3333)+"\n")
	addFd(t, root, 101, "3", 3333)

	got, ok := readPorts(root, 100)
	if !ok {
		t.Fatal("readPorts reported unknown for a readable table")
	}
	want := []int{443, 3000, 8080}
	if len(got) != len(want) {
		t.Fatalf("ports = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ports = %v, want %v", got, want)
		}
	}
}

func TestReadPortsMissingProc(t *testing.T) {
	root := t.TempDir()

	got, ok := readPorts(root, 100)
	if ok {
		t.Fatalf("readPorts reported known ports %v for a missing procfs", got)
	}
	if got != nil {
		t.Fatalf("ports = %v, want nil", got)
	}
	if holders := readHolders(root, 8080); holders != nil {
		t.Fatalf("holders = %v, want nil", holders)
	}
}

func TestReadHoldersNamesOwner(t *testing.T) {
	root := fakeProc(t,
		tcpRow(0, "0100007F:1538", "0A", 4444),
		tcpRow(1, "0100007F:1F90", "0A", 1111),
	)
	// pid 200 owns the inode for port 5432.
	addFd(t, root, 200, "5", 4444)
	writeFile(t, root, "200/cmdline", "postgres\x00-D\x00/var/db\x00")
	writeSymlink(t, root, "200/cwd", "/var/lib/postgres")
	// pid 201 holds a different socket and must not be named.
	addFd(t, root, 201, "5", 1111)
	writeFile(t, root, "201/cmdline", "other\x00")

	got := readHolders(root, 5432)
	if len(got) != 1 {
		t.Fatalf("holders = %v, want one holder", got)
	}
	want := Holder{PID: 200, Cmdline: "postgres -D /var/db", Cwd: "/var/lib/postgres"}
	if got[0] != want {
		t.Fatalf("holder = %+v, want %+v", got[0], want)
	}
	if other := readHolders(root, 9999); other != nil {
		t.Fatalf("holders on a free port = %v, want nil", other)
	}
}

// TestPortsReadsRealProc wires the exported call to the real procfs when it
// exists, so a broken procRoot constant cannot pass unnoticed.
func TestPortsReadsRealProc(t *testing.T) {
	if _, err := os.Stat("/proc/net/tcp"); err != nil {
		t.Skipf("no procfs: %v", err)
	}
	got, ok := Ports(os.Getpid())
	if !ok {
		t.Fatal("Ports reported unknown on Linux")
	}
	for _, port := range got {
		if port <= 0 || port > 65535 {
			t.Fatalf("Ports returned %d, outside the port range", port)
		}
	}
}

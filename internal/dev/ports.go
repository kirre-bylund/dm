// Package dev reports what a process tree listens on. It reads procfs directly
// and imports nothing outside the standard library.
package dev

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// procRoot is the procfs mount point. Tests point the unexported readers at a
// fake tree instead.
const procRoot = "/proc"

// listenState is the TCP state code for LISTEN in /proc/net/tcp.
const listenState = "0A"

// Holder is one process holding a LISTEN socket.
type Holder struct {
	PID     int
	Cmdline string
	Cwd     string
}

// Ports returns the sorted LISTEN ports held by pid and its descendants. The
// second result is false when this platform cannot answer, which lets callers
// print unknown rather than none.
func Ports(pid int) ([]int, bool) {
	return readPorts(procRoot, pid)
}

// Holders returns every process holding a LISTEN socket on port, ordered by
// pid. A platform that cannot answer yields no holders.
func Holders(port int) []Holder {
	return readHolders(procRoot, port)
}

func readPorts(root string, pid int) ([]int, bool) {
	listeners, ok := listenInodes(root)
	if !ok {
		return nil, false
	}
	seen := map[int]bool{}
	var ports []int
	for _, p := range treePids(root, pid) {
		for _, inode := range pidInodes(root, p) {
			port, listening := listeners[inode]
			if !listening || seen[port] {
				continue
			}
			seen[port] = true
			ports = append(ports, port)
		}
	}
	sort.Ints(ports)
	return ports, true
}

func readHolders(root string, port int) []Holder {
	listeners, ok := listenInodes(root)
	if !ok {
		return nil
	}
	wanted := map[string]bool{}
	for inode, listening := range listeners {
		if listening == port {
			wanted[inode] = true
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var holders []Holder
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		if !holdsAny(root, pid, wanted) {
			continue
		}
		holders = append(holders, Holder{
			PID:     pid,
			Cmdline: readCmdline(root, pid),
			Cwd:     readLink(filepath.Join(root, strconv.Itoa(pid), "cwd")),
		})
	}
	sort.Slice(holders, func(i, j int) bool { return holders[i].PID < holders[j].PID })
	return holders
}

// listenInodes maps socket inode to local port for every LISTEN entry in
// /proc/net/tcp and /proc/net/tcp6. The boolean is false when neither table
// could be read.
func listenInodes(root string) (map[string]int, bool) {
	inodes := map[string]int{}
	read := false
	for _, table := range []string{"tcp", "tcp6"} {
		data, err := os.ReadFile(filepath.Join(root, "net", table))
		if err != nil {
			continue
		}
		read = true
		parseTCP(string(data), inodes)
	}
	return inodes, read
}

func parseTCP(table string, inodes map[string]int) {
	for _, line := range strings.Split(table, "\n") {
		fields := strings.Fields(line)
		// A row starts with "sl:"; the header does not.
		if len(fields) < 10 || !strings.HasSuffix(fields[0], ":") || fields[3] != listenState {
			continue
		}
		_, portHex, ok := strings.Cut(fields[1], ":")
		if !ok {
			continue
		}
		port, err := strconv.ParseUint(portHex, 16, 16)
		if err != nil {
			continue
		}
		inodes[fields[9]] = int(port)
	}
}

// treePids returns pid and its descendants, parents first. Cycles and
// unreadable directories are skipped.
func treePids(root string, pid int) []int {
	if pid <= 0 {
		return nil
	}
	pids := []int{pid}
	seen := map[int]bool{pid: true}
	for i := 0; i < len(pids); i++ {
		for _, child := range childPids(root, pids[i]) {
			if seen[child] {
				continue
			}
			seen[child] = true
			pids = append(pids, child)
		}
	}
	return pids
}

func childPids(root string, pid int) []int {
	path := filepath.Join(root, strconv.Itoa(pid), "task", strconv.Itoa(pid), "children")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var pids []int
	for _, field := range strings.Fields(string(data)) {
		child, err := strconv.Atoi(field)
		if err != nil || child <= 0 {
			continue
		}
		pids = append(pids, child)
	}
	return pids
}

func pidInodes(root string, pid int) []string {
	fdDir := filepath.Join(root, strconv.Itoa(pid), "fd")
	entries, err := os.ReadDir(fdDir)
	if err != nil {
		return nil
	}
	var inodes []string
	for _, entry := range entries {
		inode, ok := socketInode(readLink(filepath.Join(fdDir, entry.Name())))
		if ok {
			inodes = append(inodes, inode)
		}
	}
	return inodes
}

func holdsAny(root string, pid int, wanted map[string]bool) bool {
	for _, inode := range pidInodes(root, pid) {
		if wanted[inode] {
			return true
		}
	}
	return false
}

// socketInode extracts n from a "socket:[n]" link target.
func socketInode(link string) (string, bool) {
	rest, ok := strings.CutPrefix(link, "socket:[")
	if !ok {
		return "", false
	}
	rest, ok = strings.CutSuffix(rest, "]")
	if !ok || rest == "" {
		return "", false
	}
	return rest, true
}

func readCmdline(root string, pid int) string {
	data, err := os.ReadFile(filepath.Join(root, strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return ""
	}
	args := strings.Split(string(data), "\x00")
	for len(args) > 0 && args[len(args)-1] == "" {
		args = args[:len(args)-1]
	}
	return strings.Join(args, " ")
}

func readLink(path string) string {
	target, err := os.Readlink(path)
	if err != nil {
		return ""
	}
	return target
}

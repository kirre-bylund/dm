package devenv

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// writeDecl writes src as .dm/dev.kdl under root and returns root.
func writeDecl(t *testing.T, root, src string) string {
	t.Helper()
	dir := filepath.Join(root, ".dm")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dev.kdl"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// real resolves symlinks so two spellings of one directory compare equal.
func real(t *testing.T, path string) string {
	t.Helper()
	got, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestLoadSample(t *testing.T) {
	root := writeDecl(t, t.TempDir(), `default-task "dev"

task "dev" {
    cmd "npm run dev"
    cwd "web"
    timeout "90s"
    ready { port 3000 127.0.0.1 }
    stop {
        signal "term"
        timeout "3s"
    }
}

task "api" {
    cmd "go run ./cmd/api"
    ready { http "http://127.0.0.1:9999/ready" }
}

task "worker" {
    cmd "node worker.js"
    ready { delay "2s" }
}
`)
	f, dir, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if want := real(t, root); dir != want {
		t.Errorf("Load dir = %q, want %q", dir, want)
	}
	want := File{
		Default: "dev",
		Tasks: []Task{
			{
				Name:    "dev",
				Cmd:     "npm run dev",
				Cwd:     filepath.Join(dir, "web"),
				Ready:   Ready{Kind: ReadyPort, Port: 3000, Host: "127.0.0.1"},
				Timeout: 90 * time.Second,
				Stop:    Stop{Signal: "SIGTERM", Grace: 3 * time.Second},
			},
			{
				Name:    "api",
				Cmd:     "go run ./cmd/api",
				Cwd:     dir,
				Ready:   Ready{Kind: ReadyHTTP, URL: "http://127.0.0.1:9999/ready"},
				Timeout: defaultTimeout,
				Stop:    Stop{Signal: defaultSignal, Grace: defaultGrace},
			},
			{
				Name:    "worker",
				Cmd:     "node worker.js",
				Cwd:     dir,
				Ready:   Ready{Kind: ReadyDelay, Delay: 2 * time.Second},
				Timeout: defaultTimeout,
				Stop:    Stop{Signal: defaultSignal, Grace: defaultGrace},
			},
		},
	}
	if !reflect.DeepEqual(f, want) {
		t.Errorf("Load = %#v, want %#v", f, want)
	}
}

func TestLoadWalksUp(t *testing.T) {
	root := writeDecl(t, t.TempDir(), `task "dev" { cmd "x" }`+"\n")
	deep := filepath.Join(root, "a", "b", "c")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	f, dir, err := Load(deep)
	if err != nil {
		t.Fatalf("Load(%q): %v", deep, err)
	}
	if want := real(t, root); dir != want {
		t.Errorf("Load dir = %q, want the repo directory %q", dir, want)
	}
	if len(f.Tasks) != 1 {
		t.Fatalf("Load read %d tasks, want 1", len(f.Tasks))
	}
	// The default cwd is the directory that holds .dm, not the caller's.
	if want := dir; f.Tasks[0].Cwd != want {
		t.Errorf("task cwd = %q, want %q", f.Tasks[0].Cwd, want)
	}
}

func TestLoadNotExist(t *testing.T) {
	_, _, err := Load(t.TempDir())
	if err == nil {
		t.Fatal("Load with no declaration returned no error")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Load error = %v, want it to wrap os.ErrNotExist", err)
	}
	if !strings.Contains(err.Error(), FilePath) {
		t.Errorf("Load error = %q, want it to name %s", err, FilePath)
	}
}

func TestLoadNamesTheFailingLine(t *testing.T) {
	root := writeDecl(t, t.TempDir(), "task \"dev\" {\n    cmd \"x\"\n    nope \"y\"\n}\n")
	_, _, err := Load(root)
	if err == nil {
		t.Fatal("Load with an unknown node returned no error")
	}
	for _, want := range []string{"dev.kdl", "line 3", "nope"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Load error = %q, want it to contain %q", err, want)
		}
	}
}

func TestDefaults(t *testing.T) {
	root := writeDecl(t, t.TempDir(), `task "dev" { cmd "npm run dev" }`+"\n")
	f, dir, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got := f.Tasks[0]
	want := Task{
		Name:    "dev",
		Cmd:     "npm run dev",
		Cwd:     dir,
		Ready:   Ready{Kind: ReadyPane},
		Timeout: 60 * time.Second,
		Stop:    Stop{Signal: "SIGTERM", Grace: 5 * time.Second},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("task = %#v, want %#v", got, want)
	}
	if f.Default != "" {
		t.Errorf("Default = %q, want empty", f.Default)
	}
}

func TestCommands(t *testing.T) {
	root := writeDecl(t, t.TempDir(), `task "dev" { cmd "npm run dev -- --port 3000" }`+"\n")
	f, _, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []string{"sh", "-c", "npm run dev -- --port 3000"}
	if got := f.Tasks[0].Command(); !reflect.DeepEqual(got, want) {
		t.Errorf("Command = %q, want %q", got, want)
	}
}

func TestSignals(t *testing.T) {
	for decl, want := range map[string]string{
		"TERM":    "SIGTERM",
		"SIGTERM": "SIGTERM",
		"int":     "SIGINT",
		"hup":     "SIGHUP",
		"SIGQUIT": "SIGQUIT",
		"KILL":    "SIGKILL",
	} {
		src := "task \"dev\" {\n    cmd \"x\"\n    stop { signal \"" + decl + "\" }\n}\n"
		f, _, err := Load(writeDecl(t, t.TempDir(), src))
		if err != nil {
			t.Errorf("signal %q: %v", decl, err)
			continue
		}
		if got := f.Tasks[0].Stop.Signal; got != want {
			t.Errorf("signal %q = %q, want %q", decl, got, want)
		}
	}
}

func TestValidation(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{
			name: "a task with no cmd",
			src:  "task \"dev\" {\n}\n",
			want: []string{"line 1", `task "dev" declares no cmd`},
		},
		{
			name: "a task with no name",
			src:  "task {\n    cmd \"x\"\n}\n",
			want: []string{"line 1", "task needs one name"},
		},
		{
			name: "a task declared twice",
			src:  "task \"dev\" { cmd \"x\" }\ntask \"dev\" { cmd \"y\" }\n",
			want: []string{"line 2", `task "dev" is declared twice`},
		},
		{
			name: "an unknown node",
			src:  "nope \"x\"\n",
			want: []string{"line 1", `unknown node "nope"`},
		},
		{
			name: "an unknown node in a task",
			src:  "task \"dev\" {\n    cmd \"x\"\n    nope \"y\"\n}\n",
			want: []string{"line 3", `no node "nope"`},
		},
		{
			name: "an unknown node in ready",
			src:  "task \"dev\" {\n    cmd \"x\"\n    ready { wait 2 }\n}\n",
			want: []string{"line 3", `ready has no node "wait"`},
		},
		{
			name: "ready with two kinds",
			src:  "task \"dev\" {\n    cmd \"x\"\n    ready {\n        port 3000\n        delay \"2s\"\n    }\n}\n",
			want: []string{"line 5", "ready declares"},
		},
		{
			name: "an empty ready block",
			src:  "task \"dev\" {\n    cmd \"x\"\n    ready { }\n}\n",
			want: []string{"line 3", "ready is empty"},
		},
		{
			name: "ready given a value",
			src:  "task \"dev\" {\n    cmd \"x\"\n    ready \"port 3000\"\n}\n",
			want: []string{"line 3", "ready takes a block"},
		},
		{
			name: "http with no URL",
			src:  "task \"dev\" {\n    cmd \"x\"\n    ready { http \"\" }\n}\n",
			want: []string{"line 3", "http needs a URL"},
		},
		{
			name: "http with no value",
			src:  "task \"dev\" {\n    cmd \"x\"\n    ready { http }\n}\n",
			want: []string{"line 3", `"http" needs one value`},
		},
		{
			name: "a port that is not a number",
			src:  "task \"dev\" {\n    cmd \"x\"\n    ready { port http }\n}\n",
			want: []string{"line 3", `port "http" is not a number`},
		},
		{
			name: "a port outside the range",
			src:  "task \"dev\" {\n    cmd \"x\"\n    ready { port 70000 }\n}\n",
			want: []string{"line 3", "outside 1-65535"},
		},
		{
			name: "a timeout that is not a duration",
			src:  "task \"dev\" {\n    cmd \"x\"\n    timeout \"soon\"\n}\n",
			want: []string{"line 3", `"timeout" "soon"`},
		},
		{
			name: "a negative duration",
			src:  "task \"dev\" {\n    cmd \"x\"\n    timeout \"-1s\"\n}\n",
			want: []string{"line 3", "is negative"},
		},
		{
			name: "a signal dm cannot send",
			src:  "task \"dev\" {\n    cmd \"x\"\n    stop { signal \"SIGUSR1\" }\n}\n",
			want: []string{"line 3", `signal "SIGUSR1"`},
		},
		{
			name: "a stop node with an unknown child",
			src:  "task \"dev\" {\n    cmd \"x\"\n    stop { wait \"1s\" }\n}\n",
			want: []string{"line 3", `stop has no node "wait"`},
		},
		{
			name: "a node declared twice in a task",
			src:  "task \"dev\" {\n    cmd \"x\"\n    cwd \".\"\n    cwd \".\"\n}\n",
			want: []string{"line 4", `declares "cwd" twice`},
		},
		{
			name: "default-task naming no task",
			src:  "default-task \"serve\"\ntask \"dev\" { cmd \"x\" }\n",
			want: []string{"line 1", `default-task "serve" names no task`},
		},
		{
			name: "default-task declared twice",
			src:  "default-task \"dev\"\ndefault-task \"dev\"\ntask \"dev\" { cmd \"x\" }\n",
			want: []string{"line 2", "default-task is declared twice"},
		},
		{
			name: "default-task with no value",
			src:  "default-task\ntask \"dev\" { cmd \"x\" }\n",
			want: []string{"line 1", `"default-task" needs one value`},
		},
		{
			name: "a stray attribute",
			src:  "task \"dev\" {\n    cmd \"x\" timeout=\"5s\"\n}\n",
			want: []string{"line 2", `carries "="`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := writeDecl(t, t.TempDir(), tt.src)
			_, _, err := Load(root)
			if err == nil {
				t.Fatalf("Load(%q) returned no error", tt.src)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Load(%q) error = %q, want it to contain %q", tt.src, err, want)
				}
			}
		})
	}
}

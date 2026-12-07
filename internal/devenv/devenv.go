package devenv

import "time"

// File is one .dm/dev.kdl: the task `dm dev up` starts with no argument, and
// the tasks the file declares.
type File struct {
	// Default is the task default-task names. Empty when the file names none.
	Default string
	// Tasks is the declared tasks, in file order.
	Tasks []Task
}

// Task is one declared dev command.
type Task struct {
	// Name is the task's name, unique in its file.
	Name string
	// Cmd is the command line, shell text rather than an argv.
	Cmd string
	// Cwd is the directory the command runs in, resolved against the directory
	// that holds .dm/dev.kdl.
	Cwd string
	// Ready is how dm tells the task is up.
	Ready Ready
	// Timeout is the readiness budget.
	Timeout time.Duration
	// Stop is how dm ends the task.
	Stop Stop
}

// Command returns the argv that runs the task: sh and its command line, because
// a dev command is a command line and not an argv. The schema holds the choice,
// so every caller runs a task the same way.
func (t Task) Command() []string { return []string{"sh", "-c", t.Cmd} }

// The ready kinds. An absent ready block leaves Kind empty, and the task counts
// as up when its pane starts.
const (
	ReadyPane  = ""
	ReadyPort  = "port"
	ReadyHTTP  = "http"
	ReadyDelay = "delay"
)

// Ready is how dm tells a task is up.
type Ready struct {
	// Kind is one of the ready kinds.
	Kind string
	// Port is the port to dial for ReadyPort.
	Port int
	// Host is the host to dial for ReadyPort. Empty dials loopback.
	Host string
	// URL is the address to GET for ReadyHTTP.
	URL string
	// Delay is how long to wait for ReadyDelay.
	Delay time.Duration
}

// Stop is how dm ends a task.
type Stop struct {
	// Signal is the signal that asks the process tree to exit, in its SIG form.
	Signal string
	// Grace is how long the tree has before SIGKILL.
	Grace time.Duration
}

// taskDefaults are the settings a task that declares nothing gets.
const (
	defaultCwd     = "."
	defaultTimeout = 60 * time.Second
	defaultSignal  = "SIGTERM"
	defaultGrace   = 5 * time.Second
)

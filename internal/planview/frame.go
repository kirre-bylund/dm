package planview

import (
	"os/exec"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// View clamps the frame to the terminal. A frame one line taller than the
// screen scrolls the alt screen and pushes the header off the top, and the
// operator then loses the counts they were reading. The clamp is the guarantee:
// the renderer may be wrong about its budget, the frame still fits.
func (m viewModel) View() string {
	if m.width <= 0 || m.height <= 0 {
		return m.render()
	}
	return lipgloss.NewStyle().MaxWidth(m.width).MaxHeight(m.height).Render(m.render())
}

// The program bridge. run.go builds a tea.Program from both models, and
// run.go is run-port's file: until that loop is on the runtime, the models must
// answer the program's three calls. This is the only place in the package's
// renderers that imports the program's package; run-port deletes this block
// with the program, and the lipgloss clamp above with it.
//
// What the models themselves expose is runtime native: a decoded Key goes in
// through update, deferred work comes back as a fleetCmd, and the frame is
// segment rows that fill a Screen.

// Init starts the fleet's first read and its tick.
func (m fleetViewModel) Init() tea.Cmd {
	return tea.Batch(m.refresh().tea(), tick(m.interval))
}

// Update applies one program message. Window size and keys are the program's
// own spelling of the size and the decoded key the runtime loop will pass.
func (m fleetViewModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.sizePlan()
		return m, nil
	case tea.KeyMsg:
		if m.plan != nil && m.focus == "plan" {
			return m, m.planKey(msg)
		}
		return m, tea.Batch(m.teas(m.key(Key{Name: msg.String()}))...)
	case tickMsg:
		next, cmds := m.onTick()
		out := next.teas(cmds)
		return next, tea.Batch(append(out, tick(next.interval))...)
	}
	next, cmds := m.update(msg)
	return next, tea.Batch(next.teas(cmds)...)
}

// planKey routes one program key to the open plan while it holds the focus. The
// plan pane is a whole bubbletea view and takes every key it can use except the
// two that move between the panes.
func (m *fleetViewModel) planKey(msg tea.KeyMsg) tea.Cmd {
	p := m.plan
	switch msg.String() {
	case "tab":
		m.focus = "fleet"
		return nil
	case "esc":
		if m.planAtRest() {
			m.closePlan()
			// The preview comes back the moment the split closes, not on the tick.
			return m.refresh().tea()
		}
	}
	next, cmd := p.Update(msg)
	*p = next.(viewModel)
	return cmd
}

// teas turns the fleet's commands into the program's, dropping the empty ones.
func (m fleetViewModel) teas(cmds []fleetCmd) []tea.Cmd {
	out := make([]tea.Cmd, 0, len(cmds))
	for _, c := range cmds {
		if t := c.tea(); t != nil {
			out = append(out, t)
		}
	}
	return out
}

// tea is one fleet command as the program runs it: a quit, a program on the
// terminal, or a read whose answer comes back as a fleetEvent.
func (c fleetCmd) tea() tea.Cmd {
	switch {
	case c.quit:
		return tea.Quit
	case c.exec != nil:
		proc := *c.exec
		cmd := exec.Command(proc.args[0], proc.args[1:]...)
		cmd.Dir = proc.dir
		return tea.ExecProcess(cmd, func(err error) tea.Msg {
			if err != nil {
				return fleetNoticeMsg{text: proc.errorLabel, err: err}
			}
			return fleetNoticeMsg{text: proc.doneText}
		})
	case c.read != nil:
		read := c.read
		return func() tea.Msg { return read() }
	}
	return nil
}

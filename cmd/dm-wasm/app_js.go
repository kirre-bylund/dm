//go:build js && wasm

package main

import (
	"net"
	"os"
	"syscall/js"
	"time"

	"dm/internal/client"
	"dm/internal/keymap"
	"dm/internal/lesson"
	"dm/internal/theme"
	"dm/internal/websession"
)

// app holds the page's wiring in one place: the queues the page fills, the
// bridge it reads, the session on the other end of the pipe, and the lesson
// every event advances.
type app struct {
	size   *sizer
	out    *bridge
	keys   chan []byte
	winch  chan os.Signal
	events chan map[string]any
	l      *lesson.Lesson
	hand   *handover
	sess   *websession.Session
}

// newApp builds the wiring and opens the page with the hub. The hub comes
// first, so the page can name the track it plays and say it is resuming before
// any step is drawn.
func newApp() *app {
	a := &app{
		size:   &sizer{cols: 100, rows: 30},
		out:    &bridge{},
		keys:   make(chan []byte, 64),
		winch:  make(chan os.Signal, 1),
		events: make(chan map[string]any, 64),
	}
	// The saved record decides the track and the step. It is hostile input:
	// resumePlan answers the first track's first step for anything it cannot
	// trust.
	track, resumeAt := resumePlan(savedRaw())
	a.l = lesson.Start(track)
	a.hand = &handover{busy: resumeAt > 0}
	pushEvent(a.events, map[string]any{
		"type": "lesson.tracks", "tracks": trackList(track.ID),
		"resumeAt": resumeAt, "resuming": resumeAt > 0,
	})
	// A boot that resumes draws no step: the fast forward draws the one the
	// person reloaded on.
	if resumeAt == 0 {
		if _, step, ok := a.l.Current(); ok {
			pushEvent(a.events, stepEvent("lesson.step", a.l, step))
		}
	}
	a.start(resumeAt)
	return a
}

// forward is the one event sink: the session and the client both report here.
func (a *app) forward(ev map[string]any) { report(a.events, a.l, a.hand, ev) }

// start opens the screen and starts the session, the client and the four
// goroutines that read them.
func (a *app) start(resumeAt int) {
	// The prologue Run writes on a real machine: the alternate screen, a
	// hidden cursor, a clear, and the mouse modes, without which the rail is
	// never sent a click. Attach owns no terminal, so the harness opens the
	// screen it draws on.
	_, _ = a.out.Write([]byte("\x1b[?1049h\x1b[?25l\x1b[2J\x1b[H"))
	_, _ = a.out.Write([]byte("\x1b[?1000h\x1b[?1002h\x1b[?1003h\x1b[?1006h\x1b[?2004h"))

	clientConn, serverConn := net.Pipe()
	a.sess = websession.New(a.size.get, a.forward, serverConn)
	go a.sess.Serve()
	go a.attach(clientConn)
	go drainEvents(a.out, a.events)
	if resumeAt > 0 {
		// The keys queue while the client attaches, so the first read loses
		// nothing.
		go resume(a.keys, a.l, a.hand, a.events, resumeAt)
	}
	go a.ladder()
}

// attach runs the shipped client on the page's pipe until it returns.
func (a *app) attach(conn net.Conn) {
	// A browser page has no COLORTERM to detect: the canvas is 24-bit, so the
	// harness names the depth instead of guessing it from an empty
	// environment.
	depth := theme.TrueColor
	h := client.Harness{
		Conn: conn, Out: a.out, Keys: a.keys, Winch: a.winch,
		Size: a.size.get, Session: "spike", Depth: &depth,
		// A tab has no filesystem, so the built-in keymap is the whole
		// config. The file load would toast a missing home directory on the
		// front door.
		Keymap:    keymap.LoadDefault(),
		Clipboard: a.out.clipboard,
		OnEvent:   a.clientEvent,
	}
	_, _ = client.Attach(h)
}

// clientEvent is one client event as the page and the lesson see it.
func (a *app) clientEvent(e client.Event) {
	ev := map[string]any{"type": e.Type}
	if e.Name != "" {
		ev["name"] = e.Name
	}
	if e.Type == "state" {
		ev["panes"] = e.Panes
		ev["focus"] = e.Focus
		ev["rail"] = e.Rail
		ev["zoom"] = e.Zoom
		ev["sync"] = e.Sync
	}
	a.forward(ev)
}

// ladder is the tour's one timer, reporting each rung once per step. The page
// draws what it hears. It waits while the fast forward owns the card, so a
// step it is replaying is not offered help.
func (a *app) ladder() {
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	last := lesson.NoHelp
	lastStep := -1
	for now := range t.C {
		if a.hand.running() {
			continue
		}
		level := a.l.Ladder(now)
		at, step, ok := a.l.Current()
		if !ok {
			continue
		}
		if at != lastStep {
			// A new step climbs on its own clock: the rung the last step
			// reached says nothing about this one.
			lastStep, last = at, lesson.NoHelp
		}
		if level == last {
			continue
		}
		last = level
		if level < lesson.Hint {
			// The bottom rung is not help: a step that has just arrived has
			// not stalled, so its hint stays back.
			continue
		}
		pushEvent(a.events, map[string]any{
			"type": "lesson.hint", "index": at + 1, "level": int(level),
			"hint": step.Hint,
		})
	}
}

// api is the page's one global: the tour's four calls and the page's seven.
func (a *app) api() map[string]any {
	api := a.lessonAPI()
	for name, fn := range a.pageAPI() {
		api[name] = fn
	}
	return api
}

// lessonAPI is the calls that move the tour: which tracks exist, which one to
// play, a restart from the first step, and show me.
func (a *app) lessonAPI() map[string]any {
	return map[string]any{
		"showMe": js.FuncOf(func(_ js.Value, _ []js.Value) any {
			// Show me presses the keys through the same channel the page types
			// on, one at a time, so the caps light and the step advances the
			// way it does for a person.
			pressed := a.l.Keys()
			go func() {
				for _, k := range pressed {
					select {
					case a.keys <- []byte(k.Bytes):
					case <-time.After(time.Second):
					}
					time.Sleep(keyGap)
				}
			}()
			return nil
		}),
		"tracks": js.FuncOf(func(_ js.Value, _ []js.Value) any {
			// The hub's content, from the same list the boot event carries, so
			// the API and the page cannot disagree about a track.
			return js.ValueOf(trackList(a.l.Track().ID))
		}),
		"pick": js.FuncOf(func(_ js.Value, args []js.Value) any {
			// A track switch starts from a clean session: the choice is saved
			// with no step, and the reload boots the new track at its first
			// step. A name no track answers changes nothing.
			if len(args) == 0 {
				return nil
			}
			id := args[0].String()
			if _, ok := lookupTrack(id); !ok {
				return nil
			}
			// Nothing still running may write a step back: the reload boots
			// the track the record names.
			a.hand.halt()
			saveProgress(progress{Track: id})
			reload()
			return nil
		}),
		"restart": js.FuncOf(func(_ js.Value, _ []js.Value) any {
			// A restart keeps the track and clears its step.
			a.hand.halt()
			clearStep(a.l)
			reload()
			return nil
		}),
	}
}

// pageAPI is the channels the page fills and the answers it reads back.
func (a *app) pageAPI() map[string]any {
	return map[string]any{
		"onOutput": js.FuncOf(func(_ js.Value, args []js.Value) any {
			a.out.attachOut(args[0])
			return nil
		}),
		"input": js.FuncOf(func(_ js.Value, args []js.Value) any {
			select {
			case a.keys <- []byte(args[0].String()):
			default: // a page that types faster than the client reads
			}
			return nil
		}),
		"onClipboard": js.FuncOf(func(_ js.Value, args []js.Value) any {
			a.out.setClipboard(args[0])
			return nil
		}),
		"onEvent": js.FuncOf(func(_ js.Value, args []js.Value) any {
			a.out.attachEvents(args[0])
			return nil
		}),
		"last": js.FuncOf(func(_ js.Value, _ []js.Value) any {
			return a.sess.LastRequest()
		}),
		"theme": js.FuncOf(func(_ js.Value, _ []js.Value) any {
			return js.ValueOf(themeValue(theme.DefaultTheme()))
		}),
		"resize": js.FuncOf(func(_ js.Value, args []js.Value) any {
			a.size.set(args[0].Int(), args[1].Int())
			select {
			case a.winch <- resizeSignal{}:
			default:
			}
			return nil
		}),
	}
}

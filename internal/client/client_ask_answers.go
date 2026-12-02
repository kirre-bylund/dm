package client

// The ask's answer state: the cursor, the picks and the texts one question
// holds, and the send that hands the whole set to the daemon.

import (
	"encoding/json"
	"strings"

	"dm/internal/ask"
	"dm/internal/wire"
)

// reset sizes the per-question state to the ask's questions and clears every
// answer, so a fresh ask never inherits another ask's picks.
func (v *askView) reset() {
	n := len(v.ask.Questions)
	v.q = 0
	v.sel = make([]int, n)
	v.pick = make([]int, n)
	v.multi = make([][]bool, n)
	v.texts = make([]string, n)
	v.notes = make([]string, n)
	v.noteRow = make([]int, n)
	for i, q := range v.ask.Questions {
		v.pick[i] = -1
		v.noteRow[i] = -1
		v.multi[i] = make([]bool, len(q.Options))
	}
	v.top = 0
	v.helpTop = 0
	v.note = ""
	v.pending = false
}

// question is the question on screen.
func (v *askView) question() wire.AskQuestion {
	if v.q < 0 || v.q >= len(v.ask.Questions) {
		return wire.AskQuestion{}
	}
	return v.ask.Questions[v.q]
}

// choices is how many rows the cursor can sit on: every option, plus the
// trailing typed row on a single-select question.
func (v *askView) choices(q wire.AskQuestion) int {
	n := len(q.Options)
	if !q.MultiSelect {
		n++
	}
	return n
}

// answered reports whether a question carries a complete answer. A
// multi-select question needs one pick or custom text; a single-select one
// needs exactly one of them.
func (v *askView) answered(i int) bool {
	if i < 0 || i >= len(v.ask.Questions) {
		return false
	}
	if v.texts[i] != "" {
		return true
	}
	q := v.ask.Questions[i]
	if q.MultiSelect {
		for _, on := range v.multi[i] {
			if on {
				return true
			}
		}
		return false
	}
	return v.pick[i] >= 0
}

// allAnswered reports whether every question carries an answer, the daemon's
// all-or-nothing rule said before the send.
func (v *askView) allAnswered() bool {
	for i := range v.ask.Questions {
		if !v.answered(i) {
			return false
		}
	}
	return true
}

// move steps the cursor by d rows and keeps the screen on it.
func (v *askView) move(d int) {
	q := v.question()
	n := v.choices(q)
	if n == 0 {
		return
	}
	v.sel[v.q] += d
	if v.sel[v.q] < 0 {
		v.sel[v.q] = 0
	}
	if v.sel[v.q] >= n {
		v.sel[v.q] = n - 1
	}
	// The detail belongs to the hovered option, so it starts at its top.
	v.helpTop = 0
}

// askChoose is the pick key: it sets a single-select answer, or toggles one row
// of a multi-select answer. On the typed row it opens the answer prompt.
func (t *tui) askChoose(row int) {
	v := t.ask
	if v == nil {
		return
	}
	q := v.question()
	if row < 0 || row >= v.choices(q) {
		return
	}
	// The detail belongs to the hovered option, so it starts at its top.
	v.helpTop = 0
	if row == len(q.Options) && !q.MultiSelect {
		t.openAskPrompt()
		return
	}
	if q.MultiSelect {
		v.multi[v.q][row] = !v.multi[v.q][row]
		return
	}
	v.pick[v.q] = row
	v.texts[v.q] = ""
	t.dirty = true
}

// askPick is the digit key: it picks the option the digit names, on a
// single-select question or a multi-select one alike.
func (t *tui) askPick(n int) {
	v := t.ask
	if v == nil {
		return
	}
	q := v.question()
	if n < 0 || n >= len(q.Options) {
		return
	}
	v.sel[v.q] = n
	t.askChoose(n)
}

// openAskPrompt opens the client's input prompt on the current question, so a
// custom answer is typed with the same editor every other prompt uses.
func (t *tui) openAskPrompt() {
	v := t.ask
	if v == nil || t.readOnly {
		return
	}
	t.openRenamePromptFor(askPromptKind, v.id, v.texts[v.q])
}

// setAskText lands the answer prompt's draft on the open question and gives the
// keyboard back to the float.
func (t *tui) setAskText(i int, text string) {
	v := t.ask
	if v == nil || i < 0 || i >= len(v.texts) {
		return
	}
	text = strings.TrimSpace(text)
	v.texts[i] = text
	if text != "" {
		v.pick[i] = -1
	}
	v.note = ""
	if t.snap != nil {
		v.fit(t.snap, t.theme())
	}
	t.dirty = true
}

// askNote opens the input prompt on the note for the option under the cursor.
// The note rides the question's answer item, so nothing here reaches the store
// before the send. n names the next question, so the note key is its shifted
// form.
func (t *tui) askNote() {
	v := t.ask
	if v == nil || t.readOnly || len(v.notes) == 0 {
		return
	}
	if v.sel[v.q] >= len(v.question().Options) {
		// The typed row is no option: a note belongs to one.
		return
	}
	t.openRenamePromptFor(askNoteKind, v.id, v.notes[v.q])
}

// setAskNote lands the note prompt's draft on the question under it. The note
// is drawn under the option the cursor was on, and an empty draft clears it.
func (t *tui) setAskNote(i int, text string) {
	v := t.ask
	if v == nil || i < 0 || i >= len(v.notes) {
		return
	}
	text = strings.TrimSpace(text)
	v.notes[i] = text
	if text == "" {
		v.noteRow[i] = -1
	} else {
		v.noteRow[i] = v.sel[i]
	}
	if t.snap != nil {
		v.fit(t.snap, t.theme())
	}
	t.dirty = true
}

// askSubmit sends the answers and waits for the daemon's verdict. A refused
// answer keeps the float open with the code on it; the daemon pushes a snapshot
// on success and the next sync closes the float.
func (t *tui) askSubmit() {
	v := t.ask
	if v == nil || v.pending || t.readOnly {
		return
	}
	if !v.allAnswered() {
		v.note = "answer every question first"
		t.dirty = true
		return
	}
	items := make([]ask.Item, len(v.ask.Questions))
	for i, q := range v.ask.Questions {
		it := ask.Item{QuestionIndex: i, Notes: v.notes[i]}
		if q.MultiSelect {
			for j, on := range v.multi[i] {
				if on {
					it.OptionIndexes = append(it.OptionIndexes, j)
				}
			}
			it.Text = v.texts[i]
		} else if v.texts[i] != "" {
			it.Text = v.texts[i]
		} else {
			it.OptionIndexes = []int{v.pick[i]}
		}
		items[i] = it
	}
	t.sendAskAnswer(ask.AnswerReq{Items: items})
}

// askDecline answers the ask with cancel, the same call Esc makes in the
// terminal dialog this replaces.
func (t *tui) askDecline() {
	if t.ask == nil || t.ask.pending || t.readOnly {
		return
	}
	t.sendAskAnswer(ask.AnswerReq{Cancel: true})
}

// dismissAsk puts the float down and remembers the id, so a listed ask this
// client has finished with cannot reopen on the next snapshot. The case that
// matters: an ask answered on another surface stays listed until its owner
// closes it, and an owner that died never will.
func (t *tui) dismissAsk() {
	if t.ask == nil {
		return
	}
	t.askClosed = t.ask.id
	t.askHidden = ""
	t.closeAskFloat()
}

// sendAskAnswer puts one answer on the wire and marks the float as waiting. A
// session with no connection keeps the float and says so.
func (t *tui) sendAskAnswer(req ask.AnswerReq) {
	v := t.ask
	if v == nil {
		return
	}
	body, err := json.Marshal(req)
	if err != nil {
		v.note = err.Error()
		t.dirty = true
		return
	}
	v.pending = true
	v.note = "sending"
	t.dirty = true
	if t.conn == nil {
		v.pending = false
		v.note = "not connected"
		return
	}
	t.askAnswerID++
	_ = t.conn.Send(wire.Msg{
		Type: "req", Action: "ask-answer", Target: v.id,
		ID: t.askAnswerID, Res: body,
	})
}

// takeAskAnswer reads the answer's reply. A refusal keeps the float open and
// shows the daemon's code; a success leaves the closing to the snapshot the
// daemon pushes.
func (t *tui) takeAskAnswer(m wire.Msg) {
	v := t.ask
	if v == nil || m.ID != t.askAnswerID {
		return
	}
	if m.OK {
		return
	}
	// The ask is settled or gone: there is nothing left to answer, so the
	// float leaves instead of showing a code the reader cannot clear.
	if strings.Contains(m.Error, "E_EXISTS") || strings.Contains(m.Error, "not_found") {
		t.dismissAsk()
		return
	}
	v.pending = false
	v.note = m.Error
	if t.askHidden == v.id {
		t.showAsk()
	}
	t.dirty = true
}

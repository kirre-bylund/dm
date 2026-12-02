/* global $, agoOf, applyReply, banner, disarm, el, fetchAPI, fleet, loadFleet, pane, runAction */
/* exported composePost, syncAsk */
/* eslint-disable no-unused-vars -- exported to the other classic scripts */

// askState is the form on screen: the ask it belongs to, one entry per
// question, the preview rows the reader opened, the refusal a refused answer
// left, and whether this page already answered it. It outlives a poll, so a
// reader's typing is not lost while the fleet refreshes.
let askState = null;

// openAskFor is the question set the fleet lists for one pane. The snapshot
// lists open asks only, so a settled ask leaves the fleet at once: this page
// can only tell it is over, never why.
function openAskFor(id) {
  const asks = (fleet && fleet.ask) || [];
  return asks.find((a) => a.pane === id) || null;
}

// syncAsk keeps the form in step with the fleet. A poll that changes no ask
// repaints nothing but the send control, so an open preview and a typed half
// answer stay put.
function syncAsk() {
  if (!pane) {
    askState = null;
    paintAsk();
    return;
  }
  const a = openAskFor(pane.id);
  if (!a) {
    // The ask left the fleet: this page's own answer settled it, or another
    // client answered it, or the agent withdrew it. A reader with words typed
    // keeps them on screen, frozen, rather than losing them to a form that
    // vanishes under their hands.
    if (askState && !askState.done && askDirty(askState)) {
      if (!askState.settled) {
        askState.settled = true;
        paintAsk();
      }
      return;
    }
    askState = null;
    paintAsk();
    return;
  }
  const ro = !!(fleet && fleet.readOnly);
  if (!askState || askState.id !== a.id) {
    askState = {
      id: a.id,
      ask: a,
      entries: (a.questions || []).map(() => ({ picks: [], text: "", note: "", open: new Set() })),
      err: "",
      done: "",
      ro,
    };
    paintAsk();
    return;
  }
  askState.ask = a;
  if (askState.ro !== ro) {
    askState.ro = ro;
    paintAsk();
    return;
  }
  refreshAskSend();
}

// askDirty reports whether the reader has given the form anything, a pick, a
// typed answer or a note. An untouched form can be taken away; a filled one
// cannot, because what is in it exists nowhere else.
function askDirty(at) {
  return at.entries.some((e) => e.picks.length > 0 || e.text.trim() !== "" || e.note.trim() !== "");
}

// askAnswered is the daemon's rule for one question said out loud: a
// multi-select needs one pick or text, a single select needs exactly one of
// them. The send control is disabled until every question meets it.
function askAnswered(q, e) {
  const picks = e.picks.length;
  const text = e.text.trim() !== "";
  if (q.multiSelect) return picks > 0 || text;
  return (picks === 1) !== text;
}

function askComplete() {
  if (!askState) return false;
  const qs = askState.ask.questions || [];
  return qs.every((q, i) => askAnswered(q, askState.entries[i]));
}

// refreshAskSend settles the one control the answers gate.
function refreshAskSend() {
  const btn = $("ask-send");
  if (btn) btn.disabled = !askComplete();
}

// paintAsk rebuilds the form from the state on hand. It runs when the ask
// changes, when a refusal lands and when an answer settles, never on a poll
// that only moves the clock.
function paintAsk() {
  const box = $("ask");
  box.textContent = "";
  const a = askState && askState.ask;
  box.classList.toggle("show", !!a);
  if (!a) return;
  const wrap = el("div", "ask");
  wrap.classList.toggle("settled", !!askState.settled);
  const hd = el("div", "ask-hd");
  hd.append(el("b", "", "asks you"));
  hd.append(el("span", "", "a question"));
  hd.append(el("span", "ago", agoOf(a.at)));
  wrap.append(hd);
  (a.questions || []).forEach((q, i) => wrap.append(askQuestion(q, i)));
  if (askState.err) wrap.append(el("div", "ask-err", askState.err));
  if (askState.done) {
    wrap.append(el("div", "ask-done", askState.done));
  } else if (askState.settled) {
    wrap.append(el("div", "ask-gone", "this question is no longer open"));
    wrap.append(el("div", "ask-hint",
      "another client answered it, or the agent withdrew it. Your draft was not sent."));
  } else if (askState.ro) {
    wrap.append(el("div", "ask-hint", "read only: this question is answered at the desk"));
  } else {
    wrap.append(askControls());
  }
  box.append(wrap);
  refreshAskSend();
}

// askQuestion is one question's block: its header, its text, the options, and
// the field for something else.
function askQuestion(q, i) {
  const e = askState.entries[i];
  const block = el("div", "ask-q");
  block.append(el("div", "ask-qh", q.header || "question " + (i + 1)));
  block.append(el("div", "ask-qt", q.question));
  block.append(el("div", "ask-hint", q.multiSelect
    ? "pick any that apply, or type something else"
    : "pick one, or type something else"));
  const opts = el("div", "ask-opts");
  const input = el("input", "ask-text");
  input.type = "text";
  input.autocomplete = "off";
  input.autocapitalize = "off";
  input.spellcheck = false;
  input.placeholder = "something else";
  input.value = e.text;
  // A question this page may not answer, or one already settled, is a record of
  // what the reader typed, not a field to keep typing in.
  if (askState.done || askState.ro || askState.settled) input.readOnly = true;
  input.addEventListener("input", () => {
    e.text = input.value;
    // A single-select question takes one option or text, never both, so
    // typing clears the row the reader had picked.
    if (!q.multiSelect && e.text.trim() !== "" && e.picks.length > 0) {
      e.picks = [];
      for (const row of opts.children) {
        row.classList.remove("picked");
        row.setAttribute("aria-checked", "false");
        const tick = row.querySelector(".ask-tick");
        if (tick) tick.textContent = "\u25cb";
      }
    }
    refreshAskSend();
  });
  (q.options || []).forEach((o, j) => opts.append(askOption(q, i, o, j, input)));
  block.append(opts);
  block.append(input);
  // A read-only page carries no note field: the note is one of the controls a
  // reader at the desk owns, so it leaves with send and decline. A settled form
  // keeps the note the reader typed and offers no field to edit it in.
  if (!askState.ro && !askState.settled) block.append(askNote(i));
  else if (askState.settled && e.note.trim() !== "") block.append(el("div", "ask-hint", "note: " + e.note.trim()));
  return block;
}

// askNote is one question's note: the line that shows the note the model will
// read, and one input row under it. The note rides the answer item, so typing
// here never touches the send control: an answer gates send, a note never
// does. The line reads the trimmed note, because that is what the item sends.
function askNote(i) {
  const e = askState.entries[i];
  const box = el("div", "ask-notebox");
  const shown = el("div", "ask-note-shown");
  const input = el("input", "ask-note");
  input.type = "text";
  input.autocomplete = "off";
  input.autocapitalize = "off";
  input.spellcheck = false;
  input.placeholder = "note for this question";
  input.value = e.note;
  const paint = () => {
    const note = e.note.trim();
    shown.textContent = note ? "note: " + note : "";
    shown.hidden = note === "";
  };
  input.addEventListener("input", () => {
    e.note = input.value;
    paint();
  });
  paint();
  box.append(shown, input);
  return box;
}

// askOption is one choice. A row is the tap target that picks it; the preview
// is a button of its own inside the row, so reading it never picks anything.
function askOption(q, i, o, j, input) {
  const e = askState.entries[i];
  const picked = e.picks.includes(j);
  const row = el("div", "ask-opt");
  row.setAttribute("role", q.multiSelect ? "checkbox" : "radio");
  row.setAttribute("aria-checked", picked ? "true" : "false");
  // A question already answered or one this page may not answer is a list to
  // read, not a set of rows to tap.
  const live = !askState.done && !askState.ro && !askState.settled;
  if (live) row.setAttribute("tabindex", "0");
  row.classList.toggle("picked", picked);
  const line = el("div", "ask-line");
  line.append(el("span", "ask-tick", tickOf(q, picked)));
  line.append(el("span", "ask-label", o.label));
  row.append(line);
  if (o.description) row.append(el("div", "ask-desc", o.description));
  if (o.preview) {
    const open = e.open.has(j);
    const more = el("button", "ask-more", "preview");
    more.type = "button";
    more.setAttribute("aria-expanded", open ? "true" : "false");
    const pre = el("pre", "ask-preview", o.preview);
    pre.hidden = !open;
    more.addEventListener("click", (ev) => {
      ev.stopPropagation();
      if (e.open.has(j)) e.open.delete(j);
      else e.open.add(j);
      pre.hidden = !e.open.has(j);
      more.setAttribute("aria-expanded", pre.hidden ? "false" : "true");
    });
    row.append(more);
    row.append(pre);
  }
  const pick = () => {
    if (!live) return;
    if (q.multiSelect) {
      const at = e.picks.indexOf(j);
      const on = at < 0;
      if (on) e.picks.push(j);
      else e.picks.splice(at, 1);
      e.picks.sort((x, y) => x - y);
      row.classList.toggle("picked", on);
      row.setAttribute("aria-checked", on ? "true" : "false");
      row.querySelector(".ask-tick").textContent = tickOf(q, on);
    } else {
      // A second tap on the chosen row clears it, so nobody has to type text
      // to take back a pick.
      const was = e.picks.length === 1 && e.picks[0] === j;
      e.picks = was ? [] : [j];
      if (!was) {
        e.text = "";
        input.value = "";
      }
      for (const other of row.parentNode.children) {
        other.classList.remove("picked");
        other.setAttribute("aria-checked", "false");
        const tick = other.querySelector(".ask-tick");
        if (tick) tick.textContent = tickOf(q, false);
      }
      if (!was) {
        row.classList.add("picked");
        row.setAttribute("aria-checked", "true");
        row.querySelector(".ask-tick").textContent = tickOf(q, true);
      }
    }
    refreshAskSend();
  };
  if (live) {
    row.addEventListener("click", (ev) => {
      // Reading the preview is its own tap, not a pick of the row it sits in.
      if (ev.target.closest(".ask-more, .ask-preview")) return;
      pick();
    });
    row.addEventListener("keydown", (ev) => {
      if (ev.key !== "Enter" && ev.key !== " ") return;
      // The space is the pick here, not a scroll of the form.
      ev.preventDefault();
      pick();
    });
  }
  return row;
}

// tickOf is the mark a row wears: a box for a multi-select and a circle for a
// single one, open or filled.
function tickOf(q, on) {
  if (q.multiSelect) return on ? "\u2611" : "\u2610";
  return on ? "\u25cf" : "\u25cb";
}

// askControls is send and decline. Send stays disabled until every question is
// answered, because the daemon takes the answer all at once or not at all.
function askControls() {
  const box = el("div", "ask-controls");
  const send = el("button", "send", "send");
  send.type = "button";
  send.id = "ask-send";
  send.addEventListener("click", () => answerAsk(false));
  const no = el("button", "", "decline");
  no.type = "button";
  no.addEventListener("click", () => answerAsk(true));
  box.append(send, no);
  return box;
}

// answerAsk sends the form's two answers. A refusal keeps its code in the
// banner and in the form, and keeps every answer the reader gave; a success
// settles the form until the ask leaves the fleet.
async function answerAsk(cancel) {
  if (!askState) return;
  const at = askState;
  const answer = cancel ? { cancel: true } : { items: entriesOf(at) };
  let res;
  try {
    res = await fetchAPI("/api/action", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id: "ask-answer", target: at.ask.id, answer }),
    });
  } catch (e) {
    applyReply(() => banner("answer failed: " + e));
    return;
  }
  if (!res.ok) {
    const why = (await res.text()).trim();
    applyReply(() => {
      banner(why);
      if (askState === at) {
        at.err = why;
        paintAsk();
      }
    });
    return;
  }
  applyReply(() => {
    banner("");
    if (askState === at) {
      at.err = "";
      at.done = cancel ? "declined" : "answered";
      paintAsk();
    }
    loadFleet();
  });
}

// entriesOf turns the form's answers into the daemon's items: one per
// question, the picks and the custom text, and neither when the reader gave
// none of that kind. A note rides the item trimmed, and a blank one is left out
// whole, so an item with no note is the body the store already expects and the
// bridge prints no empty "user notes:" line.
function entriesOf(at) {
  return at.entries.map((e, i) => {
    const item = { questionIndex: i, optionIndexes: e.picks };
    const text = e.text.trim();
    if (text) item.text = text;
    const note = e.note.trim();
    if (note) item.notes = note;
    return item;
  });
}

function focusCompose() {
  const key = $("compose-key");
  key.scrollIntoView({ block: "center" });
  key.focus();
}

// composePost posts one box entry through msg-post, so a blocked lane is
// answered without typing into its pty.
async function composePost(ev) {
  ev.preventDefault();
  disarm();
  const key = $("compose-key").value.trim();
  const msg = $("compose-msg").value.trim();
  if (!key || !msg) {
    banner("the box wants a key and a message");
    focusCompose();
    return;
  }
  const res = await runAction({ id: "msg-post", key, state: $("compose-state").value, msg });
  if (res === null) return;
  applyReply(() => {
    $("compose-key").value = "";
    $("compose-msg").value = "";
  });
}


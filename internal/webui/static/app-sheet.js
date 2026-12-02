/* global $, applyReply, armed, banner, catalogue, closePane, el, fetchAPI, fleet, focusCompose, loadFleet, pane, paneHash, refreshPane, setPaneState, sheetOpen, sheetPending, sheetPushed, stateOf, target */
/* exported openSheet, renderPaneActions, renderPaneChrome, stopPane */
/* eslint-disable no-unused-vars -- exported to the other classic scripts */

// runAction sends one catalogue command. A refusal paints the daemon's message
// in the banner and changes nothing else; a success refreshes the fleet at
// once, so the page never waits for the poll to show what it just did.
async function runAction(body) {
  let res;
  try {
    res = await fetchAPI("/api/action", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  } catch (e) {
    applyReply(() => banner("action failed: " + e));
    return null;
  }
  if (!res.ok) {
    const refused = await res.text();
    applyReply(() => banner(refused));
    return null;
  }
  const text = await res.text();
  await applyReply(async () => {
    banner("");
    await loadFleet();
    refreshPane();
  });
  return text ? JSON.parse(text) : {};
}

// arm turns one button into its own question and freezes the request the
// question names. The confirmation sends that request exactly, so a pane or
// window that went away since gets the daemon's refusal, and no other one is
// hit.
function arm(btn, question, body) {
  armed = { el: btn, label: btn.textContent, body };
  btn.textContent = question;
  btn.classList.add("armed");
}

// disarm restores the button and forgets the question. Every other command, a
// new target, a new question and a sheet close run through here, so one voice
// owns the armed state.
function disarm() {
  if (!armed) return;
  armed.el.textContent = armed.label;
  armed.el.classList.remove("armed");
  armed = null;
}

// sendBody runs one finished request and settles the view after it. Two
// commands move the reader: close-pane empties the view it was looking at, and
// new-window answers with the pane it opened, which the page then shows. A pop
// keeps the pane's id, so its hash still names it: the reloaded fleet is what
// says which window it landed in, and nothing here holds an old place.
async function sendBody(body) {
  const res = await runAction(body);
  if (res === null) return;
  applyReply(() => {
    if (body.id === "close-pane" && pane && body.target === pane.id) closePane();
    if (body.id === "new-window" && res.pane) location.hash = paneHash(res.pane);
  });
}

// dispatch sends one command. A command that destroys something asks once, with
// its target named, and only the second tap sends, exactly what was named.
// Every other command takes the question away first.
async function dispatch(btn, body, question) {
  if (!question) {
    disarm();
    return sendBody(body);
  }
  if (armed && armed.el === btn) {
    const frozen = armed.body;
    disarm();
    return sendBody(frozen);
  }
  disarm();
  arm(btn, question, body);
}

// loadCommands fetches the catalogue once.
async function loadCommands() {
  if (catalogue) return catalogue;
  let rows;
  try {
    const res = await fetchAPI("/api/commands");
    if (!res.ok) {
      banner(await res.text());
      return null;
    }
    const doc = await res.json();
    rows = doc.commands || [];
  } catch (e) {
    banner("cannot load commands: " + e);
    return null;
  }
  catalogue = rows;
  return catalogue;
}

async function openSheet() {
  if (sheetOpen || sheetPending || !fleet || fleet.readOnly) return;
  sheetPending = true;
  const rows = await loadCommands();
  sheetPending = false;
  if (!rows) return;
  applyReply(() => {
    renderSheet(rows);
    sheetOpen = true;
    $("sheet").classList.add("open");
    // Push one entry, so the back gesture is the sheet's own dismiss.
    history.pushState({ sheet: 1 }, "", location.href);
    sheetPushed = true;
  });
}

// dismissSheet closes the sheet the way the back gesture would, keeping the
// history in step with what is on screen.
function dismissSheet() {
  if (!sheetOpen) return;
  if (sheetPushed) {
    history.back();
    return;
  }
  closeSheet();
}

function closeSheet() {
  sheetOpen = false;
  sheetPushed = false;
  disarm();
  $("sheet").classList.remove("open");
}

// renderSheet paints the rows in the order the server sent them, with one
// target picker per kind above the group that needs one.
function renderSheet(all) {
  const body = $("sheet-body");
  body.textContent = "";
  // A row that can name no target is a tap with nothing behind it, so an
  // ask-answer with no open ask is left out rather than offered empty.
  const rows = all.filter((c) => c.id !== "ask-answer" || targetOptions("ask").length > 0);
  let group = "";
  for (const cmd of rows) {
    if (cmd.group !== group) {
      group = cmd.group;
      body.append(el("h2", "", group));
      const kinds = [];
      for (const c of rows) {
        if (c.group === group && c.target && !kinds.includes(c.target)) kinds.push(c.target);
      }
      for (const kind of kinds) body.append(targetPicker(kind));
    }
    body.append(commandRow(cmd));
  }
}

// targetPicker is one kind's target, defaulting to the focused pane.
function targetPicker(kind) {
  const wrap = el("label", "targets");
  wrap.append(el("span", "", kind));
  const sel = el("select");
  for (const o of targetOptions(kind)) {
    const opt = el("option", "", o.label);
    opt.value = o.value;
    if (o.value === ensureTarget(kind)) opt.selected = true;
    sel.append(opt);
  }
  sel.addEventListener("change", () => {
    target[kind] = sel.value;
    disarm();
  });
  wrap.append(sel);
  return wrap;
}

// targetOptions lists the ids of one kind from the fleet, so the sheet names a
// real pane, window, workspace or ask and never a guess.
function targetOptions(kind) {
  const panes = (fleet && fleet.panes) || [];
  if (kind === "ask") {
    // The label names the pane that asked, which is how a reader tells two
    // open questions apart.
    return ((fleet && fleet.ask) || []).map((a) => ({ value: a.id, label: a.id + "  " + a.pane }));
  }
  if (kind === "pane") {
    return panes.map((p) => {
      // One rule for the label: the id alone when it is the only name.
      const name = p.name || p.app || p.id;
      return { value: p.id, label: name === p.id ? p.id : name + "  " + p.id };
    });
  }
  const seen = new Map();
  for (const p of panes) {
    const id = kind === "window" ? p.window : p.workspace;
    const name = kind === "window" ? p.windowName : p.workspaceName;
    if (id && !seen.has(id)) seen.set(id, { value: id, label: id + "  " + (name || "") });
  }
  return [...seen.values()];
}

// ensureTarget keeps the chosen target, and falls back to the focused pane when
// it names a pane, window or workspace the fleet no longer has.
function ensureTarget(kind) {
  const options = targetOptions(kind);
  if (!options.some((o) => o.value === target[kind])) target[kind] = defaultTarget(kind);
  return target[kind];
}

function defaultTarget(kind) {
  if (kind === "ask") {
    // The open pane's own question first, then the oldest one listed.
    const asks = (fleet && fleet.ask) || [];
    const own = pane && asks.find((a) => a.pane === pane.id);
    return (own || asks[0] || {}).id || "";
  }
  const panes = (fleet && fleet.panes) || [];
  const at = panes.find((p) => p.focus) || panes.find((p) => pane && p.id === pane.id) || panes[0];
  if (!at) return "";
  if (kind === "pane") return at.id;
  if (kind === "window") return at.window || "";
  return at.workspace || "";
}

// commandRow is one command. A row that carries values of its own, the split
// sites or the layout presets, offers them as chips; every other row is one
// large button.
function commandRow(cmd) {
  const row = el("div", "cmd");
  if (cmd.sites || cmd.layouts) {
    row.append(el("div", "cmd-label", cmd.label));
    const chips = el("div", "chips");
    const values = cmd.sites || cmd.layouts;
    const field = cmd.sites ? "site" : "layout";
    for (const v of values) {
      const chip = el("button", "", v);
      chip.addEventListener("click", () => sheetSend(chip, cmd, { [field]: v }));
      chips.append(chip);
    }
    row.append(chips);
    return row;
  }
  const btn = el("button", "", cmd.label);
  btn.addEventListener("click", () => sheetSend(btn, cmd, {}));
  row.append(btn);
  return row;
}

// sheetSend assembles the request from the row and the group's target. A row
// that names a name asks for one first, because a rename with no name is a
// refusal from the daemon and a wasted tap.
async function sheetSend(btn, cmd, extra) {
  if (cmd.id === "msg-post") {
    // The box group points at the compose form rather than a second one.
    dismissSheet();
    focusCompose();
    return;
  }
  if (cmd.id === "ask-answer") {
    // An answer is a form, so the row opens the pane whose question it names
    // rather than sending an answer nobody wrote.
    const id = ensureTarget("ask");
    const a = ((fleet && fleet.ask) || []).find((x) => x.id === id);
    dismissSheet();
    if (a) location.hash = paneHash(a.pane);
    return;
  }
  const body = { id: cmd.id };
  if (cmd.target) body.target = ensureTarget(cmd.target);
  Object.assign(body, extra);
  if ((cmd.fields || []).includes("name")) {
    const name = prompt(cmd.label + ": name");
    if (name === null) {
      // A cancelled prompt sends nothing, and it is still another command: the
      // question on the row goes with it.
      disarm();
      return;
    }
    body.name = name;
  }
  const question = cmd.id === "close-pane" || cmd.id === "close-window"
    ? "close " + (body.target || "") + "?"
    : "";
  await dispatch(btn, body, question);
}

// paneActions are the pane's own commands, under its header. Each acts on the
// open pane, so the phone never has to open the sheet for them.
//
// A phone cannot show a split, so no split is offered here: the way to a
// second place to work is another window, opened on the folder the open pane
// is in. That is the one command that leaves this pane, so it is the one the
// page follows.
// The row a thumb reaches for holds work, not housekeeping: a phone opens a
// window or closes a pane. Rename stays in the sheet's command list, where the
// rare verbs live.
const paneActions = [
  { label: "new window", body: () => ({ id: "new-window", cwd: paneCwd() }) },
  // pop is the shelf's own control: a shelved pane is the only one with a place
  // to go back to, so the tap appears only while the pane is set aside. It is a
  // write, so a read only page hides it with the rest of this row.
  { label: "pop pane", body: () => ({ id: "pop-pane", target: pane.id }), shelved: true },
  { label: "close pane", body: () => ({ id: "close-pane", target: pane.id }), ask: () => "close " + pane.id + "?" },
];

// paneCwd is the folder the open pane stands in, which the fleet reports. An
// empty answer is the daemon's to fill: new-window inherits the workspace's.
function paneCwd() {
  const own = ((fleet && fleet.panes) || []).find((p) => pane && p.id === pane.id) || {};
  return own.cwd || "";
}

function renderPaneActions() {
  const box = $("pane-actions");
  box.textContent = "";
  // The fleet row is what says whether the open pane is set aside, so a pane
  // that was popped loses its pop tap on the next reply.
  const own = ((fleet && fleet.panes) || []).find((p) => pane && p.id === pane.id) || {};
  for (const act of paneActions) {
    if (act.shelved && !own.shelf) continue;
    const btn = el("button", "", act.label);
    btn.addEventListener("click", () => {
      if (!pane) return;
      const body = act.body();
      if (body.id === "set-pane-name") {
        const name = prompt("name for " + pane.id);
        if (name === null) {
          disarm();
          return;
        }
        body.name = name;
      }
      dispatch(btn, body, act.ask ? act.ask() : "");
    });
    box.append(btn);
  }
}

function renderPaneChrome() {
  if (!pane) return;
  const own = ((fleet && fleet.panes) || []).find((p) => p.id === pane.id) || {};
  // A run the reader can see is a run they may need to stop: the phone has no
  // Escape key, so the control appears exactly while there is something to stop.
  const busy = own.status === "working" || own.status === "blocked";
  $("pane-stop").classList.toggle("show", busy);
  // The id is the title when the pane has no name, so it is not printed twice.
  const name = own.name || own.app || pane.id;
  $("pane-title").textContent = name === pane.id ? name : name + "  " + pane.id;
  // The fleet names the pane's state every three seconds, so the header stays
  // honest on the two views that never read the pane's text.
  if (own.status !== undefined) setPaneState(stateOf(own), own.message || "");
}

// stopPane sends one escape. pi treats the same key two ways: it interrupts a
// turn that is running, and it declines a question that is waiting, which is
// what the reader means in both cases.
async function stopPane() {
  if (!pane) return;
  disarm();
  let res;
  try {
    res = await fetchAPI("/api/keys", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ pane: pane.id, key: "esc" }),
    });
  } catch (e) {
    banner("stop failed: " + e);
    return;
  }
  if (!res.ok) {
    banner("stop failed: " + (await res.text()));
    return;
  }
  banner("");
}


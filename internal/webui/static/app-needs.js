/* global $, accentOf, el, needCards, needKey, NEED_STATES, paneHash, seen, stateOf, STATE_WORDS */
/* exported noteSeen, paneRow, renderBox, renderNeeds */
/* eslint-disable no-unused-vars -- exported to the other classic scripts */

// renderNeeds paints the needs-you strip: one card per blocked or error pane,
// with the project, the place, the agent's message and how long it has wanted an
// answer. A strip with nothing to say is absent.
function renderNeeds(f) {
  const box = $("needs");
  // A pane carrying a question wants a person whatever its state word says, so
  // the question joins the states that need one.
  const need = f.panes.filter((p) => p.ask || NEED_STATES.includes(stateOf(p)));
  need.sort((a, b) => {
    const d = NEED_STATES.indexOf(stateOf(a)) - NEED_STATES.indexOf(stateOf(b));
    return d !== 0 ? d : wantSince(a, f) - wantSince(b, f);
  });
  // The cards are rebuilt only when one of them changes; a poll that changes
  // none only moves their clocks, so the strip keeps its sideways scroll.
  const key = need.map((p) => p.id + ":" + stateOf(p) + ":" + (p.message || "")).join("|");
  if (key === needKey) {
    for (const p of need) {
      const c = needCards.get(p.id);
      if (c) c.ago.textContent = agoText(wantSince(p, f));
    }
    return;
  }
  needKey = key;
  needCards.clear();
  box.textContent = "";
  if (need.length === 0) {
    box.classList.remove("show");
    return;
  }
  for (const p of need) {
    const ago = el("span", "ago", agoText(wantSince(p, f)));
    const card = el("a", "card " + accentOf(p) + " " + stateOf(p));
    card.href = paneHash(p.id);
    const head = el("div", "chead");
    head.append(el("span", "cname", p.project || "no project"));
    const place = placeOf(p);
    if (place) head.append(el("span", "cplace", place));
    const want = p.ask ? "blocked" : stateOf(p);
    head.append(el("span", "cwant state " + want, p.ask ? "question" : want));
    head.append(ago);
    card.append(head);
    card.append(el("div", "cmsg", p.message || "no message"));
    needCards.set(p.id, { ago });
    box.append(card);
  }
  box.classList.add("show");
}

// placeOf is a pane's place in the rail's own words: the workspace, then the
// window inside it.
function placeOf(p) {
  const ws = p.workspaceName || p.workspace || "";
  const win = p.windowName || p.window || "";
  if (ws && win) return ws + " > " + win;
  return ws || win;
}

// wantSince is when a pane began to want an answer. A box entry the pane wrote
// carries the daemon's clock, so it answers first; a pane that wrote none falls
// back to when this page first saw the state.
function wantSince(p, f) {
  let at = 0;
  for (const e of f.box || []) {
    if (e.from !== p.id || NEED_STATES.indexOf(e.state) < 0) continue;
    const t = Date.parse(e.at) || 0;
    if (t > at) at = t;
  }
  if (at > 0) return at;
  const was = seen.get(p.id);
  return was ? was.at : Date.now();
}

// noteSeen stamps each pane's state and message, so a card can say how long the
// pane has been that way for as long as this page watches it.
function noteSeen(f) {
  const now = Date.now();
  for (const p of f.panes) {
    const sig = (p.status || "") + "\u0000" + (p.message || "");
    const was = seen.get(p.id);
    if (!was || was.sig !== sig) seen.set(p.id, { sig, at: now });
  }
}

// agoText is a duration a thumb can read.
function agoText(ms) {
  const secs = Math.max(0, Math.round((Date.now() - ms) / 1000));
  if (secs < 45) return "just now";
  const mins = Math.round(secs / 60);
  if (mins < 60) return Math.max(1, mins) + "m ago";
  const hours = Math.round(mins / 60);
  if (hours < 24) return hours + "h ago";
  return Math.round(hours / 24) + "d ago";
}

// paneRow is one pane: the name a person would use on the first line, its
// state on the right of it, and the facts that place it on the second.
function paneRow(p) {
  const row = el("a", "row" + (p.shelf ? " shelved" : ""));
  row.href = paneHash(p.id);

  const name = p.name || p.app || p.id;
  const title = el("div", "title");
  title.append(el("span", "name", name));
  const state = stateOf(p);
  if (state) {
    const st = el("span", "state " + state);
    st.append(el("span", "dot " + state));
    st.append(document.createTextNode(state));
    title.append(st);
  }
  // A pane waiting on the reader says so beside its own state: a question is
  // work standing still, not work in progress.
  if (p.ask) {
    const q = el("span", "state blocked");
    q.append(el("span", "dot blocked"));
    q.append(document.createTextNode("question"));
    title.append(q);
  }
  row.append(title);

  // The facts, each printed once: the id unless it is the name above, the
  // place it sits in, the branch with its diff, and the folder trimmed to its
  // tail. Each is a chip of its own, so a gap separates them and a line that
  // wraps leaves nothing dangling at its end.
  const where = el("div", "where");
  // A shelved pane has no window to name, so the row says what it is instead:
  // set aside and still running, not a pane the desk draws.
  if (p.shelf) where.append(el("span", "mark-shelved", "shelved"));
  if (name !== p.id) where.append(el("span", "id", p.id));
  // Workspace then window, the way the rail names the pair.
  const window = p.windowName || p.window;
  if (p.workspaceName || p.workspace) {
    const place = el("span", "", p.workspaceName || p.workspace);
    if (window) place.append(document.createTextNode(" > " + window));
    where.append(place);
  } else if (window) {
    where.append(el("span", "", window));
  }
  if (p.branch) {
    const branch = el("b", "", p.branch);
    if (p.dirty) branch.append(document.createTextNode(" +" + (p.added || 0) + "/-" + (p.deleted || 0)));
    where.append(branch);
  }
  if (p.cwd) {
    const cwd = el("span", "cwd");
    // The path keeps its reading order inside the box that clips its head.
    const tail = document.createElement("bdi");
    tail.setAttribute("dir", "ltr");
    tail.textContent = p.cwd;
    cwd.append(tail);
    cwd.title = p.cwd;
    where.append(cwd);
  }
  if (where.childNodes.length > 0) row.append(where);

  if (p.message) row.append(el("div", "msg", p.message));
  if (p.active) row.append(el("div", "msg", "on screen at the desk"));
  return row;
}

// renderBox lists the box rows, newest first.
function renderBox(f) {
  const box = $("box");
  box.textContent = "";
  if (f.box.length === 0) {
    box.append(el("div", "empty", "the box is empty"));
    return;
  }
  for (const e of f.box) {
    const row = el("div", "row");
    const title = el("div", "title");
    // The key the entry answers to leads; the pane that wrote it follows.
    title.append(el("span", "name", e.key || "-"));
    if (e.from) title.append(el("span", "id", e.from));
    const state = STATE_WORDS.indexOf(e.state) >= 0 ? e.state : "note";
    const st = el("span", "state " + state);
    st.append(el("span", "dot " + state));
    st.append(document.createTextNode(state));
    title.append(st);
    row.append(title);
    if (e.msg) row.append(el("div", "msg", e.msg));
    box.append(row);
  }
}


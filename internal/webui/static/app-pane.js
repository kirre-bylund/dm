/* global $, applyReply, banner, closePane, el, fetchAPI, fleet, hasSession, openTextStream, paintTurns, pane, paneHash, renderPaneActions, renderPaneChrome, rowNode, startTimers, syncAsk */
/* exported jumpLatest, openPane, setView */
/* eslint-disable no-unused-vars -- exported to the other classic scripts */

// VIEWS are the three view names the address bar carries.
const VIEWS = ["transcript", "activity", "screen"];

// viewOf keeps a view a link names, and falls back to the transcript, which is
// what an agent pane opens on.
function viewOf(name) {
  return VIEWS.includes(name) ? name : "transcript";
}

// viewHash is the address of the open pane in one view.
function viewHash(id, view) {
  return paneHash(id) + "&view=" + view;
}

// activeScroll is the box the visible view scrolls in, which is where the
// follow rule reads the reader's place.
function activeScroll() {
  if (!pane) return null;
  if (pane.view === "screen") return $("text");
  return pane.view === "activity" ? $("activity") : $("transcript");
}

// openPane opens one pane on the view the address bar names, or on the one its
// kind decides: an agent pane on its transcript, a shell pane on its screen.
async function openPane(id, view) {
  closePane(false);
  const row = ((fleet && fleet.panes) || []).find((p) => p.id === id) || {};
  pane = {
    id,
    view: viewOf(view),
    // session is what this page knows about the pane's session: checking until
    // a reply settles it, ok, none when the pane has no session, or failed when
    // the read was refused.
    session: "checking",
    // want is the view the link named, or empty for none: a link is a
    // preference about a pane that has a session, not a claim that there is
    // nothing to show. pick is the view the reader tapped, and a tap wins over
    // the link for the rest of the pane's life, including after a read fails
    // and the screen takes over for a moment.
    want: view ? viewOf(view) : "",
    pick: "",
    why: "",
    turns: [],
    sessionRev: "",
    textRev: "",
    // text is the screen's rows, oldest first, and hist the scrollback climbed
    // above it. recs is true when the screen comes from the record stream
    // instead of the read poll: a shell pane has no session to read.
    text: [],
    // styles is the pane's style table: a record's spans name a colour by slot
    // index, and the table says which colour that is.
    styles: [],
    // alt is true when the pane's program holds the alternate screen: its rows
    // are one grid at the pty's width, drawn as they are and never reflowed.
    // resetView asks the next paint to put the box back at the top left, which
    // is where a program that just took the screen begins.
    alt: false,
    resetView: false,
    // The box is painted once a frame from these: pending holds the rows that
    // only appended since the last paint, domRows what the box holds, and
    // fullPaint says a row was rewritten so the whole block goes again.
    pending: [],
    pendingRows: 0,
    domRows: 0,
    fullPaint: false,
    flushQueued: false,
    recs: false,
    recSource: null,
    streamWhy: "",
    // open holds the steps the reader unfolded, keyed turn:step, so a reply
    // that changes the session does not fold them again.
    open: new Set(),
    hold: false,
    painted: false,
    // hist is the scrollback the reader climbed to, oldest first, and histN the
    // width of the request that fetched it: it outlives a poll, so a screen
    // that changes does not drop the rows above it. histDone says the pane has
    // no older rows, and histBusy stops a second climb while one is running.
    hist: [],
    histN: 0,
    histDone: false,
    histBusy: false,
  };
  $("pane").classList.add("open");
  $("send").style.display = fleet && fleet.readOnly ? "none" : "";
  setPaneState("", "");
  renderPaneChrome();
  renderPaneActions();
  syncAsk();
  renderViewChrome();
  markFollow();
  // A pane with no session has nothing to read. The screen is then the whole
  // view, and the probe would only cost a request.
  if (!hasSession(row)) {
    pane.session = "none";
    pane.view = "screen";
    renderViewChrome();
    // The stream is opened before the timers, because opening it is what tells
    // the timers there is no text to poll: a poll armed first would paint the
    // screen as plain rows and erase the colours the records carry.
    openTextStream(pane);
    startTimers();
    return;
  }
  for (const box of ["transcript", "activity"]) {
    $(box).textContent = "";
    $(box).append(el("div", "empty", "reading the session"));
  }
  startTimers();
  await pollSession();
  startTimers();
}

// pollText reads the pane through the read action and paints it as text.
//
// The pane is not a terminal here: the text it printed is wrapped by this page
// at its own width and font, which is the whole reason a phone can read it
// without the session changing size.
async function pollText() {
  const at = pane;
  if (!at || at.recs || document.hidden) return;
  let d;
  try {
    const res = await fetchAPI("/api/text?pane=" + encodeURIComponent(at.id) + "&since=" + encodeURIComponent(at.textRev));
    if (!res.ok) {
      const refused = await res.text();
      applyReply(() => banner(refused));
      return;
    }
    d = await res.json();
  } catch (e) {
    applyReply(() => banner("cannot read the pane: " + e));
    return;
  }
  applyReply(() => paintText(at, d));
}

// pollSession reads the pane's own session file through the transcript
// endpoint. The reply carries every turn of the window and the revision it was
// read at, so a quiet session answers the same small payload and paints
// nothing.
async function pollSession() {
  const at = pane;
  if (!at || document.hidden) return;
  let res;
  try {
    res = await fetchAPI("/api/session?pane=" + encodeURIComponent(at.id)
      + "&since=" + encodeURIComponent(at.sessionRev));
  } catch (e) {
    applyReply(() => paintSession(at, null, "cannot read the session: " + e));
    return;
  }
  if (res.status === 404) {
    applyReply(() => paintSession(at, null, ""));
    return;
  }
  if (!res.ok) {
    const why = await refusalText(res);
    applyReply(() => paintSession(at, null, why));
    return;
  }
  let d;
  try {
    d = await res.json();
  } catch (e) {
    applyReply(() => paintSession(at, null, "the session reply is not JSON: " + e));
    return;
  }
  applyReply(() => paintSession(at, d, ""));
}

// refusalText names a refusal in the daemon's own words when its body carries
// one, so the one line under the switch reads like the server, not like a
// status code.
async function refusalText(res) {
  const body = await res.text();
  try {
    const j = JSON.parse(body);
    if (j && j.error) return j.error;
  } catch {
    // Not JSON: the body is the message.
  }
  return body || "the session answered " + res.status;
}

// paintSession applies one session reply. A pane with no session, or one whose
// session this page cannot read, keeps the screen and says why in one line: this
// page never paints an empty transcript over a pane it cannot read.
function paintSession(at, d, why) {
  if (pane !== at) return;
  if (why) {
    at.session = "failed";
    dropToScreen(why);
    return;
  }
  if (!d) {
    at.session = "none";
    at.turns = [];
    dropToScreen("");
    return;
  }
  const first = at.session !== "ok";
  at.session = "ok";
  at.why = "";
  // The view the reader asked for: a tap wins, then the view the link named,
  // then the transcript. This is where a session that turned up after the pane
  // opened, or came back after a read that failed, takes the reader to the view
  // they meant. The switch is painted before the turns so the transcript has a
  // height to scroll in.
  if (first) {
    const want = at.pick || at.want || "transcript";
    if (want !== at.view) {
      at.view = want;
      renderViewChrome();
      markFollow();
    }
  }
  if (d.rev) at.sessionRev = d.rev;
  if (d.changed || !at.painted) {
    at.painted = true;
    at.turns = d.turns || [];
    paintTurns();
  }
  if (first) {
    renderViewChrome();
    startTimers();
  }
}

// dropToScreen puts the pane on the screen view and says why in one line. A
// pane with no session has nothing to say, so the line stays empty. A pane that
// is already on the screen only takes the new line, so a retry that fails again
// touches no view and starts no extra poll.
function dropToScreen(why) {
  if (!pane) return;
  const was = pane.view;
  pane.why = why || "";
  if (was === "screen") {
    renderViewChrome();
    return;
  }
  pane.view = "screen";
  renderViewChrome();
  markFollow();
  if (pane.session === "none") openTextStream(pane);
  else pollText();
  startTimers();
}

// refreshPane polls the source the visible view reads.
function refreshPane() {
  if (!pane) return;
  if (pane.recs) {
    // The record stream pushes the screen, so there is nothing to poll.
    if (!pane.recSource) openTextStream(pane);
    return;
  }
  if (pane.view === "screen") pollText();
  else pollSession();
}

// renderViewChrome paints the view switch, the one view on screen, and the line
// that says why the screen is showing instead of a session.
function renderViewChrome() {
  if (!pane) return;
  // A pane with no session offers no other view. A refused session keeps the
  // switch, so the reader can ask again.
  const switchable = pane.session === "ok" || pane.session === "failed";
  $("views").classList.toggle("show", switchable);
  for (const v of VIEWS) {
    const a = $("view-" + v);
    a.href = viewHash(pane.id, v);
    a.setAttribute("aria-selected", v === pane.view ? "true" : "false");
  }
  const body = $("screen");
  for (const v of VIEWS) body.classList.toggle("show-" + v, pane.view === v);
  const note = $("pane-note");
  note.textContent = pane.why || "";
  note.classList.toggle("show", !!pane.why);
}

// setView shows one view of the open pane. A pane with no session has only the
// screen, so a link that names another view lands there.
function setView(view) {
  if (!pane) return;
  const want = pane.session === "none" ? "screen" : viewOf(view);
  if (want === pane.view) return;
  pane.pick = want;
  pane.view = want;
  renderViewChrome();
  markFollow();
  startTimers();
  refreshPane();
}

// FOLLOW_GAP is how far from the live edge counts as reading back through the
// view rather than following it.
const FOLLOW_GAP = 48;

// awayFromEdge reports whether the reader has scrolled away from the edge new
// work lands on: the bottom of the transcript and the screen, the top of the
// activity, which puts the newest step first.
function awayFromEdge() {
  const box = activeScroll();
  if (!box) return false;
  if (pane.view === "activity") return box.scrollTop > FOLLOW_GAP;
  return box.scrollHeight - box.scrollTop - box.clientHeight > FOLLOW_GAP;
}

// markFollow settles the follow state and the latest control from the reader's
// place in the view. One rule owns both, so a scroll, a poll and a tap on the
// control cannot disagree.
function markFollow() {
  // The latest control belongs to a log. A grid is read from the top left, so
  // being away from its bottom is ordinary and offers nothing to jump to.
  const away = !!pane && !pane.alt && awayFromEdge();
  if (pane) pane.hold = away;
  $("latest").classList.toggle("show", away);
}

// jumpLatest returns to the edge that holds the newest work and follows it
// again. The view keeps the next tap: the control is only there while the
// reader is away from it.
function jumpLatest() {
  const box = activeScroll() || $("text");
  box.scrollTop = pane && pane.view === "activity" ? 0 : box.scrollHeight;
  if (pane) pane.hold = false;
  $("latest").classList.remove("show");
}

// setPaneState paints the pane header's state line: the state word first, then
// the message as far as the header has room. The word is its own box, so a line
// too narrow for the message still names the state and still ends in the colon
// that says a message is there.
function setPaneState(state, message) {
  $("pane-state").className = "state " + (state || "note");
  $("pane-state-word").textContent = state ? state + (message ? ":" : "") : "";
  // The space is a no-break one, so a line that clips the message still reads
  // as a word and a message rather than as one long token.
  $("pane-state-msg").textContent = message ? "\u00a0" + message : "";
}

// paintText applies one pane reply, and only to the pane that asked for it: a
// reply that lands after another pane was opened is not painted into it.
function paintText(at, d) {
  if (pane !== at) return;
  at.textRev = d.rev;
  at.alt = !!d.alt;
  setPaneState(d.state, d.message);
  if (!d.changed) return;
  at.text = d.lines || [];
  paintScreenText(at);
  // Follow the bottom, which is where a running agent's output is, unless the
  // reader scrolled up to read something.
  if (at.view === "screen" && !at.hold) $("text").scrollTop = $("text").scrollHeight;
  markFollow();
}

// paintScreenText writes the scrollback and the screen as one block. A reader
// who climbed keeps the rows they were reading in place: the text above them
// grew, so the box scrolls by the same amount.
function paintScreenText(at) {
  const pre = $("text");
  const fromBottom = pre.scrollHeight - pre.scrollTop;
  // A reader panning across a full-screen program keeps their column, but only
  // a box that was already wider than the view has a column to keep: a short
  // block would say the reader sits at its right edge, and the first wide frame
  // would then open panned to the middle of the screen.
  const panWidth = pre.scrollWidth > pre.clientWidth;
  const fromRight = panWidth ? pre.scrollWidth - pre.scrollLeft : 0;
  const rows = (at.hist || []).concat(at.text || []);
  const frag = document.createDocumentFragment();
  rows.forEach((row, i) => {
    if (i) frag.append(document.createTextNode("\n"));
    frag.append(rowNode(at, row));
  });
  pre.replaceChildren(frag);
  pre.classList.toggle("alt", !!at.alt);
  at.domRows = rows.length;
  at.pending = [];
  at.pendingRows = 0;
  at.fullPaint = false;
  if ((at.hist || []).length > 0) pre.scrollTop = Math.max(0, pre.scrollHeight - fromBottom);
  pre.scrollLeft = panWidth ? Math.max(0, pre.scrollWidth - fromRight) : 0;
  if (at.resetView) {
    at.resetView = false;
    pre.scrollTop = 0;
    pre.scrollLeft = 0;
  }
}


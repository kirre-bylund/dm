/* global $, api, applyReply, banner, closeTextStream, fetchAPI, HISTORY_MAX, HISTORY_STEP, markFollow, paintScreenText, pane, queryToken, TOKEN */
/* exported loadOlder, openTextStream */
/* eslint-disable no-unused-vars -- exported to the other classic scripts */

// XTERM_LEVELS is the 6x6x6 colour cube of the 256 palette, the same one the
// terminal builds.
const XTERM_LEVELS = [0, 95, 135, 175, 215, 255];

// colourOf turns a record's colour into a CSS value. A record names "#rrggbb"
// or "pN", a palette slot: the renderer owns the palette, so slots 0 to 15 are
// painted with the page's own ANSI colours and a pane follows the page's theme.
// A slot past 16 is the 256 palette, whose cube and greys are fixed.
function colourOf(name) {
  if (!name) return "";
  if (name[0] !== "p") return name;
  const slot = Number(name.slice(1));
  if (!Number.isInteger(slot) || slot < 0 || slot > 255) return "";
  if (slot < 16) return "var(--ansi-" + slot + ")";
  if (slot < 232) {
    const i = slot - 16;
    return "rgb(" + XTERM_LEVELS[Math.floor(i / 36)] + ","
      + XTERM_LEVELS[Math.floor(i / 6) % 6] + ","
      + XTERM_LEVELS[i % 6] + ")";
  }
  const grey = 8 + 10 * (slot - 232);
  return "rgb(" + grey + "," + grey + "," + grey + ")";
}

// rowNode renders one row as a node. A row is a string when the read poll or the
// scrollback gave it, and a list of [styleIndex, text] spans when the record
// stream did: the spans are the pane's colour, and the table says which.
function rowNode(at, row) {
  if (typeof row === "string" || !row) {
    return document.createTextNode(typeof row === "string" ? row : "");
  }
  const frag = document.createDocumentFragment();
  for (const span of row) {
    const text = span[1];
    if (!text) continue;
    const st = (at.styles || [])[span[0]] || {};
    const attrs = st.a || "";
    let fg = colourOf(st.fg);
    let bg = colourOf(st.bg);
    if (attrs.includes("r")) {
      // Reverse video swaps the pair, and an empty side is the page's own.
      const swapFg = bg || "var(--bg)";
      bg = fg || "var(--fg)";
      fg = swapFg;
    }
    const node = document.createElement("span");
    node.textContent = text;
    if (fg) node.style.color = fg;
    if (bg) node.style.background = bg;
    if (attrs.includes("b")) node.style.fontWeight = "700";
    if (attrs.includes("d")) node.style.opacity = "0.65";
    if (attrs.includes("i")) node.style.fontStyle = "italic";
    const lines = [];
    if (attrs.includes("u")) lines.push("underline");
    if (attrs.includes("s")) lines.push("line-through");
    if (lines.length) node.style.textDecoration = lines.join(" ");
    if (st.l) node.title = st.l;
    frag.append(node);
  }
  return frag;
}

// loadOlder climbs one step further up the pane's scrollback. A refusal (a pane
// on the alternate screen, a pane that went away) ends the climb quietly: the
// screen below is still the whole answer the page can give.
async function loadOlder() {
  if (!pane || pane.view !== "screen" || pane.histBusy || pane.histDone) return;
  if (document.hidden) return;
  const at = pane;
  const n = Math.min(HISTORY_MAX, (at.histN || 0) + HISTORY_STEP);
  at.histBusy = true;
  let res;
  try {
    res = await fetchAPI("/api/history?pane=" + encodeURIComponent(at.id) + "&n=" + n);
  } catch {
    at.histBusy = false;
    return;
  }
  if (!res.ok) {
    at.histBusy = false;
    at.histDone = true;
    return;
  }
  let d;
  try {
    d = await res.json();
  } catch {
    at.histBusy = false;
    return;
  }
  at.histBusy = false;
  if (pane !== at) return;
  at.hist = d.lines || [];
  at.histN = n;
  at.histDone = !d.more;
  paintScreenText(at);
  markFollow();
}

// RECORD_LINES_MAX bounds the rows this page keeps for one pane, and
// RECORD_LINE_MAX bounds one row that soft lines were joined into. A program
// that prints without a newline never commits a row, so without the second
// bound one string would grow for as long as it prints. A continuation past the
// bound starts a new row instead of joining, which is one break this page adds
// on the one case the pty gave it no line structure for.
const RECORD_LINES_MAX = 1000;
const RECORD_LINE_MAX = 8192;
// SCREEN_SLACK is how many rows the box may still show after the model has
// dropped them. Appending a row is cheap and rebuilding the block is not, so
// the box is allowed to carry rows the model no longer holds, and is rebuilt
// only once that tail passes the slack.
const SCREEN_SLACK = 1000;

// rowWidth is the characters a row holds: a string is its own width, a span row
// is the sum of its runs.
function rowWidth(row) {
  if (typeof row === "string") return row.length;
  return (row || []).reduce((n, span) => n + span[1].length, 0);
}

// recordLines folds one record's lines into the page's, joining a soft line to
// the one before it: w names the wrap the pty applied and the page re-wraps. A
// row keeps its [styleIndex, text] runs, because the runs are the pane's colour
// and the page paints them.
function recordLines(lines, into) {
  for (const line of lines || []) {
    const spans = (line.s || []).map((span) => [span[0], span[1] == null ? "" : String(span[1])]);
    const width = spans.reduce((n, span) => n + span[1].length, 0);
    const last = into.length - 1;
    if (line.w === "soft" && last >= 0 && rowWidth(into[last]) + width <= RECORD_LINE_MAX) {
      const prev = typeof into[last] === "string" ? [[-1, into[last]]] : into[last];
      into[last] = prev.concat(spans);
    } else {
      into.push(spans);
    }
  }
  return into;
}

// applyRecord takes one record of the open pane's own stream into the model and
// asks for a paint. It never touches the box: a record is data, and a frame is
// the one place the DOM changes. A `tree` over /usr rebuilt a 4000 row block on
// every record and wedged the page on layout alone.
function applyRecord(at, rec) {
  switch (rec.t) {
    case "lines":
      at.text = recordLines(rec.l, []);
      scheduleScreen(at, true);
      break;
    case "line": {
      // A soft continuation rewrites the row above it, so only a row that was
      // added can ride the end of the block.
      const before = at.text.length;
      recordLines([rec], at.text);
      if (at.text.length === before) {
        scheduleScreen(at, true);
      } else {
        at.pending.push(at.text[at.text.length - 1]);
        at.pendingRows += 1;
        scheduleScreen(at, false);
      }
      break;
    }
    case "styles":
      // The pane's style table, which every span index names. Each record
      // carries the entries the table gained, in index order, so the table is
      // appended and never replaced: replacing it drops every colour the pane
      // registered before the last record. A restated table says so, and the
      // page forgets what it had before taking the entries again from zero.
      if (rec.reset) at.styles = [];
      at.styles = (at.styles || []).concat(rec.s || []);
      scheduleScreen(at, true);
      break;
    case "update":
      // The last line is rewritten in place, as a progress bar or a spinner is.
      if (at.text.length) at.text[at.text.length - 1] = recordLines([rec], []).pop() || [];
      scheduleScreen(at, true);
      break;
    case "screen":
      // A program on the alternate screen has a grid, not lines. The grid comes
      // with its runs, so the colours a TUI chose are painted like any other
      // row; a record from a pane that predates the runs carries text only.
      at.text = Array.isArray(rec.l)
        ? rec.l.map((row) => row || [])
        : String(rec.cells || "").split("\n");
      scheduleScreen(at, true);
      break;
    case "drop":
      // A clear wipes the screen the pane shows. The log is the page's screen,
      // so it goes with it; the pane's own scrollback stays reachable through
      // the history fetch, which is where a terminal keeps it too.
      if (rec.reason === "clear" || rec.reason === "reset") {
        at.text = [];
        at.pending = [];
        at.pendingRows = 0;
        scheduleScreen(at, true);
      }
      return;
    case "mode": {
      // The alternate screen decides how the rows are drawn: a grid keeps the
      // pty's columns and is never reflowed, where a shell's log is wrapped at
      // the page's width. A program taking the screen starts at its top left:
      // the box was following the bottom of a log a moment ago, and that place
      // is the bottom of the new grid.
      const wasAlt = at.alt;
      at.alt = !!rec.alt;
      if (at.alt && !wasAlt) at.resetView = true;
      scheduleScreen(at, true);
      return;
    }
    default:
      // styles, cursor, mode and drop carry no text this view draws.
      return;
  }
  at.streamWhy = "";
  if (at.text.length > RECORD_LINES_MAX) at.text = at.text.slice(-RECORD_LINES_MAX);
  // A hidden page runs no frame, so the rows waiting for one are bounded too.
  // Past the bound the model is the whole answer and one paint rebuilds it.
  if (at.pending.length > RECORD_LINES_MAX) {
    at.pending = [];
    at.pendingRows = 0;
    at.fullPaint = true;
  }
}

// scheduleScreen asks for one paint of the pane's screen on the next frame. A
// record stream delivers hundreds of records a second; one paint a frame is
// what the box can take.
function scheduleScreen(at, full) {
  if (full) at.fullPaint = true;
  if (at.flushQueued) return;
  at.flushQueued = true;
  requestAnimationFrame(() => flushScreen(at));
}

// flushScreen paints what the records since the last frame left. Rows that only
// appended go on the end of the block; anything that rewrote a row rebuilds it.
function flushScreen(at) {
  at.flushQueued = false;
  if (pane !== at) return;
  const pre = $("text");
  if (at.domRows > at.text.length + SCREEN_SLACK) at.fullPaint = true;
  if (at.fullPaint) {
    paintScreenText(at);
  } else if (at.pending.length) {
    const rows = at.pending;
    const n = at.pendingRows;
    at.pending = [];
    at.pendingRows = 0;
    at.domRows += n;
    const frag = document.createDocumentFragment();
    for (const row of rows) {
      frag.append(document.createTextNode("\n"));
      frag.append(rowNode(at, row));
    }
    pre.append(frag);
  }
  // A full-screen program is one screen, not a log: it is read from the top
  // left, and the box never chases its bottom.
  if (at.view === "screen" && !at.hold && !at.alt) pre.scrollTop = pre.scrollHeight;
  markFollow();
}

// openTextStream follows the open pane's record lane. The stream carries one
// pane, so the session arms no emitter for the others.
function openTextStream(at) {
  closeTextStream(at);
  at.recs = true;
  // A pane is opened at its top left, whatever the box was showing before it:
  // the element outlives the pane, and a scroll position carried over from the
  // last pane's content put the first frame of a grid at its bottom and its
  // right edge.
  at.resetView = true;
  const es = new EventSource(api("/api/stream?records=1&pane=" + encodeURIComponent(at.id)));
  at.recSource = es;
  es.addEventListener("record", (ev) => {
    if (pane !== at || at.recSource !== es) return;
    let frame;
    try {
      frame = JSON.parse(ev.data);
    } catch {
      return;
    }
    // A stream can carry another pane's records: an older session arms every
    // pane, and a reader that asked for one pane draws only that one.
    if (frame.pane !== at.id || !frame.record) return;
    applyRecord(at, frame.record);
  });
  es.addEventListener("open", () => {
    // A connection is a subscription, and a subscription's table is restated
    // from index 0. A snapshot is not the signal: the session sends one on
    // every state change, and typing a command moves the pane's status, which
    // cleared the table and every colour with it.
    at.styles = [];
  });
  es.addEventListener("exit", () => {
    if (at.recSource !== es) return;
    es.close();
    at.recSource = null;
    applyReply(() => banner("the pane exited"));
  });
  es.addEventListener("end", (ev) => {
    // The server ended the stream, because the client fell behind or the
    // session went away. EventSource reconnects on its own, and the burst that
    // follows resynchronises the screen. The reason is kept, not painted: a
    // reconnect that works needs no line about the one that did not.
    if (at.recSource !== es) return;
    try {
      at.streamWhy = JSON.parse(ev.data).reason || "";
    } catch {
      at.streamWhy = "";
    }
  });
  es.onerror = () => {
    // A stream cannot retry itself with the token, so a page whose cookie did
    // not stick flips the fallback here and opens one stream more.
    if (queryToken || !TOKEN || at.recSource !== es) return;
    applyReply(() => {
      queryToken = true;
      if (pane === at) openTextStream(at);
    });
  };
}


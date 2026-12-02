/* global $, agoText, askState, closeTextStream, disarm, el, markFollow, paintAsk, pane, startTimers, tab */
/* exported actRow, askRow, clockOf, closePane, costText */
/* eslint-disable no-unused-vars -- exported to the other classic scripts */


// actRow is one step as an activity row: its mark, the argument that matters,
// its duration or outcome, then its age and the first line it said.
function actRow(s, at, live) {
  const row = el("div", "act");
  const ic = el("span", "ic");
  if (live) ic.append(el("span", "spin"));
  else ic.textContent = iconOf(s);
  row.append(ic);
  if (s.kind === "text") {
    row.append(el("span", "t", "said"));
    row.append(el("span", "dur", ""));
    row.append(el("span", "sub", agoOf(at) + (s.text ? " \u00b7 " + head(s.text, 80) : "")));
    return row;
  }
  if (s.kind === "thinking") {
    row.append(el("span", "t", "thought"));
    row.append(el("span", "dur", durText(s.ms)));
    row.append(el("span", "sub", agoOf(at)));
    return row;
  }
  const bad = s.ok === false;
  row.classList.toggle("fail", bad);
  row.classList.toggle("now", live);
  const t = el("span", "t");
  t.append(el("b", "", s.tool || "tool"));
  if (s.summary) t.append(document.createTextNode(" " + s.summary));
  t.title = s.summary || "";
  row.append(t);
  row.append(el("span", "dur", live
    ? "running"
    : durText(s.ms) + (bad && s.exit !== undefined ? " \u00b7 exit " + s.exit : "")));
  const sub = [live ? "running now" : agoOf(at)];
  const said = head(s.output || "", 80);
  if (said && !live) sub.push(said);
  row.append(el("span", "sub", sub.join(" \u00b7 ")));
  return row;
}

// askRow is the turn's ask, the oldest event of its block.
function askRow(t) {
  const row = el("div", "act");
  row.append(el("span", "ic", "\u2709"));
  row.append(el("span", "t", "you asked"));
  row.append(el("span", "dur", agoOf(t.at)));
  if (t.ask) row.append(el("span", "sub", head(t.ask, 110)));
  return row;
}

// TOOL_ICONS is the mark a tool wears. A tool this page does not know keeps a
// plain arrow rather than a wrong glyph.
const TOOL_ICONS = {
  bash: "$",
  read: "\u25c7",
  write: "\u270e",
  edit: "\u270e",
  codemode: "\u2630",
  ask_user_question: "?",
  dm_turn: "?",
  dm_box: "\u2261",
  dm_layout: "\u25ab",
  dm_pane: "\u25a7",
};

function iconOf(s) {
  if (s.kind === "text") return "\u00b6";
  if (s.kind === "thinking") return "\u2726";
  return TOOL_ICONS[s.tool] || "\u203a";
}

// head is the first line of a long text, cut to n characters, for a row that
// has no room for the whole of it.
function head(text, n) {
  const line = ((text || "").split("\n").find((l) => l.trim() !== "") || "").trim();
  return line.length > n ? line.slice(0, n - 1) + "\u2026" : line;
}

// clockOf is a turn's wall clock time in the phone's own zone. A time this page
// cannot read prints nothing rather than a wrong hour.
function clockOf(iso) {
  const t = Date.parse(iso || "");
  if (!t) return "";
  return new Date(t).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });
}

// agoOf is the same instant as a distance from now.
function agoOf(iso) {
  const t = Date.parse(iso || "");
  return t ? agoText(t) : "";
}

// durText is a step's own duration: milliseconds under ten, seconds above it.
function durText(ms) {
  if (!ms) return "";
  if (ms < 10) return Math.round(ms) + "ms";
  return (ms / 1000).toFixed(1) + "s";
}

// costText is the money a turn spent, in the dollars the session reports. A
// cost below a cent keeps enough places to prove it is not zero: rounding
// 0.00033 to three places printed $0.000, which reads as free. The ordinary
// case stays short, and the padding zeros are trimmed off it.
function costText(n) {
  if (!n) return "";
  if (n >= 0.1) return "$" + n.toFixed(2);
  if (n < 0.0001) return "<$0.0001";
  const places = n >= 0.01 ? 3 : n >= 0.001 ? 4 : 5;
  return "$" + n.toFixed(places).replace(/0+$/, "").replace(/\.$/, "");
}

// closePane stops the polls and, when asked, clears the address bar.
function closePane(updateHash = true) {
  if (!pane) return;
  closeTextStream();
  pane = null;
  disarm();
  for (const box of ["text", "transcript", "activity"]) $(box).textContent = "";
  askState = null;
  paintAsk();
  $("views").classList.remove("show");
  $("pane-note").classList.remove("show");
  markFollow();
  $("pane").classList.remove("open");
  startTimers();
  // The pane closes back onto the tab it was opened from.
  if (updateHash) {
    history.replaceState(null, "", location.pathname + location.search + "#" + tab);
  }
}


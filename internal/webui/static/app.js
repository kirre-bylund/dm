/* global applyReadOnly, closePane, hasSession, noteSeen, pollSession, renderNeeds, renderPaneActions, renderPaneChrome, renderSummary, renderThumbs, renderVisible, syncAsk, thumbsOn */
/* exported armed, catalogue, el, fleet, HISTORY_MAX, HISTORY_STEP, loadFleet, MARK_MS, needCards, needKey, openShells, pollMarks, REFRESH_MS, repaintTimer, seen, sheetOpen, sheetPending, sheetPushed, shelfOpen, target, TEXT_POLL_MS, timers */
/* eslint-disable no-unused-vars -- exported to the other classic scripts */

// dm web: the phone's view of a session. The fleet polls, one pane streams.
// Everything arrives already shaped by the server, so this file only paints.

const REFRESH_MS = 3000;
// MARK_MS is the hidden page's slow clock. A hidden tab arms no view timers, but
// it still answers one question: is something waiting on me? One fleet request
// a minute is the whole cost, and it is what lets the tab title carry a mark.
const MARK_MS = 60000;
// HISTORY_STEP is how many rows of scrollback one climb asks for, and
// HISTORY_MAX the most a phone will hold. The daemon answers with the last n
// rows above the screen, so the page climbs by growing n, never by offset.
const HISTORY_STEP = 200;
const HISTORY_MAX = 2000;
// TEXT_POLL_MS is the cadence one pane is read at. The session read rides the
// same cadence the pane text had before the views, and only one of them runs:
// the view on screen decides which.
const TEXT_POLL_MS = 1000;

let fleet = null;
// tab is the view on screen, and dirty says which view a newer fleet left to
// paint. A tab paints its own rows on the way in, and nothing paints a view
// nobody is looking at.
let tab = "panes";
const dirty = { panes: true, box: true };
// pane is the open pane: its id, the view on screen, the session it read, and
// the polls that view runs.
let pane = null;
// catalogue is the command rows, fetched once. The list lives in Go.
let catalogue = null;
// sheet is the actions sheet: whether it is open, and whether this page pushed
// the history entry the back gesture pops.
let sheetOpen = false;
let sheetPending = false;
let sheetPushed = false;
// armed is the destructive button waiting for its second tap.
let armed = null;
// target is the id each kind of command runs against, chosen in the sheet.
const target = { pane: "", window: "", workspace: "" };
// timers holds the polls while the page is visible, and nothing at all while
// it is hidden.
const timers = { fleet: null, text: null, session: null, mark: null };
// repaintTimer is the one shot a rotation arms, held so a hide can clear it.
let repaintTimer = null;
// openShells names the projects whose shell panes are unfolded, so a poll does
// not fold a list the reader just opened.
const openShells = new Set();
// shelfOpen is this page's answer to the shelf fold. It starts closed: a
// shelved pane is work set aside, so the live fleet comes first on a phone.
let shelfOpen = false;
// seen is when this page first saw each pane's status and message, keyed by
// pane id. A row has no timestamp of its own, so this is the fallback clock a
// needs-you card measures from.
const seen = new Map();
// needCards maps a pane id to the card's ago line, so a poll that changes no
// card still moves its clock and keeps the strip's sideways scroll.
const needCards = new Map();
let needKey = "";

const $ = (id) => document.getElementById(id);

// TOKEN is the access token this load was opened with, when the link carried
// one. The server sets the cookie on that first load, and the cookie carries
// every later request. The token stays in memory only as the fallback for a
// caller that holds a token and no cookie.
const TOKEN = new URLSearchParams(location.search).get("t") || "";

// The address bar is cleaned at once, so a copied URL or a screenshot hands
// over nothing. The cookie this load set is the credential from here on.
if (TOKEN) {
  const rest = new URLSearchParams(location.search);
  rest.delete("t");
  const search = rest.toString();
  history.replaceState(null, "", location.pathname + (search ? "?" + search : "") + location.hash);
}

// queryToken is true once the cookie has proved unusable: the request that
// answers 401 with a token in hand retries with the token in the query, and
// every later one rides it too.
let queryToken = false;

// api renders an endpoint path, carrying the token in the query only when the
// cookie did not stick.
function api(path) {
  if (!queryToken || !TOKEN) return path;
  return path + (path.includes("?") ? "&" : "?") + "t=" + encodeURIComponent(TOKEN);
}

// fetchAPI is one request. It retries once with the token in the query when the
// cookie is missing, which is the one case the in-memory token is for.
async function fetchAPI(path, opts) {
  const res = await fetch(api(path), opts);
  if (res.status !== 401 || !TOKEN || queryToken) return res;
  // The retry is another request, so it is reply work and waits for a visible
  // page. A dropped retry leaves queryToken alone, so the next visible call
  // takes the fallback.
  const again = applyReply(() => {
    queryToken = true;
    return fetch(api(path), opts);
  });
  return again ?? res;
}

// el builds one element with an optional class and text.
function el(tag, cls, text) {
  const n = document.createElement(tag);
  if (cls) n.className = cls;
  if (text !== undefined && text !== null) n.textContent = text;
  return n;
}

function banner(msg) {
  const b = $("banner");
  b.textContent = msg || "";
  b.classList.toggle("show", !!msg);
}

// applyReply runs the work a server reply asks for, and drops it when the page
// is hidden. The hide path closes the streams and clears the timers; this is the
// other half of the same rule, so a reply that lands after the hide changes no
// DOM, opens no stream and starts no request.
//
// Every continuation after an await runs through it, and the two things a
// hidden page must never start sit behind it as well: renderThumbs is the only
// place an EventSource is created, and fetchAPI's retry is the only request a
// reply can send. A path added later that follows the same shape cannot miss
// the rule.
function applyReply(work) {
  if (document.hidden) return undefined;
  return work();
}

// paintWaiting marks a question outside the page itself: the tab title and the
// favicon. The strip and the rows live inside a page the reader has to be
// looking at, and a phone in a pocket is not looking at it.
function paintWaiting(f) {
  const n = ((f && f.ask) || []).length;
  const base = "dm " + ((f && f.session) || "");
  document.title = n === 0 ? base : "\u25cf " + base + (n > 1 ? " (" + n + ")" : "");
  paintIcon(n > 0);
}

// paintIcon swaps the favicon between a quiet dot and the blocked mark's
// colour. The state is kept, so a poll that changes nothing rebuilds nothing.
let iconWaiting = null;
function paintIcon(waiting) {
  if (iconWaiting === waiting) return;
  iconWaiting = waiting;
  const dot = waiting ? "#ffb454" : "#647b8c";
  const r = waiting ? 8 : 5;
  const svg = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32">' +
    '<rect width="32" height="32" rx="7" fill="#101418"/>' +
    '<circle cx="16" cy="16" r="' + r + '" fill="' + dot + '"/></svg>';
  const link = $("icon");
  if (link) link.href = "data:image/svg+xml," + encodeURIComponent(svg);
}

// pollMarks is the hidden page's one request: the fleet, for the title and the
// icon alone. A visible page skips it, because the ordinary fleet poll already
// keeps those fresh.
async function pollMarks() {
  if (!document.hidden) return;
  try {
    const res = await fetchAPI("/api/fleet");
    if (res.ok) paintWaiting(await res.json());
  } catch {
    // A mark is a courtesy. It never paints a banner, so a session that went
    // away while the phone slept still recovers on the next attach.
  }
}

// loadFleet asks for the fleet and applies the reply. A hidden tab does not
// poll: a phone in a pocket should not keep a session awake for a screen nobody
// reads.
async function loadFleet() {
  if (document.hidden) return;
  let f;
  try {
    const res = await fetchAPI("/api/fleet");
    if (!res.ok) {
      applyReply(() => banner(res.status === 401
        ? "this page needs its token: open the link with ?t=... on it"
        : "cannot reach the session: " + res.status));
      return;
    }
    f = await res.json();
  } catch (e) {
    applyReply(() => banner("cannot reach the session: " + e));
    return;
  }
  applyReply(() => paintFleet(f));
}

// paintFleet applies one fleet reply. It runs through applyReply, so a reply
// that lands after the hide paints nothing and builds no grid.
function paintFleet(f) {
  fleet = f;
  paintWaiting(f);
  banner(f.error || "");
  noteSeen(f);
  // Both views are stale now; only the one on screen is painted.
  dirty.panes = true;
  dirty.box = true;
  renderVisible();
  renderNeeds(f);
  if (thumbsOn() && tab === "panes") renderThumbs(f);
  $("session").textContent = "dm " + f.session;
  renderSummary(f);
  applyReadOnly(!!f.readOnly);
  if (pane) {
    if (!f.panes.some((p) => p.id === pane.id)) closePane();
    else {
      renderPaneChrome();
      renderPaneActions();
      syncAsk();
      // A pane the fleet now calls an agent may have written its first session
      // line since the last try, so the page asks again rather than staying on
      // the screen for good.
      const row = f.panes.find((p) => p.id === pane.id);
      if (row && hasSession(row) && pane.session === "none") pollSession();
    }
  }
}


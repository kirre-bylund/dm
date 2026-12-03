/* global $, closePictures, dirty, dismissSheet, el, fleet, hidePlan, isPlanPath, openShells, paneRow, planAddress, renderBox, renderThumbs, setTabPlan, shelfOpen, showPlan, tab, thumbsOn */
/* exported applyReadOnly, NEED_STATES, paneHash, setTab */
/* eslint-disable no-unused-vars -- exported to the other classic scripts */

// applyReadOnly hides the commands that write, so the page never offers a tap
// that answers 403. Views stay: the view switch, the picture toggle and the
// fold only read, and a read only page that hid them would hide the session
// itself.
const writeControls = ["sheet-open", "compose", "send", "pane-actions", "pane-stop"];

function applyReadOnly(ro) {
  for (const id of writeControls) {
    $(id).style.display = ro ? "none" : "";
  }
  if (ro) dismissSheet();
}

// STATE_WORDS are the five words a row paints. A pane with any other state, an
// idle shell or one that never reported, has no word this page can print.
const STATE_WORDS = ["note", "working", "blocked", "done", "error"];

// STATE_RANK puts the rows that want a decision first.
const STATE_RANK = { blocked: 0, error: 1, working: 2, done: 3, note: 4 };

// stateOf is the word one pane paints, or "" when it has no agent status. The
// dot and the word are one thing, so a row with no word paints no dot either.
function stateOf(p) {
  return STATE_WORDS.indexOf(p.status) >= 0 ? p.status : "";
}

// paneHash is the address of the panes view with a pane open in it.
function paneHash(id) {
  return "#panes&pane=" + encodeURIComponent(id);
}

// setTab shows one view. It repaints the view it shows when a newer fleet left
// it stale, and touches nothing the other view paints. The plan is the third
// view: it fetches its own markup and keeps its own poll, so this only hands it
// the switch and the address.
function setTab(next, address) {
  const want = next === "box" ? "box" : next === "plan" ? "plan" : "panes";
  const on = $("tab-" + want);
  for (const t of document.querySelectorAll("nav.tabs a")) {
    t.setAttribute("aria-selected", t === on ? "true" : "false");
  }
  if (want === tab && document.body.classList.contains("tab-" + want)) return;
  tab = want;
  document.body.classList.toggle("tab-panes", tab === "panes");
  document.body.classList.toggle("tab-box", tab === "box");
  document.body.classList.toggle("tab-plan", tab === "plan");
  // The address follows the view. The plan is a real path and the other two
  // are hashes, so a switch across that line is a history entry, not a load.
  if (tab === "plan") {
    if (!isPlanPath() && !address) history.pushState({ tab: "plan" }, "", planAddress());
    showPlan(address);
  } else {
    if (isPlanPath()) history.pushState({ tab: tab }, "", "/#" + tab);
    hidePlan();
  }
  if (!fleet) return;
  renderSummary(fleet);
  renderVisible();
  // The picture grid belongs to the panes view: leaving it hangs up the
  // stream, and coming back builds the grid again.
  if (tab === "panes" && thumbsOn()) renderThumbs(fleet);
  else closePictures();
}

// renderVisible paints the view on screen and leaves the other one stale.
function renderVisible() {
  if (!fleet) return;
  if (tab === "panes" && dirty.panes) {
    renderPanes(fleet);
    dirty.panes = false;
  }
  if (tab === "box" && dirty.box) {
    renderBox(fleet);
    dirty.box = false;
  }
}

// renderSummary is the header line: the state counts on the panes tab, and the
// box entries waiting on a decision on the box tab.
function renderSummary(f) {
  $("counts").textContent = tab === "box" ? boxSummary(f) : paneSummary(f);
}

// paneSummary names each state the fleet holds, blocked and error first. It
// counts the same five words a row paints, and names the panes leaving that
// column empty as well, so the line matches the list a thumb scrolls.
function paneSummary(f) {
  const counts = {};
  let quiet = 0;
  for (const p of f.panes) {
    const s = stateOf(p);
    if (s) counts[s] = (counts[s] || 0) + 1;
    else quiet++;
  }
  const order = ["blocked", "error", "working", "done", "note"];
  const parts = [];
  for (const s of order) {
    if (counts[s]) parts.push(counts[s] + " " + s);
  }
  if (quiet > 0) parts.push(quiet + " no agent");
  return parts.length > 0 ? parts.join("  ") : "no panes";
}

// boxSummary counts the entries that want an answer: the lanes that left a
// message blocked or in error.
function boxSummary(f) {
  let n = 0;
  for (const e of f.box) {
    if (e.state === "blocked" || e.state === "error") n++;
  }
  return n + " waiting";
}

// ACCENTS is how many accent slots the rail carries. A project's carried slot
// names its hue, and the page paints the same six colours.
const ACCENTS = 6;

// NEED_STATES are the two states that want a decision now. A pane in either one
// is pinned in the strip, so it is never below a fold.
const NEED_STATES = ["blocked", "error"];

// accentOf is the class that carries a project's hue. Slot zero is the first
// accent, and a row that carries no slot lands there too.
function accentOf(p) {
  const slot = (p.projectAccent || 0) % ACCENTS;
  return "a" + (slot < 0 ? slot + ACCENTS : slot);
}

// sortWithin is one project's row order: the states that want a decision first,
// then the id, which is the rail's own tie break.
function sortWithin(a, b) {
  const d = (STATE_RANK[stateOf(a)] ?? 5) - (STATE_RANK[stateOf(b)] ?? 5);
  return d !== 0 ? d : a.id.localeCompare(b.id);
}

// projectGroups folds the fleet into one group per project, in the rail's own
// order: the first pane's place decides where a project sits.
function projectGroups(panes) {
  const groups = new Map();
  for (const p of panes) {
    const key = p.project || "";
    let g = groups.get(key);
    if (!g) {
      g = { key, name: p.project || "no project", accent: accentOf(p), panes: [] };
      groups.set(key, g);
    }
    g.panes.push(p);
  }
  return [...groups.values()];
}

// renderPanes lists the fleet by project. Every blocked or error pane is pinned
// in the strip as well, so the rows a phone must not miss are on the first
// screen whichever project owns them.
function renderPanes(f) {
  const box = $("panes");
  box.textContent = "";
  // The shelf holds panes set aside: they belong to no project and to no
  // window, so they sit under the fleet rather than inside a project section.
  const live = f.panes.filter((p) => !p.shelf);
  const shelved = f.panes.filter((p) => p.shelf);
  if (live.length === 0 && shelved.length === 0) {
    box.append(el("div", "empty", "no panes"));
    return;
  }
  for (const g of projectGroups(live)) box.append(projectSection(g));
  if (shelved.length > 0) box.append(shelfSection(shelved));
}

// shelfCount is the shelf heading's own summary: how many panes it sets aside.
function shelfCount(n) {
  return n + (n === 1 ? " shelved pane" : " shelved panes");
}

// shelfSection is the shelf: a heading with its count and a fold that starts
// closed, then one row per shelved pane. A shelved pane still owns its PTY, so
// its row opens exactly like a live one: the same transcript or screen, and the
// same input row.
function shelfSection(panes) {
  const sec = el("section", "shelf");
  const btn = el("button", "fold");
  btn.type = "button";
  btn.setAttribute("aria-expanded", shelfOpen ? "true" : "false");
  btn.append(el("span", "caret", shelfOpen ? "\u25be" : "\u25b8"));
  btn.append(el("span", "", "shelf"));
  btn.append(el("span", "scount", shelfCount(panes.length)));
  btn.addEventListener("click", () => {
    shelfOpen = !shelfOpen;
    dirty.panes = true;
    renderVisible();
  });
  sec.append(btn);
  if (shelfOpen) for (const p of panes) sec.append(paneRow(p));
  return sec;
}

// hasSession is the fleet's answer to the only question the fold asks: does
// this pane have a session to read. The field is the server's: hasSession, true
// when the pane's snapshot carries a session file. The agent flag is a
// different question, because a pane can report a session and no status.
function hasSession(p) {
  return !!p.hasSession;
}

// projectSection is one project: its accent mark, its name, the count of panes
// and agents it holds, then its rows and its folded shells.
function projectSection(g) {
  const sec = el("section", "project");
  const head = el("h2", "proj " + g.accent);
  head.append(el("span", "mark"));
  head.append(el("span", "pname", g.name));
  head.append(el("span", "pcount", sectionCount(g.panes)));
  sec.append(head);
  const agents = g.panes.filter(hasSession).sort(sortWithin);
  const shells = g.panes.filter((p) => !hasSession(p));
  for (const p of agents) sec.append(paneRow(p));
  if (shells.length > 0) {
    sec.append(shellFold(g, shells.length));
    if (openShells.has(g.key)) for (const p of shells.sort(sortWithin)) sec.append(paneRow(p));
  }
  return sec;
}

// sectionCount is a project's own summary: how many panes it holds and how many
// of them carry a session, which is what makes a pane an agent to the phone.
function sectionCount(panes) {
  const n = panes.length;
  const agents = panes.filter(hasSession).length;
  return n + (n === 1 ? " pane" : " panes") + ", " + agents + (agents === 1 ? " agent" : " agents");
}

// shellFold is the line a project's shell panes fold to. It is one tap target
// that opens their rows, so a folder is still reachable without a row each.
function shellFold(g, count) {
  const open = openShells.has(g.key);
  const btn = el("button", "fold");
  btn.type = "button";
  btn.setAttribute("aria-expanded", open ? "true" : "false");
  btn.append(el("span", "caret", open ? "\u25be" : "\u25b8"));
  btn.append(el("span", "", count + (count === 1 ? " shell pane" : " shell panes")));
  btn.addEventListener("click", () => {
    if (open) openShells.delete(g.key);
    else openShells.add(g.key);
    dirty.panes = true;
    renderVisible();
  });
  return btn;
}


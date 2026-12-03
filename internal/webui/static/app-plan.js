/* global $, applyReply, banner, fetchAPI, route, timers */
/* exported hidePlan, isPlanPath, planAddress, planPath, pollPlan, renderPlan, showPlan */
/* eslint-disable no-unused-vars -- exported to the other classic scripts */

// The plan is the app's third view, not a page of its own. Its address is a
// real path (/plan/...), so a handed link opens the app on the plan and a
// reload lands there, and its markup is the server's fragment, fetched into the
// page the way a poll swaps one. The server keeps the only renderer.

// planPath is the plan route on screen. A reader who leaves the tab and comes
// back lands where they were, not on the fleet.
let planPath = "/plan/";

// planLive says whether what is on screen changes under the reader: the fleet
// and an encounter do, a unit is a record and loads once.
let planLive = true;

// drawnPath is the plan route the view already holds. A tab switch back to a
// plan the page has does not fetch it again: the poll refreshes it within one
// tick, and a reader who flipped tabs should not wait for a round trip.
let drawnPath = "";

// isPlanPath is true when the address bar holds a plan route.
function isPlanPath() {
  return location.pathname.startsWith("/plan");
}

// planAddress is the address the view holds, which the tab switch pushes.
function planAddress() {
  return planPath;
}

// showPlan puts the plan on screen and starts its poll. The tab switch calls
// it, so a reader who comes back from the panes sees the plan they left.
function showPlan(address) {
  if (address) planPath = address;
  if (drawnPath !== planPath) {
    drawnPath = planPath;
    fetchPlan(planPath);
  }
  if (!timers.plan) timers.plan = setInterval(pollPlan, 2000);
}

// hidePlan stops the poll. The markup stays, so coming back paints at once and
// the poll refreshes it a moment later.
function hidePlan() {
  if (timers.plan) {
    clearInterval(timers.plan);
    timers.plan = null;
  }
}

// renderPlan moves the view to one plan route. A link inside the plan passes
// push, so the back gesture walks the plan the reader visited.
function renderPlan(path, push) {
  planPath = path;
  drawnPath = path;
  if (push) history.pushState({ plan: path }, "", path);
  fetchPlan(path);
}

// pollPlan refreshes a plan that changes: the fleet and one encounter. A unit
// page is a record, so the poll leaves it alone.
function pollPlan() {
  if (document.hidden || !planLive) return;
  fetchPlan(planPath);
}

// fetchPlan asks for the fragment and swaps it into the view. A 404 is the
// server's "not found" fragment, which is a full answer: it is shown, not
// thrown away, so a stale link lands on a page that says so.
async function fetchPlan(route) {
  if (document.hidden) return;
  const path = route + (route.includes("?") ? "&" : "?") + "frag=1";
  let html;
  try {
    const res = await fetchAPI(path);
    if (res.status !== 200 && res.status !== 404) {
      throw new Error(res.status);
    }
    html = await res.text();
  } catch (e) {
    applyReply(() => banner("the plan stopped answering: " + e));
    return;
  }
  // A reply for a route the reader already left is dropped, so a slow fleet
  // answer cannot land on the encounter that replaced it.
  applyReply(() => {
    if (route === planPath) paintPlan(html);
  });
}

// paintPlan swaps one fragment in. The fragment roots at #live, which is what
// the poll replaces; a fragment without it is the whole body.
function paintPlan(html) {
  const doc = new DOMParser().parseFromString(html, "text/html");
  const next = doc.getElementById("live") || doc.body;
  planLive = next.getAttribute("data-live") === "1";
  const host = $("live");
  if (!host) return;
  host.replaceChildren(...[...next.childNodes].map((n) => document.importNode(n, true)));
  host.setAttribute("data-live", planLive ? "1" : "");
  banner("");
  // A fragment never reaches the server, so the row an address names is
  // scrolled to here, after the markup it points at exists.
  const hash = location.hash;
  if (hash.length > 1) {
    const row = document.querySelector(hash);
    if (row) row.scrollIntoView();
  }
}

// The plan's own links navigate in place: a plan route is a view switch, not a
// page load. Anything else is the browser's, including the lane link that
// leaves for the panes tab.
$("view-plan").addEventListener("click", (e) => {
  if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  const a = e.target.closest("a[href]");
  if (!a) return;
  const url = new URL(a.href, location.href);
  if (url.origin !== location.origin) return;
  // A link to one of the app's own tabs, such as a lane's pane, switches the
  // view in this page instead of loading it: the hash is the whole address.
  if (url.pathname === "/" && (url.hash.startsWith("#panes") || url.hash.startsWith("#box"))) {
    e.preventDefault();
    history.pushState({ tab: url.hash.slice(1) }, "", url.pathname + url.hash);
    route();
    return;
  }
  if (!url.pathname.startsWith("/plan")) return;
  e.preventDefault();
  const path = url.pathname + url.search;
  renderPlan(path, true);
  // The hash is a row's address, and the row arrives with the fragment, so it
  // joins the entry after the swap rather than replacing the view's own path.
  if (url.hash) history.replaceState({ plan: path }, "", path + url.hash);
});

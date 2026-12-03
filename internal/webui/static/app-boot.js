/* global $, activeScroll, attachImage, closePane, closePictures, closeSheet, closeTextStream, composePost, dismissSheet, fleet, jumpLatest, loadFleet, loadNotify, loadOlder, markFollow, notifyOn, openPane, openSheet, paintNotify, pane, refreshPane, renderPaneActions, renderThumbs, repaintThumbs, repaintTimer, route, sendGrow, sendText, setCollapsed, setTab, setThumbs, sheetOpen, startTimers, stopPane, stopTimers, storedCollapsed, storedNotify, tab, thumbsOn, toggleNotify */

$("pane-close").addEventListener("click", () => closePane());
$("pane-stop").addEventListener("click", stopPane);
$("pane-collapse").addEventListener("click", () => {
  setCollapsed(!$("pane").classList.contains("collapsed"));
});
// Every view scrolls on its own, and the follow rule reads whichever is on
// screen.
for (const box of ["text", "transcript", "activity"]) {
  $(box).addEventListener("scroll", () => {
    if (!pane || activeScroll() !== $(box)) return;
    markFollow();
    // The screen view holds the scrollback above it, so the top of the box is
    // how a reader asks for older rows. The view stays where it was: the rows
    // that arrive land above it.
    if (box === "text" && $(box).scrollTop <= 0) loadOlder();
  });
}
$("latest").addEventListener("click", jumpLatest);
$("send-submit").addEventListener("click", () => sendText());
$("send-attach").addEventListener("click", () => $("send-image").click());
$("send-image").addEventListener("change", (e) => {
  const file = e.target.files && e.target.files[0];
  // The input is emptied so the same picture picked twice still fires.
  e.target.value = "";
  attachImage(file);
});
// Enter inserts a newline in the textarea and sends nothing: a phone that
// types a block needs the newline more than it needs the early submit. The send
// control is what sends, and it sends the block as one paste.
$("send-text").addEventListener("input", sendGrow);
$("sheet-open").addEventListener("click", openSheet);
$("thumbs-toggle").addEventListener("click", () => setThumbs(!thumbsOn()));
window.addEventListener("orientationchange", () => {
  // The composer's cap is a share of the window, so it is refitted at once.
  sendGrow();
  // Text re-wraps on its own; only the pictures need repainting. The handle is
  // held so a hide inside the window clears it: a hidden page runs no timer.
  if (document.hidden || !thumbsOn()) return;
  clearTimeout(repaintTimer);
  repaintTimer = setTimeout(() => {
    repaintTimer = null;
    repaintThumbs();
  }, 250);
});
window.addEventListener("resize", () => {
  // A resize while hidden must not reopen the stream the hide closed.
  if (document.hidden || !fleet || !thumbsOn() || tab !== "panes") return;
  renderThumbs(fleet);
  repaintThumbs();
});
// reload fetches the page and its script again. The server sends both with no
// cache, so one tap is what an installed app otherwise needs a force-quit for.
$("app-reload").addEventListener("click", () => location.reload());
$("notify-toggle").addEventListener("click", toggleNotify);
$("sheet-close").addEventListener("click", dismissSheet);
$("sheet").addEventListener("click", (e) => {
  // A tap outside the panel is the sheet's own dismiss.
  if (e.target === $("sheet")) dismissSheet();
});
$("compose").addEventListener("submit", composePost);
window.addEventListener("hashchange", route);
window.addEventListener("popstate", () => {
  if (sheetOpen) closeSheet();
  route();
});
// The tab bar is the view switch. Each tab is still a link, so a middle click
// or a long press opens its address; the plain click switches in place and
// leaves the history entry, which is what the back gesture needs.
for (const t of document.querySelectorAll("nav.tabs a")) {
  t.addEventListener("click", (e) => {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    setTab(t.id === "tab-box" ? "box" : t.id === "tab-plan" ? "plan" : "panes");
  });
}
document.addEventListener("visibilitychange", () => {
  if (document.hidden) {
    // A rotation a moment ago may have armed the repaint; it goes with the
    // rest, so nothing runs while the page is in a pocket. Replies already in
    // flight are dropped by applyReply, not here.
    if (repaintTimer) {
      clearTimeout(repaintTimer);
      repaintTimer = null;
    }
    stopTimers();
    closePictures();
    closeTextStream();
    return;
  }
  loadFleet();
  refreshPane();
  startTimers();
});

setCollapsed(storedCollapsed());
renderPaneActions();

// The address bar carries the tab, so a reload lands where the reader stood; a
// page opened without one starts on the panes.
route();
if (!location.hash) {
  history.replaceState(null, "", location.pathname + location.search + "#" + tab);
}

// The switch starts from the device, not from the URL: a subscription made in
// an earlier visit is what it shows.
notifyOn = storedNotify();
paintNotify();
loadNotify();

// A reloaded page carries no token in the query, and the cookie is the
// credential. The fleet answers 401 when neither is usable, and that is where
// the token hint comes from.
loadFleet();

// The plan viewer links a lane here with ?pane=. Open it, so the reader lands on
// that lane's transcript instead of on a list to search. A pane that is gone by
// the time the fleet answers is closed by the reply, not by this line.
const wanted = new URLSearchParams(location.search).get("pane");
if (wanted) openPane(wanted);
startTimers();

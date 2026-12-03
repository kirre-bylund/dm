/* global $, api, applyReply, closePane, decodeColour, DEFAULT_BG, DEFAULT_FG, el, fleet, isPlanPath, loadFleet, MARK_MS, openPane, pane, paneHash, pollMarks, pollSession, pollText, queryToken, REFRESH_MS, setTab, setView, showPlan, stateOf, tab, TEXT_POLL_MS, timers, TOKEN */
/* exported repaintThumbs, route, setThumbs, startTimers, thumbsOn */
/* eslint-disable no-unused-vars -- exported to the other classic scripts */

// paintShot draws one snapshot into a canvas. Runs of equally styled cells
// share one rectangle, so a screen of text costs a few fills per row.
function paintShot(canvas, snap) {
  const dpr = Math.min(2, window.devicePixelRatio || 1);
  const w = canvas.clientWidth || 1;
  const h = canvas.clientHeight || 1;
  if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
    canvas.width = Math.round(w * dpr);
    canvas.height = Math.round(h * dpr);
  }
  const ctx = canvas.getContext("2d");
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.fillStyle = DEFAULT_BG;
  ctx.fillRect(0, 0, w, h);

  const cols = snap.cw || 1;
  const rows = snap.ch || 1;
  const cw = w / cols;
  const ch = h / rows;
  const styles = snap.y || [];

  for (let y = 0; y < rows; y++) {
    const row = snap.l[y];
    if (!row || !row.c) continue;
    for (let x = 0; x < row.c.length; x++) {
      const cell = row.c[x];
      if (cell === null || cell === "") continue;
      if (typeof cell === "object" && cell.k) continue; // a wide cell's second slot
      const text = typeof cell === "string" ? cell : (cell.c || "");
      const st = typeof cell === "object" && cell.s ? styles[cell.s] : null;
      const bg = (st && decodeColour(st.b)) || null;
      const fg = (st && decodeColour(st.f)) || DEFAULT_FG;
      if (bg) {
        ctx.fillStyle = bg;
        ctx.fillRect(Math.floor(x * cw), Math.floor(y * ch), Math.ceil(cw) + 1, Math.ceil(ch) + 1);
      }
      if (text.trim() !== "") {
        ctx.fillStyle = fg;
        ctx.fillRect(Math.floor(x * cw), Math.floor(y * ch) + 1, Math.max(1, cw - 0.5), Math.max(1, ch - 2));
      }
    }
  }
}

// thumbState is the live picture view: the grid, its one stream and its tiles.
const thumbState = { on: false, es: null, tiles: new Map() };

// thumbsOn reports whether the picture grid is showing.
function thumbsOn() {
  return thumbState.on;
}

// MIN_TILE is the smallest tile a thumb can hit. A grid whose tiles fall below
// it is a picture, not a set of links: it keeps the desk's arrangement, the
// tiles stop being links, and the pane list below it stays the way in.
const MIN_TILE = 44;

// renderThumbs builds the grid from the fleet's active window. Tiles keep the
// arrangement the desk shows, normalised to the box the panes cover, so the
// rail and the tab bar do not eat the phone's screen. One stream carries every
// tile.
function renderThumbs(f) {
  // The one place this page creates an EventSource, and it will not do it on a
  // hidden page.
  return applyReply(() => paintThumbs(f));
}

// paintThumbs builds the grid and its stream. It runs through renderThumbs.
function paintThumbs(f) {
  const box = $("thumbs");
  // The fleet publishes the stream's pane limit, so the grid asks for exactly
  // the panes it paints, first ones first. One place decides; both agree.
  let panes = f.panes.filter((p) => p.active && p.rect && p.rect.w > 0 && p.rect.h > 0);
  if (f.maxPictures > 0) panes = panes.slice(0, f.maxPictures);
  const wanted = panes.map((p) => p.id).join(",");
  if (box.dataset.panes === wanted && thumbState.es) {
    // Same panes, new boxes: the desk or a claim moved them, so move the tiles
    // instead of rebuilding the grid and its stream.
    positionTiles(panes);
    applyTileRule();
    return;
  }
  // Close the old stream before the key moves, so the key always names the set
  // the live stream carries. A poll that changes nothing keeps its one stream.
  closePictures();
  box.dataset.panes = wanted;
  box.textContent = "";
  if (panes.length === 0) {
    box.append(el("div", "empty", "no panes in the active window"));
    return;
  }

  for (const p of panes) {
    // No href yet: applyTileRule links a tile only once it measures thumb sized.
    const tile = el("a", "tile");
    const frame = el("div", "frame");
    const state = stateOf(p);
    const label = el("div", "label", (p.name || p.app || p.id) + (state ? "  " + state : ""));
    const canvas = el("canvas");
    frame.append(label, canvas);
    tile.append(frame);
    box.append(tile);
    thumbState.tiles.set(p.id, { pane: p.id, tile, canvas, snap: null });
  }
  positionTiles(panes);
  applyTileRule();

  const es = new EventSource(api("/api/thumbs?panes=" + encodeURIComponent(wanted)));
  thumbState.es = es;
  es.onerror = () => {
    // A stream cannot retry itself with the token, so a page whose cookie did
    // not stick flips the fallback here and rebuilds once.
    if (queryToken || !TOKEN) return;
    applyReply(() => {
      queryToken = true;
      closePictures();
      if (fleet) renderThumbs(fleet);
    });
  };
  es.addEventListener("shot", (ev) => {
    const d = JSON.parse(ev.data);
    applyReply(() => {
      const t = thumbState.tiles.get(d.pane);
      if (!t || !d.snap) return;
      t.tile.classList.remove("gone");
      t.snap = d.snap;
      paintShot(t.canvas, d.snap);
    });
  });
  es.addEventListener("gone", (ev) => {
    const d = JSON.parse(ev.data);
    applyReply(() => {
      const t = thumbState.tiles.get(d.pane);
      if (t) t.tile.classList.add("gone");
    });
  });
  es.addEventListener("end", () => {
    es.close();
    if (thumbState.es === es) thumbState.es = null;
  });
}

// closePictures hangs up the grid's stream and forgets its tiles, so a page in
// a pocket holds no connection. The pane key stays: it names the set the tiles
// were built for, and the guard above reads it with the stream's own state.
function closePictures() {
  if (thumbState.es) thumbState.es.close();
  thumbState.es = null;
  thumbState.tiles.clear();
}

// applyTileRule makes a tile a link only when it is a thumb sized target. A
// dense grid keeps its picture and gives up its links, so a stray tap cannot
// open a pane nobody meant to open, and the pane list below the grid stays
// visible as the way in.
function applyTileRule() {
  let live = thumbState.tiles.size > 0;
  for (const t of thumbState.tiles.values()) {
    const box = t.tile.getBoundingClientRect();
    if (box.width < MIN_TILE || box.height < MIN_TILE) live = false;
  }
  document.body.classList.toggle("grid-live", live);
  for (const t of thumbState.tiles.values()) {
    if (live) t.tile.href = paneHash(t.pane);
    else t.tile.removeAttribute("href");
  }
}

// positionTiles places the tiles by their boxes, normalised to the box the
// panes cover, so the rail and the tab bar do not eat the phone's screen.
function positionTiles(panes) {
  let x0 = Infinity, y0 = Infinity, x1 = 0, y1 = 0;
  for (const p of panes) {
    x0 = Math.min(x0, p.rect.x);
    y0 = Math.min(y0, p.rect.y);
    x1 = Math.max(x1, p.rect.x + p.rect.w);
    y1 = Math.max(y1, p.rect.y + p.rect.h);
  }
  const gw = x1 - x0 || 1;
  const gh = y1 - y0 || 1;
  for (const p of panes) {
    const t = thumbState.tiles.get(p.id);
    if (!t) continue;
    t.tile.style.left = ((p.rect.x - x0) / gw) * 100 + "%";
    t.tile.style.top = ((p.rect.y - y0) / gh) * 100 + "%";
    t.tile.style.width = (p.rect.w / gw) * 100 + "%";
    t.tile.style.height = (p.rect.h / gh) * 100 + "%";
  }
}

// repaintThumbs repaints every tile from the last picture it had. A rotation
// changes the canvas size without a new frame from a quiet pane, so without
// this a rotated phone keeps a stretched or one pixel picture.
function repaintThumbs() {
  for (const t of thumbState.tiles.values()) {
    if (t.snap) paintShot(t.canvas, t.snap);
  }
}

// setThumbs shows or hides the picture grid and its stream.
function setThumbs(on) {
  thumbState.on = on;
  document.body.classList.toggle("thumbs", on);
  $("thumbs-toggle").classList.toggle("on", on);
  if (!on) {
    closePictures();
    document.body.classList.remove("grid-live");
    $("thumbs").textContent = "";
    delete $("thumbs").dataset.panes;
    return;
  }
  // The grid only exists in the panes view, so the box tab opens no stream.
  if (fleet && tab === "panes") renderThumbs(fleet);
}

// startTimers arms the polls the visible view needs, and only those: the screen
// reads the pane's text, the two session views read its session. A hidden page
// arms none, so a phone in a pocket makes no request and runs no timer.
function startTimers() {
  stopTimers();
  // The mark clock runs whether or not the page is visible: it is the one thing
  // a hidden tab still does, so a reader learns a question landed while they
  // were in another app.
  timers.mark = setInterval(pollMarks, MARK_MS);
  if (document.hidden) return;
  timers.fleet = setInterval(loadFleet, REFRESH_MS);
  if (!pane) return;
  if (pane.view !== "screen") {
    // The two session views read the session. A pane with no session has
    // nothing to ask for, whatever view it is showing.
    if (pane.session !== "none") timers.session = setInterval(pollSession, TEXT_POLL_MS);
    return;
  }
  // A record pane's screen is pushed by its stream: no poll to arm.
  if (!pane.recs) timers.text = setInterval(pollText, TEXT_POLL_MS);
  // A session that failed to read is a state to retry, not a verdict: the pane
  // keeps asking while it is open, so a file a live writer is in the middle of
  // lands on the transcript again without the reader tapping anything.
  if (pane.session === "failed") timers.session = setInterval(pollSession, TEXT_POLL_MS);
}

function stopTimers() {
  for (const k of Object.keys(timers)) {
    if (timers[k]) clearInterval(timers[k]);
    timers[k] = null;
  }
}

// route shows the tab and the view the address bar names, and opens the pane it
// names. The hash is the whole view: #panes, #box, #panes&pane=w1p1, and
// #panes&pane=w1p1&view=activity for one of a pane's three views. The plan is
// the one view with a path of its own, so its routes are read first.
function route() {
  // A hash that names a tab wins over a plan path: that is the plan's own
  // "the session" link leaving for the panes without a load.
  const hashTab = location.hash.slice(1).split("&")[0];
  if (isPlanPath() && hashTab !== "panes" && hashTab !== "box") {
    setTab("plan", location.pathname + location.search);
    return;
  }
  // A link from before the tabs still names a pane alone, so it opens that pane
  // on the panes tab.
  const parts = location.hash.slice(1).split("&");
  if (parts[0].startsWith("pane=")) parts.unshift("panes");
  setTab(parts[0]);
  const m = /^pane=(.+)$/.exec(parts[1] || "");
  const id = m ? decodeURIComponent(m[1]) : "";
  const vm = /^view=(.+)$/.exec(parts[2] || "");
  const view = vm ? decodeURIComponent(vm[1]) : "";
  if (id && (!pane || pane.id !== id)) openPane(id, view);
  else if (id && view) setView(view);
  else if (!id && pane) closePane(false);
}


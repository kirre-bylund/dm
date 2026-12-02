/* global $, banner, disarm, fetchAPI, pane */
/* exported attachImage, decodeColour, DEFAULT_BG, DEFAULT_FG, sendText */
/* eslint-disable no-unused-vars -- exported to the other classic scripts */

// SEND_ROWS is how many rows the composer grows to before it scrolls inside
// itself. SEND_VH caps that on a short window first, so a landscape phone never
// gives the composer half the screen.
const SEND_ROWS = 6;
const SEND_VH = 0.3;

// sendGrow fits the composer to its text: one row at rest, which is the height
// the row always had, then a row per line up to six rows or 30vh, then the box
// scrolls inside itself. The cap is computed here as well as in the page's
// stylesheet, because the overflow answer is this function's.
function sendGrow() {
  const box = $("send-text");
  const cs = getComputedStyle(box);
  const line = parseFloat(cs.lineHeight) || 21;
  const pad = parseFloat(cs.paddingTop) + parseFloat(cs.paddingBottom);
  const edge = parseFloat(cs.borderTopWidth) + parseFloat(cs.borderBottomWidth);
  const cap = Math.min(SEND_ROWS * line + pad + edge, window.innerHeight * SEND_VH);
  // auto first: scrollHeight then reports the text's own height, not the height
  // the last call pinned.
  box.style.height = "auto";
  const want = box.scrollHeight + edge;
  box.style.height = Math.min(want, cap) + "px";
  box.style.overflowY = want > cap ? "auto" : "hidden";
}

// sendText sends what the composer holds. One line goes as a typed command, the
// way it always did: the text, then one enter. A block with a newline goes as
// one paste and then one enter, so the program receives the block whole and
// submits once. A paste that failed is not followed by the enter: that would
// submit whatever the pane already holds.
async function sendText() {
  const input = $("send-text");
  const text = input.value;
  if (!pane || !text) return;
  disarm();
  if (text.includes("\n")) {
    if (await post("/api/msg", { pane: pane.id, text, paste: true })) {
      await post("/api/msg", { pane: pane.id, text: "", enter: true });
    }
  } else {
    await post("/api/msg", { pane: pane.id, text, enter: true });
  }
  input.value = "";
  sendGrow();
}

// attachImage sends one picture to the daemon and puts the path it answers in
// the input. A pane cannot receive a picture, and pi's read tool sends these
// four types as attachments, so a path is the whole handoff: the reader adds
// the words that say what to do with it, then sends.
async function attachImage(file) {
  if (!file || !pane) return;
  banner("");
  let res;
  try {
    res = await fetchAPI("/api/upload", {
      method: "POST",
      headers: { "Content-Type": file.type || "application/octet-stream" },
      body: file,
    });
  } catch (e) {
    banner("picture failed: " + e);
    return;
  }
  if (!res.ok) {
    banner("picture failed: " + (await res.text()));
    return;
  }
  const doc = await res.json();
  const input = $("send-text");
  input.value = input.value ? input.value + " " + doc.path : doc.path;
  sendGrow();
  input.focus();
}

// post writes one key message into the pane, reports a refusal in the banner
// and answers whether it landed, so a caller that sends two frames in order can
// stop at the first one that failed.
async function post(path, body) {
  try {
    const res = await fetchAPI(path, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
    if (!res.ok) {
      banner(await res.text());
      return false;
    }
    banner("");
    return true;
  } catch (e) {
    banner("send failed: " + e);
    return false;
  }
}

// BASE is the 16-colour ANSI palette a terminal starts from.
const BASE = [
  "#000000", "#cd3131", "#0dbc79", "#e5e510", "#2472c8", "#bc3fbc", "#11a8cd", "#e5e5e5",
  "#666666", "#f14c4c", "#23d18b", "#f5f543", "#3b8eea", "#d670d6", "#29b8db", "#ffffff",
];

// CUBE is the per-channel level of the 6x6x6 colour cube above index 16.
const CUBE = [0, 95, 135, 175, 215, 255];

// palette resolves a 256-colour index.
function palette(n) {
  if (n < 16) return BASE[n];
  if (n < 232) {
    const i = n - 16;
    return "rgb(" + CUBE[Math.floor(i / 36)] + "," + CUBE[Math.floor(i / 6) % 6] + "," + CUBE[i % 6] + ")";
  }
  const v = 8 + (n - 232) * 10;
  return "rgb(" + v + "," + v + "," + v + ")";
}

// decodeColour resolves the pane's packed colour: 0 default, 1+n a palette
// index, and 1<<24|rgb a true colour. The packing is vt's; it is opaque here.
function decodeColour(v) {
  if (!v) return null;
  if (v & 0x1000000) {
    const rgb = (v & 0xffffff).toString(16).padStart(6, "0");
    return "#" + rgb;
  }
  return palette(v - 1);
}

const DEFAULT_FG = "#d7dee5";
const DEFAULT_BG = "#101418";


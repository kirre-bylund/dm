/* global $, activeScroll, actRow, agoOf, askRow, clockOf, costText, durText, el, iconOf, markFollow, pane */
/* exported closeTextStream */
/* eslint-disable no-unused-vars -- exported to the other classic scripts */

// closeTextStream hangs up one pane's record stream, so a page in a pocket
// holds no connection.
function closeTextStream(at = pane) {
  if (!at || !at.recSource) return;
  at.recSource.close();
  at.recSource = null;
}

// paintTurns rebuilds both session views from the turns on hand, so switching
// between them costs no request. A reader who scrolled up keeps their place; a
// reader at the bottom keeps following it.
function paintTurns() {
  if (!pane) return;
  const box = activeScroll();
  const keep = box ? box.scrollTop : 0;
  const follow = !pane.hold;
  paintTranscript(pane);
  paintActivity(pane);
  keepScroll(pane, keep, follow);
  markFollow();
}

// keepScroll restores the reader's place after a rebuild, and follows the edge
// when they were already there. The transcript follows its bottom, the activity
// its top. The follow gets a second pass on the next frame: a box that lands in
// this paint can measure taller once the browser has settled it, and a single
// pass then stops short of the newest line.
function keepScroll(at, keep, follow) {
  const box = activeScroll();
  if (!box) return;
  const top = pane && pane.view === "activity";
  if (!follow) {
    box.scrollTop = keep;
    return;
  }
  box.scrollTop = top ? 0 : box.scrollHeight;
  requestAnimationFrame(() => {
    if (pane !== at || document.hidden) return;
    const again = activeScroll();
    if (!again) return;
    again.scrollTop = top ? 0 : again.scrollHeight;
    markFollow();
  });
}

// paintTranscript is one block per turn, oldest first: who and when, the ask in
// a quoted block, the steps in order, the unfinished step as a live row, and the
// numbers that close the turn.
function paintTranscript(at) {
  const box = $("transcript");
  box.textContent = "";
  if (!at.turns.length) {
    box.append(el("div", "empty", "no turns yet"));
    return;
  }
  const body = el("div", "body");
  const total = at.turns.length;
  at.turns.forEach((t, i) => body.append(turnBlock(t, i, total, at)));
  box.append(body);
}

// finishedSteps are a turn's finished steps. The payload copies the unfinished
// step into live and leaves it at the end of steps as well, so the page drops
// that copy and paints the live row once. A live step this page cannot find at
// the end of the list keeps every step: a duplicate is better than a lost one.
function finishedSteps(t) {
  const steps = t.steps || [];
  const live = t.live;
  if (!live || steps.length === 0) return steps;
  const last = steps[steps.length - 1];
  const same = last.kind === live.kind && last.tool === live.tool && last.summary === live.summary;
  return same ? steps.slice(0, steps.length - 1) : steps;
}

// turnBlock is one turn. The number counts within the window this page holds,
// which is the last three turns of the session.
function turnBlock(t, i, total, at) {
  const wrap = el("div", "turn");
  const hd = el("div", "turn-hd");
  hd.append(el("b", "", "you"));
  hd.append(el("span", "", clockOf(t.at)));
  hd.append(el("span", "tnum", "turn " + (i + 1) + " of " + total));
  wrap.append(hd);
  if (t.ask) wrap.append(prose("you", t.askHtml, t.ask));
  finishedSteps(t).forEach((s, j) => wrap.append(stepBlock(s, i + ":" + j, at)));
  if (t.live) wrap.append(liveRow(t.live));
  wrap.append(summaryRow(t.summary));
  return wrap;
}

// prose paints one piece of agent prose. The daemon renders the markdown, so
// the page never parses any: html is what it sent, and text is the fallback for
// a render that produced nothing.
function prose(cls, html, text) {
  const box = el("div", cls + " md");
  if (html) {
    box.append(...markupNodes(html));
    wrapTables(box);
  } else {
    box.textContent = text || "";
  }
  return box;
}

// markupNodes turns the daemon's rendered HTML into nodes this page may append.
// DOMParser builds an inert document, so nothing in it runs while it parses,
// and the page adopts the finished nodes instead of handing markup to a live
// element. The daemon renders with goldmark's unsafe option off, which drops
// raw HTML, so a script is not in the string to begin with: this keeps the
// adoption path free of an assignment sink the reader could be talked into.
function markupNodes(html) {
  const doc = new DOMParser().parseFromString(html, "text/html");
  return [...doc.body.childNodes];
}

// wrapTables puts a wide table in its own scroll box, so a table that does not
// fit scrolls sideways by itself instead of carrying the whole transcript with
// it. The wrapper is built here because the daemon sends the table as markdown
// renders it, with no wrapper of its own.
function wrapTables(box) {
  for (const table of box.querySelectorAll("table")) {
    const wrap = el("div", "tablewrap");
    table.replaceWith(wrap);
    wrap.append(table);
  }
}

// stepBlock is one step of a turn: prose as itself, a thought as one collapsed
// row with its duration, and a tool as its name, the argument that matters, its
// duration and its outcome.
function stepBlock(s, key, at) {
  if (s.kind === "text") return prose("say", s.html, s.text);
  if (s.kind === "thinking") return thoughtBlock(s, key, at);
  return toolStep(s, key, at);
}

// thoughtBlock is one thought: a row carrying its duration, and under it the
// words themselves once a tap asks for them. A session that recorded no words
// keeps the row as a line, because there is nothing to open.
function thoughtBlock(s, key, at) {
  const has = !!(s.html || s.text);
  const open = has && at.open.has(key);
  const wrap = el("div", "think");
  wrap.classList.toggle("open", open);
  const row = has ? el("button", "thinkrow") : el("div", "thinkrow");
  if (has) row.type = "button";
  row.append(el("span", "chev", "\u25b8"));
  row.append(el("b", "", "thought"));
  row.append(el("span", "dia", durText(s.ms)));
  if (!has) {
    wrap.append(row);
    return wrap;
  }
  row.title = open ? "fold the thought" : "read the thought";
  row.setAttribute("aria-expanded", open ? "true" : "false");
  wrap.append(row);
  if (open) {
    const body = prose("thinktext", s.html, s.text);
    if (s.more) body.append(el("div", "more", moreText(s.more).trim()));
    wrap.append(body);
  }
  // A link inside a thought is for following, not for folding the row it sits
  // in, so the tap that lands on one keeps its own meaning.
  wrap.addEventListener("click", (e) => {
    if (e.target.closest("a")) return;
    toggleRow(at, key);
  });
  return wrap;
}

// toggleRow remembers one row's open state for the life of the view and paints
// it again: the thought's words only exist in the paint that opens them, so a
// class change alone would look like a dead tap.
function toggleRow(at, key) {
  if (at.open.has(key)) at.open.delete(key);
  else at.open.add(key);
  paintTurns();
}

// moreText is the trailer a cut body carries, so a reader knows the rest was
// clipped rather than lost.
function moreText(n) {
  return "\n" + n + (n === 1 ? " more line" : " more lines");
}

// toolStep is one tool call. A step that carries output is one tap target that
// opens it, so it keeps the 44 points a thumb needs; a step with nothing to show
// is a line, not a control.
function toolStep(s, key, at) {
  const bad = s.ok === false;
  // A call opens when it has anything to show: the arguments it was told, or
  // the output it answered with.
  const outs = !!s.output || !!s.args;
  const open = outs && at.open.has(key);
  const step = outs ? el("button", "step openable") : el("div", "step");
  if (outs) {
    step.type = "button";
    step.setAttribute("aria-expanded", open ? "true" : "false");
  }
  step.classList.toggle("bad", bad);
  step.classList.toggle("open", open);
  step.append(el("span", "ic", iconOf(s)));
  const t = el("span", "t");
  t.append(el("b", "", s.tool || "tool"));
  if (s.summary) t.append(document.createTextNode(" " + s.summary));
  t.title = (s.tool || "tool") + " " + (s.summary || "");
  step.append(t);
  step.append(el("span", "dur", durText(s.ms) + (bad && s.exit !== undefined ? " \u00b7 exit " + s.exit : "")));
  if (outs) {
    if (s.args) {
      const args = el("pre", "args", s.args);
      if (s.argsMore) args.append(el("span", "more", moreText(s.argsMore)));
      step.append(args);
    }
    if (s.output) {
      const out = el("pre", "out", s.output);
      if (s.more) out.append(el("span", "more", moreText(s.more)));
      step.append(out);
    }
    // A link can only come from the arguments, and following one is not the
    // same tap as folding the call.
    step.addEventListener("click", (e) => {
      if (e.target.closest("a")) return;
      toggleRow(at, key);
    });
  }
  return step;
}

// liveRow is the step the agent is in the middle of. The session carries no
// start time for it, so this page says it is running and invents no clock.
function liveRow(live) {
  const row = el("div", "live");
  row.append(el("span", "spin"));
  const t = el("span", "");
  t.append(el("b", "", live.tool || "step"));
  if (live.summary) t.append(document.createTextNode(" " + live.summary));
  row.append(t);
  row.append(el("span", "when", "running"));
  return row;
}

// summaryRow closes a turn with what it did and what it cost.
function summaryRow(s) {
  const row = el("div", "turnft");
  if (!s) return row;
  const calls = el("span");
  const n = s.calls || 0;
  calls.append(el("b", "", n + (n === 1 ? " call" : " calls")));
  calls.append(document.createTextNode(" "));
  if (s.errors) calls.append(el("span", "bad", s.errors + (s.errors === 1 ? " error" : " errors")));
  else calls.append(document.createTextNode("0 errors"));
  row.append(calls);
  if (s.toolMs) {
    const sp = el("span");
    sp.append(el("b", "", durText(s.toolMs)));
    sp.append(document.createTextNode(" tools"));
    row.append(sp);
  }
  if (s.cost) {
    const sp = el("span");
    sp.append(el("b", "", costText(s.cost)));
    row.append(sp);
  }
  if (s.model) row.append(el("span", "", s.model));
  return row;
}

// paintActivity flattens the same steps to one row each, newest first, with a
// divider where a new turn starts. Every row carries the age of the turn it
// belongs to, because the session times a turn, not a step.
function paintActivity(at) {
  const box = $("activity");
  box.textContent = "";
  if (!at.turns.length) {
    box.append(el("div", "empty", "no steps yet"));
    return;
  }
  for (let i = at.turns.length - 1; i >= 0; i--) {
    const t = at.turns[i];
    if (i !== at.turns.length - 1) {
      box.append(el("div", "actsplit",
        "turn " + (i + 1) + " \u00b7 " + clockOf(t.at) + " \u00b7 " + agoOf(t.at)));
    }
    if (t.live) box.append(actRow(t.live, t.at, true));
    for (const s of finishedSteps(t).slice().reverse()) box.append(actRow(s, t.at, false));
    box.append(askRow(t));
  }
}

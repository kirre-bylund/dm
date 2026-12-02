/* global $, banner, fetchAPI */
/* exported loadNotify, setCollapsed, storedCollapsed, storedNotify, toggleNotify */
/* eslint-disable no-unused-vars -- exported to the other classic scripts */

// COLLAPSE_KEY is where this device keeps its answer.
const COLLAPSE_KEY = "dm.paneCollapsed";

// storedCollapsed reads the device's answer. Storage that refuses writes, as a
// private tab does, simply starts expanded.
function storedCollapsed() {
  try {
    return localStorage.getItem(COLLAPSE_KEY) === "1";
  } catch {
    return false;
  }
}

// setCollapsed folds or unfolds the bar. The chevron points the way its next
// tap moves it, and aria-expanded says the same thing to a reader.
function setCollapsed(on) {
  $("pane").classList.toggle("collapsed", on);
  const btn = $("pane-collapse");
  btn.textContent = on ? "⌄" : "⌃";
  btn.setAttribute("aria-expanded", on ? "false" : "true");
  btn.title = on ? "show the command bar" : "hide the command bar";
  try {
    localStorage.setItem(COLLAPSE_KEY, on ? "1" : "0");
  } catch {
    // A refused write costs the memory, not the fold.
  }
}

// NOTIFY_KEY is where this device remembers whether it subscribed. The
// subscription itself is the truth: the load path reads the device and repairs
// a stale flag from it.
const NOTIFY_KEY = "dm.notify";

// notifyOn is what the page believes about the device's subscription, and
// notifyBusy drops a second tap while the first is still in flight.
let notifyOn = false;
let notifyBusy = false;

// notifyEpoch counts the answers a tap has overtaken. The load asks dm about a
// subscription and waits for the reply; a tap that lands while it waits settles
// the same question, so the reply is stale and must not overwrite the tap.
let notifyEpoch = 0;

// notifySupported reports whether this browser has the three APIs a
// subscription needs. A page opened in a plain tab on a phone that never
// installed it has no PushManager, and no Notification means no permission.
function notifySupported() {
  return "serviceWorker" in navigator && "PushManager" in window && "Notification" in window;
}

// paintNotify puts the switch in step with the device: unsupported where the
// APIs are absent, denied where the browser refused, on with a subscription,
// off without one.
function paintNotify() {
  const btn = $("notify-toggle");
  if (!btn) return;
  let state = "on";
  if (!notifySupported()) state = "unsupported";
  else if (Notification.permission === "denied") state = "denied";
  else if (!notifyOn) state = "off";
  btn.dataset.state = state;
  btn.classList.toggle("on", state === "on");
  btn.setAttribute("aria-pressed", state === "on" ? "true" : "false");
  btn.title =
    state === "on" ? "notifications are on for this device"
    : state === "denied" ? "notifications are blocked in the browser's site settings"
    : state === "unsupported" ? "this browser cannot subscribe to notifications"
    : "turn notifications on for this device";
}

// storedNotify reads the device's last answer, which is all a browser that will
// not report its subscription leaves to go on.
function storedNotify() {
  try {
    return localStorage.getItem(NOTIFY_KEY) === "on";
  } catch {
    return false;
  }
}

// setStoredNotify remembers the answer for the next load.
function setStoredNotify(on) {
  try {
    localStorage.setItem(NOTIFY_KEY, on ? "on" : "off");
  } catch {
    // A refused write costs the memory, not the subscription.
  }
}

// swRegistration returns the worker registration this page already has. It
// never registers one: reading the state must not start the worker.
async function swRegistration() {
  try {
    return (await navigator.serviceWorker.getRegistration("/sw.js")) ||
      (await navigator.serviceWorker.getRegistration()) || null;
  } catch {
    return null;
  }
}

// loadNotify reads the device's real subscription and hands it to dm again.
//
// The device is the truth source, but a subscription is only worth anything
// where dm has the row: a delivery comes from dm's store, never from the
// browser. So the load POSTs whatever the device holds, which the endpoint
// takes idempotently by endpoint, and the switch records on only when dm
// answers. That repairs a subscription kept through a failed drop and a row dm
// lost in one place, and it never claims a phone dm cannot reach.
async function loadNotify() {
  if (!notifySupported()) {
    notifyOn = false;
    setStoredNotify(false);
    paintNotify();
    return;
  }
  // The epoch this answer belongs to. A tap bumps it, so a reply that arrives
  // after a tap was asked for before the tap decided and is dropped.
  const epoch = notifyEpoch;
  let sub = null;
  try {
    const reg = await swRegistration();
    sub = reg ? await reg.pushManager.getSubscription() : null;
  } catch {
    // A browser that refuses to answer leaves nothing to hand dm.
    sub = null;
  }
  // The answer is computed here and assigned once, below. The record, the
  // stored flag and the button then change together, so nothing reads a
  // half-applied state: an assign before the await would leave the button
  // saying on while the record said off, and a tap in that window would do the
  // opposite of what the button shows.
  let on = false;
  // A refused or unasked permission cannot show a notification, so a
  // subscription under it is not worth the write.
  if (sub && Notification.permission === "granted") {
    const post = await postSubscription(sub);
    on = !!post && post.ok;
  }
  if (epoch !== notifyEpoch) return;
  notifyOn = on;
  setStoredNotify(on);
  paintNotify();
}

// b64url is a subscription key in the form dm stores: raw base64url.
function b64url(buf) {
  const bytes = new Uint8Array(buf);
  let s = "";
  for (let i = 0; i < bytes.length; i++) s += String.fromCharCode(bytes[i]);
  return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

// fromB64url is the applicationServerKey the browser wants: the same bytes.
function fromB64url(text) {
  const raw = atob(text.replace(/-/g, "+").replace(/_/g, "/"));
  const out = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
  return out;
}

// dropSubscription removes the device's subscription and reports whether the
// device let go. unsubscribe() is a call to the push service, so it can refuse
// while dm is reachable, and a refused drop leaves a live subscription behind.
// The caller must not tell dm the phone is gone on the strength of a drop that
// failed: dm would drop the row for a device that kept it.
async function dropSubscription(sub) {
  try {
    await sub.unsubscribe();
    return true;
  } catch {
    return false;
  }
}

async function postSubscription(sub) {
  try {
    return await fetchAPI("/api/push/subscribe", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        endpoint: sub.endpoint,
        p256dh: b64url(sub.getKey("p256dh")),
        auth: b64url(sub.getKey("auth")),
      }),
    });
  } catch {
    return null;
  }
}

// subscribePush registers the worker, asks for permission and hands the
// subscription to dm. The registration and the ask both start before the first
// await, because iOS drops a permission request that does not come straight
// from the tap.
async function subscribePush() {
  const registration = navigator.serviceWorker.register("/sw.js");
  const ask = Notification.permission === "granted"
    ? Promise.resolve("granted")
    : Notification.requestPermission();
  const [reg, permission] = await Promise.all([registration, ask]);
  if (permission !== "granted") {
    banner(permission === "denied"
      ? "notifications are blocked in the browser's site settings"
      : "notifications were not allowed");
    return;
  }
  const res = await fetchAPI("/api/push/config");
  const config = res.ok ? await res.json() : null;
  if (!config || !config.enabled || !config.publicKey) {
    banner("this server cannot push");
    return;
  }
  let sub = await reg.pushManager.getSubscription();
  if (!sub) {
    sub = await reg.pushManager.subscribe({
      userVisibleOnly: true,
      applicationServerKey: fromB64url(config.publicKey),
    });
  }
  // A dropped connection, a tailnet reconnect and a browser that aborted the
  // request are one case with a refusal: dm does not have the phone.
  const post = await postSubscription(sub);
  if (!post || !post.ok) {
    // dm kept nothing, so the browser is asked for nothing back. A device that
    // keeps the subscription is not lost: the next load hands it to dm again
    // and records on only when dm takes it. A drop that fails is the case this
    // tap cannot repair, so it says so instead of pretending the device is off.
    const reason = post ? await post.text() : "cannot reach the session";
    const dropped = await dropSubscription(sub);
    banner("notifications failed: " + reason +
      (dropped ? "" : "; the browser kept the subscription"));
    return;
  }
  notifyOn = true;
  setStoredNotify(true);
  banner("notifications on");
}

// unsubscribePush drops the subscription on the device first, then tells dm.
// The device is what the switch reads, so the drop comes first even when the
// request never arrives; dm prunes a dead row when the push service answers
// 410.
async function unsubscribePush() {
  const reg = await swRegistration();
  const sub = reg ? await reg.pushManager.getSubscription() : null;
  if (sub) {
    const endpoint = sub.endpoint;
    if (!(await dropSubscription(sub))) {
      // The device kept the subscription, so the switch reads on after a
      // reload. Telling dm the phone is gone would drop the row for a device
      // that still holds it, and the page would then claim off for a phone dm
      // cannot reach. Leave both sides as they are and say what happened.
      banner("notifications are still on: the browser kept the subscription");
      return;
    }
    try {
      await fetchAPI("/api/push/unsubscribe", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ endpoint: endpoint }),
      });
    } catch {
      // The device is off; dm prunes the dead row on a 410.
    }
  }
  notifyOn = false;
  setStoredNotify(false);
  banner("notifications off");
}

// toggleNotify is the tap: subscribe when the device has no subscription, drop
// it when it has one.
async function toggleNotify() {
  if (notifyBusy) return;
  if (!notifySupported()) {
    banner("this browser cannot subscribe to notifications");
    return;
  }
  // A load already waiting for dm is answering a question this tap settles, so
  // its reply is stale from here on.
  notifyEpoch++;
  notifyBusy = true;
  try {
    if (notifyOn) await unsubscribePush();
    else await subscribePush();
  } catch (e) {
    banner("notifications failed: " + (e && e.message ? e.message : e));
  } finally {
    notifyBusy = false;
    paintNotify();
  }
}


const pending = new Map();
const listeners = new Map();
const DEBUG = new URLSearchParams(window.location.search).has("debug");
let nextID = 1;

export function debug(where, detail) {
  if (!DEBUG) return;
  window.__nv.send("debug", JSON.stringify({ where, detail }));
}

function nv() {
  if (!window.__nv) throw new Error("nativeView bridge is not available");
  return window.__nv;
}

function parse(raw) {
  if (raw && typeof raw === "object") {
    return raw.d !== undefined ? raw.d : raw;
  }
  if (typeof raw !== "string") return null;
  try {
    const msg = JSON.parse(raw);
    if (msg && typeof msg === "object" && msg.d !== undefined) return msg.d;
    return msg;
  } catch {
    return null;
  }
}

debug("bridge", "module loaded");

nv().on("rpc:response", (raw) => {
  const msg = parse(raw);
  debug("bridge", "rpc:response received");
  if (!msg || typeof msg.id !== "string") return;
  const entry = pending.get(msg.id);
  if (!entry) return;
  pending.delete(msg.id);
  if (msg.ok) entry.resolve(msg.result);
  else entry.reject(new Error((msg.error && msg.error.message) || "rpc failed"));
});

nv().on("event", (raw) => {
  const msg = parse(raw);
  debug("bridge", "event received" + (msg && msg.type ? " type=" + msg.type : ""));
  if (!msg || typeof msg.type !== "string") return;
  const handlers = listeners.get(msg.type);
  if (!handlers) return;
  for (const fn of handlers) fn(msg.properties);
});

export function call(method, params = {}, timeoutMs = 0) {
  const id = String(nextID++);
  debug("bridge", "send rpc id=" + id + " method=" + method);
  return new Promise((resolve, reject) => {
    let timer = 0;
    const finish = () => {
      if (timer) window.clearTimeout(timer);
      pending.delete(id);
    };
    pending.set(id, {
      resolve: (value) => {
        finish();
        resolve(value);
      },
      reject: (err) => {
        finish();
        reject(err);
      },
    });
    if (timeoutMs > 0) {
      timer = window.setTimeout(() => {
        const entry = pending.get(id);
        if (entry) entry.reject(new Error("Request timed out"));
      }, timeoutMs);
    }
    try {
      nv().send("rpc", JSON.stringify({ id, method, params }));
    } catch (err) {
      const entry = pending.get(id);
      if (entry) entry.reject(err);
    }
  });
}

export function onEvent(type, fn) {
  if (!listeners.has(type)) listeners.set(type, new Set());
  listeners.get(type).add(fn);
}

export function ready() {
  debug("bridge", "sending ui.ready");
  nv().send("ui.ready", "{}");
}

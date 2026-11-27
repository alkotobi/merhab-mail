import { api } from "../api.js";
import { onEvent } from "../bridge.js";
import { getState } from "../store.js";

const MAX_BODY = 20000;
const MAX_MESSAGES = 200;

let sendButton = null;
let input = null;
let output = null;
let status = null;
let busy = false;
let sessionID = "";
let entries = [];

function cap(value, limit) {
  const text = typeof value === "string" ? value : JSON.stringify(value ?? null);
  return text.length > limit ? `${text.slice(0, limit)}…` : text;
}

function plain(html) {
  return String(html || "")
    .replace(/<[^>]*>/g, " ")
    .replace(/\s+/g, " ")
    .trim();
}

function render() {
  if (!output) return;
  output.replaceChildren();
  output.hidden = entries.length === 0;
  for (const entry of entries) {
    const node = document.createElement("div");
    node.className = `agent-entry ${entry.kind}`;
    const label = document.createElement("span");
    label.className = "agent-label";
    label.textContent = entry.kind === "user" ? "You" : entry.kind === "error" ? "Error" : "Agent";
    const text = document.createElement("div");
    text.textContent = entry.text;
    node.append(label, text);
    output.appendChild(node);
  }
  output.scrollTop = output.scrollHeight;
}

function addEntry(kind, text, id = "") {
  entries.push({ kind, text, id });
  render();
}

function updateEntry(id, text) {
  const entry = entries.find((item) => item.id === id);
  if (!entry) {
    addEntry("assistant", text, id);
    return;
  }
  entry.text = text;
  render();
}

function setBusy(value) {
  busy = value;
  if (!sendButton || !status) return;
  sendButton.textContent = value ? "Stop" : "Send";
  status.hidden = !value;
  status.textContent = value ? "Agent is working…" : "";
}

async function contextSnapshot() {
  const state = getState();
  let detail = state.detail && state.detail.uid === state.activeUID ? state.detail : null;
  if (!detail && state.activeUID) {
    try {
      detail = await api.show(state.activeUID);
    } catch {
      detail = null;
    }
  }
  const selection = state.selection || {};
  const statusData = state.status || {};
  const body = detail ? cap(detail.body || plain(detail.html), MAX_BODY) : "";
  return {
    status: {
      account_id: selection.account_id || statusData.account_id || "",
      mailbox: selection.mailbox || statusData.mailbox || "",
      user: statusData.user || "",
      host: statusData.host || "",
    },
    stats: state.stats || null,
    folders: (state.folders || []).map((folder) => ({
      account_id: folder.account_id,
      mailbox: folder.mailbox,
      attributes: folder.attributes || [],
    })),
    messages: (state.messages || []).slice(0, MAX_MESSAGES).map((message) => ({
      uid: message.uid,
      from: message.from_name || message.from,
      subject: message.subject,
      date: message.date,
      seen: message.seen,
      has_attachments: message.has_attachments,
      preview: cap(message.preview || "", 280),
    })),
    selected_uids: state.selectedUIDs || [],
    active_uid: state.activeUID || 0,
    detail: detail ? {
      uid: detail.uid,
      from: detail.from_name || detail.from,
      to: detail.to,
      subject: detail.subject,
      date: detail.date,
      body,
      attachments: (detail.attachments || []).map((item) => ({
        id: item.id,
        filename: item.filename,
        content_type: item.content_type,
        size: item.size,
      })),
    } : null,
  };
}

async function send() {
  if (busy) {
    try {
      await api.agentAbort();
    } catch (err) {
      addEntry("error", err.message);
    }
    setBusy(false);
    return;
  }
  const text = input.value.trim();
  if (!text) return;
  addEntry("user", text);
  input.value = "";
  setBusy(true);
  try {
    const context = await contextSnapshot();
    const result = await api.agentSend(text, context);
    if (result && result.session_id) sessionID = result.session_id;
  } catch (err) {
    addEntry("error", err.message);
    setBusy(false);
  }
}

export function setupAgent() {
  input = document.getElementById("agent-input");
  sendButton = document.getElementById("agent-send");
  output = document.getElementById("agent-output");
  status = document.getElementById("agent-status");
  if (!input || !sendButton || !output || !status) return;

  sendButton.addEventListener("click", () => { void send(); });
  input.addEventListener("keydown", (event) => {
    if (event.key === "Enter" && !event.shiftKey) {
      event.preventDefault();
      void send();
    }
  });

  onEvent("agent.text", (props) => {
    if (!props || !props.text) return;
    updateEntry(props.message_id || "assistant", props.text);
  });
  onEvent("agent.status", (props) => {
    if (props && typeof props.busy === "boolean") setBusy(props.busy);
  });
  onEvent("agent.done", () => setBusy(false));
  onEvent("agent.error", (props) => {
    if (props && props.message) addEntry("error", props.message);
    setBusy(false);
  });

  render();
  setBusy(false);
}

export function agentSessionID() {
  return sessionID;
}

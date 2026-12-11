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
let interactives = [];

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
  output.hidden = entries.length === 0 && interactives.length === 0;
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
  for (const item of interactives) {
    output.appendChild(item.kind === "permission" ? renderPermission(item) : renderQuestion(item));
  }
  output.scrollTop = output.scrollHeight;
}

function removeInteractive(id) {
  interactives = interactives.filter((item) => item.id !== id);
  render();
}

function renderQuestion(item) {
  const card = document.createElement("div");
  card.className = "agent-card agent-question";
  const title = document.createElement("div");
  title.className = "agent-card-title";
  title.textContent = "The agent needs your input";
  card.appendChild(title);

  item.questions.forEach((q, index) => {
    const block = document.createElement("div");
    block.className = "agent-question-block";
    const header = document.createElement("p");
    header.className = "agent-question-header";
    header.textContent = q.header || `Question ${index + 1}`;
    const prompt = document.createElement("p");
    prompt.className = "agent-question-text";
    prompt.textContent = q.question || "";
    block.append(header, prompt);

    const options = Array.isArray(q.options) ? q.options : [];
    if (options.length) {
      const list = document.createElement("div");
      list.className = "agent-options";
      options.forEach((option) => {
        const row = document.createElement("label");
        row.className = "agent-option";
        const input = document.createElement("input");
        input.type = q.multiple ? "checkbox" : "radio";
        input.name = `agent-q-${item.id}-${index}`;
        input.checked = item.selected[index].includes(option.label);
        input.addEventListener("change", () => {
          if (q.multiple) {
            const at = item.selected[index].indexOf(option.label);
            if (at >= 0) item.selected[index].splice(at, 1);
            else item.selected[index].push(option.label);
          } else {
            item.selected[index] = [option.label];
          }
        });
        const text = document.createElement("span");
        text.textContent = option.label;
        row.append(input, text);
        if (option.description) {
          const desc = document.createElement("small");
          desc.textContent = option.description;
          row.appendChild(desc);
        }
        list.appendChild(row);
      });
      block.appendChild(list);
    }

    const free = document.createElement("input");
    free.type = "text";
    free.className = "agent-free";
    free.placeholder = options.length ? "Other answer (optional)" : "Your answer";
    free.value = item.free[index];
    free.addEventListener("input", () => { item.free[index] = free.value; });
    block.appendChild(free);
    card.appendChild(block);
  });

  const actions = document.createElement("div");
  actions.className = "agent-card-actions";
  const submit = document.createElement("button");
  submit.type = "button";
  submit.className = "primary";
  submit.textContent = "Send answer";
  submit.addEventListener("click", () => { void submitQuestion(item); });
  const skip = document.createElement("button");
  skip.type = "button";
  skip.className = "ghost";
  skip.textContent = "Skip";
  skip.addEventListener("click", () => { void skipQuestion(item); });
  actions.append(submit, skip);
  card.appendChild(actions);
  return card;
}

function renderPermission(item) {
  const card = document.createElement("div");
  card.className = "agent-card agent-permission";
  const title = document.createElement("div");
  title.className = "agent-card-title";
  title.textContent = "Permission required";
  const what = document.createElement("p");
  what.className = "agent-question-text";
  what.textContent = item.permission ? `The agent wants to use: ${item.permission}` : "The agent wants to run a tool.";
  card.append(title, what);
  if (item.patterns.length) {
    const details = document.createElement("pre");
    details.className = "agent-permission-detail";
    details.textContent = item.patterns.join("\n");
    card.appendChild(details);
  }
  const actions = document.createElement("div");
  actions.className = "agent-card-actions";
  const once = document.createElement("button");
  once.type = "button";
  once.className = "primary";
  once.textContent = "Allow once";
  once.addEventListener("click", () => { void answerPermission(item, "once"); });
  const always = document.createElement("button");
  always.type = "button";
  always.className = "ghost";
  always.textContent = "Always allow";
  always.addEventListener("click", () => { void answerPermission(item, "always"); });
  const reject = document.createElement("button");
  reject.type = "button";
  reject.className = "danger-btn";
  reject.textContent = "Reject";
  reject.addEventListener("click", () => { void answerPermission(item, "reject"); });
  actions.append(once, always, reject);
  card.appendChild(actions);
  return card;
}

function addQuestion(props) {
  const questions = Array.isArray(props && props.questions) ? props.questions : [];
  if (!props || !props.id || !questions.length) return;
  if (interactives.some((item) => item.id === props.id)) return;
  interactives.push({
    kind: "question",
    id: props.id,
    sessionId: props.session_id || "",
    questions,
    selected: questions.map(() => []),
    free: questions.map(() => ""),
  });
  render();
}

function addPermission(props) {
  if (!props || !props.id) return;
  if (interactives.some((item) => item.id === props.id)) return;
  interactives.push({
    kind: "permission",
    id: props.id,
    sessionId: props.session_id || "",
    permission: props.permission || "",
    patterns: Array.isArray(props.patterns) ? props.patterns : [],
  });
  render();
}

async function submitQuestion(item) {
  const answers = item.questions.map((_, index) => {
    const picks = [...item.selected[index]];
    const custom = item.free[index].trim();
    if (custom) picks.push(custom);
    return picks;
  });
  try {
    await api.agentAnswer(item.id, answers);
    removeInteractive(item.id);
  } catch (err) {
    addEntry("error", err.message);
  }
}

async function skipQuestion(item) {
  try {
    await api.agentQuestionReject(item.id);
    removeInteractive(item.id);
  } catch (err) {
    addEntry("error", err.message);
  }
}

async function answerPermission(item, response) {
  try {
    await api.agentPermissionReply(item.id, item.sessionId, response);
    removeInteractive(item.id);
  } catch (err) {
    addEntry("error", err.message);
  }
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
      error: folder.error || "",
      last_synced_at: folder.last_synced_at || 0,
      syncing: Boolean(folder.syncing),
      remote_count: folder.remote_count ?? (folder.stats ? folder.stats.total : 0),
      fetched_count: folder.fetched_count ?? (folder.stats ? folder.stats.fetched : 0),
      complete: Boolean(folder.complete),
      fetched: folder.stats ? folder.stats.fetched : 0,
      total: folder.stats ? folder.stats.total : 0,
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
  onEvent("agent.question", (props) => addQuestion(props));
  onEvent("agent.permission", (props) => addPermission(props));

  render();
  setBusy(false);
}

export function agentSessionID() {
  return sessionID;
}

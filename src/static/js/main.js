import { api } from "./api.js";
import { debug, onEvent, ready } from "./bridge.js";
import { getState, subscribe, update } from "./store.js";
import { renderList } from "./ui/list.js";
import { renderBulkToolbar } from "./ui/bulk.js";
import { renderDetail } from "./ui/detail.js";
import { renderMailboxes } from "./ui/mailboxes.js";
import { renderAccountsList } from "./ui/accounts.js";
import { renderFetchProgress } from "./ui/progress.js";
import { setupAgent } from "./ui/agent.js";
import { setupTools } from "./ui/tools.js";
import { renderBlacklist, setupBlacklistForm } from "./ui/blacklist.js";
import { matchesEntry } from "./util/blacklist.js";
import { escapeHTML } from "./util/format.js";

let toastTimer = 0;
let searchTimer = 0;
let booted = false;
let confirmResolver = null;
let confirmSetup = false;
let composeDraft = null;
let composeAttachments = [];
let composeSetup = false;
let composeToken = 0;

debug("main", "module loaded");

function notify(message, duration = 2600) {
  const el = document.getElementById("toast");
  el.textContent = String(message || "");
  el.classList.add("visible");
  window.clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => el.classList.remove("visible"), duration);
}

function setupConfirm() {
  if (confirmSetup) return;
  confirmSetup = true;
  const overlay = document.getElementById("confirm-overlay");
  const ok = document.getElementById("confirm-ok");
  const cancel = document.getElementById("confirm-cancel");
  const close = (value) => {
    overlay.hidden = true;
    const resolve = confirmResolver;
    confirmResolver = null;
    if (resolve) resolve(value);
  };
  ok.addEventListener("click", () => close(true));
  cancel.addEventListener("click", () => close(false));
  overlay.addEventListener("click", (event) => {
    if (event.target === overlay) close(false);
  });
  window.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && !overlay.hidden) close(false);
  });
}

function confirmDialog(title, text, confirmLabel) {
  setupConfirm();
  const overlay = document.getElementById("confirm-overlay");
  document.getElementById("confirm-title").textContent = title;
  document.getElementById("confirm-text").textContent = text;
  document.getElementById("confirm-ok").textContent = confirmLabel;
  overlay.hidden = false;
  document.getElementById("confirm-ok").focus();
  return new Promise((resolve) => {
    confirmResolver = resolve;
  });
}

function folderKey(folder) {
  return { account_id: folder.account_id, mailbox: folder.mailbox };
}

function markSelectedFolder(folders, key) {
  return folders.map((folder) => ({
    ...folder,
    selected: folder.account_id === key.account_id && folder.mailbox === key.mailbox,
  }));
}

function sameScope(properties, scope) {
  if (!properties || !scope) return true;
  if (properties.account_id && scope.account_id && properties.account_id !== scope.account_id) return false;
  if (properties.mailbox && scope.mailbox && properties.mailbox !== scope.mailbox) return false;
  return true;
}

function renderStatus(state) {
  const el = document.getElementById("status-text");
  const spinner = document.getElementById("status-spinner");
  spinner.hidden = !(state.loading || state.moreLoading);
  debug("main", "renderStatus hasStatus=" + Boolean(state.status) + " error=" + (state.error || "none"));
  if (!state.status) {
    el.textContent = state.error ? `error: ${state.error}` : "connecting…";
    return;
  }
  const account = state.status.account_name || state.status.user || state.status.account_id || "account";
  const mailbox = (state.selection && state.selection.mailbox) || state.status.mailbox || "INBOX";
  const important = state.stats ? state.stats.important : 0;
  const blocked = state.stats ? state.stats.blocked : 0;
  const text = `${account} · ${mailbox} · ${important} important · ${blocked} blocked`;
  el.textContent = state.error ? `${text} · error: ${state.error}` : text;
}

function renderLoading(state) {
  document.getElementById("list-loading").hidden = !(state.loading || state.moreLoading);
  document.getElementById("detail-loading").hidden = !state.detailLoading;
}

function renderPanelVisibility(state) {
  const layout = document.getElementById("layout");
  document.getElementById("blacklist-panel").hidden = !state.blacklistOpen;
  document.getElementById("mailboxes-panel").hidden = !state.mailboxesOpen;
  layout.classList.toggle("compact", !state.blacklistOpen && !state.mailboxesOpen);
  layout.classList.toggle("with-blacklist", state.blacklistOpen);
  layout.classList.toggle("with-mailboxes", state.mailboxesOpen);
  const blacklistToggle = document.getElementById("blacklist-toggle");
  blacklistToggle.setAttribute("aria-expanded", String(state.blacklistOpen));
  blacklistToggle.textContent = state.blacklistOpen ? "Hide blacklist" : "Blacklist";
  const mailboxesToggle = document.getElementById("mailboxes-toggle");
  mailboxesToggle.setAttribute("aria-expanded", String(state.mailboxesOpen));
  mailboxesToggle.textContent = state.mailboxesOpen ? "Hide folders" : "Folders";
}

function relativeTop(el, container) {
  return el.getBoundingClientRect().top - container.getBoundingClientRect().top + container.scrollTop;
}

function captureListPosition() {
  const ul = document.getElementById("messages");
  const top = ul.scrollTop;
  for (const li of ul.children) {
    const liTop = relativeTop(li, ul);
    if (liTop + li.offsetHeight > top) {
      const button = li.querySelector("button.message");
      return { uid: button ? Number(button.dataset.uid) : 0, offset: Math.max(0, top - liTop), top };
    }
  }
  return { uid: 0, offset: 0, top };
}

function restoreListPosition(anchor) {
  if (!anchor) return;
  const ul = document.getElementById("messages");
  if (!anchor.uid) {
    ul.scrollTop = anchor.top;
    return;
  }
  for (const li of ul.children) {
    const button = li.querySelector("button.message");
    if (button && Number(button.dataset.uid) === anchor.uid) {
      ul.scrollTop = relativeTop(li, ul) + anchor.offset;
      return;
    }
  }
  ul.scrollTop = anchor.top;
}

function pruneSelection(messages) {
  const state = getState();
  if (!state.selectedUIDs || state.selectedUIDs.length === 0) return null;
  const visible = new Set(messages.map((message) => message.uid));
  const next = state.selectedUIDs.filter((uid) => visible.has(uid));
  return next.length === state.selectedUIDs.length ? null : next;
}

function toggleSelected(uid, checked) {
  const state = getState();
  const selectedUIDs = state.selectedUIDs || [];
  const exists = selectedUIDs.includes(uid);
  if (exists === Boolean(checked)) return;
  update({
    selectedUIDs: checked ? [...selectedUIDs, uid] : selectedUIDs.filter((item) => item !== uid),
  });
}

function selectAllLoaded(checked) {
  update({ selectedUIDs: checked ? getState().messages.map((message) => message.uid) : [] });
}

function dropUID(uid) {
  const state = getState();
  const patch = {};
  if (state.activeUID === uid) {
    patch.detail = null;
    patch.activeUID = 0;
  }
  const selectedUIDs = (state.selectedUIDs || []).filter((item) => item !== uid);
  if (selectedUIDs.length !== (state.selectedUIDs || []).length) patch.selectedUIDs = selectedUIDs;
  if (Object.keys(patch).length) update(patch);
}

function finishBulk(uids, message) {
  const state = getState();
  const removed = new Set(uids);
  const patch = {
    selectedUIDs: (state.selectedUIDs || []).filter((uid) => !removed.has(uid)),
  };
  if (removed.has(state.activeUID)) {
    patch.detail = null;
    patch.activeUID = 0;
  }
  update(patch);
  notify(message);
}

function applyMessages(messages, stats, anchor = captureListPosition()) {
  const patch = { messages, error: null };
  if (stats) patch.stats = stats;
  const selectedUIDs = pruneSelection(messages);
  if (selectedUIDs) patch.selectedUIDs = selectedUIDs;
  update(patch);
  requestAnimationFrame(() => restoreListPosition(anchor));
}

async function loadBase() {
  debug("main", "loadBase start");
  const [status, blacklist, accounts, folders] = await Promise.all([
    api.status(),
    api.blacklist(),
    api.accounts(),
    api.folders(),
  ]);
  const selected = folders.find((folder) => folder.selected)
    || folders.find((folder) => folder.mailbox === status.mailbox && (!status.account_id || folder.account_id === status.account_id));
  const selection = selected ? folderKey(selected) : {
    account_id: status.account_id || "",
    mailbox: status.mailbox || "INBOX",
  };
  debug("main", "loadBase done folders=" + folders.length + " selected=" + selection.mailbox);
  update({ status, blacklist, accounts, folders: markSelectedFolder(folders, selection), selection });
}

async function selectFolder(accountID, mailbox) {
  const state = getState();
  const current = state.selection || {};
  if (current.account_id === accountID && current.mailbox === mailbox) return;
  const previous = { selection: state.selection, folders: state.folders };
  const key = { account_id: accountID, mailbox };
  update({
    selection: key,
    folders: markSelectedFolder(state.folders || [], key),
    loading: true,
    error: null,
    detail: null,
    activeUID: 0,
    selectedUIDs: [],
  });
  try {
    await api.select(accountID, mailbox);
    const status = await api.status();
    update({ status, folders: markSelectedFolder(getState().folders, key) });
    await loadCached();
    api.refresh(key).catch((err) => {
      update({ error: err.message });
      notify(err.message);
    });
    const account = (state.accounts || []).find((item) => item.id === accountID);
    const label = account ? account.name || account.user || account.id : accountID;
    notify(`Viewing ${label} / ${mailbox}`);
  } catch (err) {
    update({ ...previous, loading: false, error: err.message });
    notify(err.message);
  }
}

async function loadCached() {
  debug("main", "loadCached start");
  update({ loading: true });
  try {
    const messages = await api.list();
    const stats = await api.stats();
    debug("main", "loadCached done messages=" + messages.length);
    applyMessages(messages, stats);
    update({ loading: false });
  } catch (err) {
    update({ loading: false, error: err.message });
    notify(err.message);
  }
}

async function search(query) {
  if (!query.trim()) {
    await loadCached();
    return;
  }
  update({ loading: true });
  try {
    const messages = await api.search(query.trim());
    applyMessages(messages, null);
    update({ loading: false });
  } catch (err) {
    update({ loading: false, error: err.message });
    notify(err.message);
  }
}

let selectToken = 0;

async function select(uid) {
  const token = ++selectToken;
  update({ detailLoading: true });
  try {
    const detail = await api.show(uid);
    if (token !== selectToken) return;
    update({ detail, activeUID: uid, detailLoading: false });
  } catch (err) {
    if (token === selectToken) update({ detailLoading: false });
    notify(err.message);
  }
}

function fetchNew() {
  if (getState().loading) return;
  update({ loading: true, error: null });
  api.refresh().catch((err) => {
    update({ loading: false, error: err.message });
    notify(err.message);
  });
}

async function fetchAll() {
  const state = getState();
  if (state.fetchAll && state.fetchAll.active) return;
  update({ fetchAll: { active: true, done: 0, total: 0, phase: "headers" } });
  api.fetchAll().catch((err) => {
    update({ fetchAll: null });
    notify(err.message);
  });
}

async function downloadAttachment(uid, attachmentID) {
  const key = `${uid}:${attachmentID}`;
  const active = getState().downloadingAttachments || [];
  update({ downloadingAttachments: [...new Set([...active, key])] });
  try {
    const result = await api.downloadAttachment(uid, attachmentID);
    notify(`Saved ${result.path}`, 5000);
  } catch (err) {
    notify(err.message, 5000);
  } finally {
    update({
      downloadingAttachments: (getState().downloadingAttachments || []).filter((item) => item !== key),
    });
  }
}

async function fetchMore() {
  const state = getState();
  if (state.loading || state.moreLoading) return;
  if (!state.stats || !state.stats.has_more) return;
  if (document.getElementById("search").value.trim()) return;
  update({ moreLoading: true, error: null });
  try {
    const result = await api.more(100);
    if (result && Array.isArray(result.messages)) {
      applyMessages(result.messages, result.stats || null);
    }
    update({ moreLoading: false });
  } catch (err) {
    update({ moreLoading: false, error: err.message });
    notify(err.message);
  }
}

function applyBlacklistEntry(entry) {
  const state = getState();
  const messages = state.messages.filter((m) => !matchesEntry(m, entry));
  const removed = state.messages.length - messages.length;
  const stats = state.stats ? {
    ...state.stats,
    important: state.stats.important - removed,
    blocked: state.stats.blocked + removed,
  } : null;
  const exists = state.blacklist.some((e) => e.kind === entry.kind && e.value === entry.value);
  const blacklist = exists ? state.blacklist : [...state.blacklist, entry];
  const keepDetail = state.activeUID && messages.some((m) => m.uid === state.activeUID);
  applyMessages(messages, stats);
  update({
    blacklist,
    ...(keepDetail ? {} : { detail: null, activeUID: 0 }),
  });
}

async function markUnread(uid) {
  try {
    await api.markUnread(uid);
    notify("Marked as unread");
  } catch (err) {
    notify(err.message);
  }
}

async function archiveMessage(uid) {
  try {
    await api.archive(uid);
    notify("Moved to archive");
  } catch (err) {
    notify(err.message);
  }
}

async function deleteMessage(uid) {
  const message = getState().messages.find((m) => m.uid === uid);
  const label = message ? `${message.fromName || message.from} — ${message.subject || "(no subject)"}` : `UID ${uid}`;
  const confirmed = await confirmDialog("Delete message?", `${label}\nThis cannot be undone.`, "Delete");
  if (!confirmed) return;
  try {
    await api.deleteMessage(uid);
    notify("Message deleted");
  } catch (err) {
    notify(err.message);
  }
}

async function moveMessage(uid, target) {
  try {
    await api.move(uid, target);
    notify(`Moved to ${target}`);
  } catch (err) {
    notify(err.message);
  }
}

async function bulkToggleRead() {
  const uids = [...(getState().selectedUIDs || [])];
  if (!uids.length) return;
  const selected = new Set(uids);
  const read = getState().messages.some((message) => selected.has(message.uid) && !message.seen);
  try {
    await api.readMany(uids, read);
    finishBulk(uids, read ? `Marked ${uids.length} messages as read` : `Marked ${uids.length} messages as unread`);
  } catch (err) {
    notify(err.message);
  }
}

async function bulkDelete() {
  const uids = [...(getState().selectedUIDs || [])];
  if (!uids.length) return;
  const confirmed = await confirmDialog("Delete messages?", `Delete ${uids.length} selected messages?\nThis cannot be undone.`, "Delete");
  if (!confirmed) return;
  try {
    await api.deleteMany(uids);
    finishBulk(uids, `Deleted ${uids.length} messages`);
  } catch (err) {
    notify(err.message);
  }
}

async function bulkArchive() {
  const uids = [...(getState().selectedUIDs || [])];
  if (!uids.length) return;
  try {
    await api.archiveMany(uids);
    finishBulk(uids, `Archived ${uids.length} messages`);
  } catch (err) {
    notify(err.message);
  }
}

async function bulkMove(target) {
  const uids = [...(getState().selectedUIDs || [])];
  if (!uids.length) return;
  try {
    await api.moveMany(uids, target);
    finishBulk(uids, `Moved ${uids.length} messages to ${target}`);
  } catch (err) {
    notify(err.message);
  }
}

function splitAddresses(value) {
  return String(value || "")
    .split(/[,\n;]/)
    .map((item) => item.trim())
    .filter(Boolean);
}

function renderComposeAttachments() {
  const list = document.getElementById("compose-attachment-list");
  list.innerHTML = composeAttachments.map((item, index) => `
    <li>
      <span class="attachment-icon" aria-hidden="true"><svg viewBox="0 0 24 24"><path d="M21.44 11.05l-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57a4 4 0 1 1 5.66 5.66l-8.49 8.49a2 2 0 0 1-2.83-2.83l8.49-8.48"/></svg></span>
      <span class="compose-attachment-name">${escapeHTML(item.filename || "attachment")}</span>
      <button class="ghost small" type="button" data-attachment-index="${index}">Remove</button>
    </li>
  `).join("");
  list.querySelectorAll("button[data-attachment-index]").forEach((button) => {
    button.addEventListener("click", () => {
      composeAttachments.splice(Number(button.dataset.attachmentIndex), 1);
      renderComposeAttachments();
    });
  });
}

function setupCompose() {
  if (composeSetup) return;
  composeSetup = true;
  const overlay = document.getElementById("compose-overlay");
  const close = () => {
    overlay.hidden = true;
    composeDraft = null;
    composeAttachments = [];
    renderComposeAttachments();
    composeToken++;
  };
  document.getElementById("compose-cancel").addEventListener("click", close);
  overlay.addEventListener("click", (event) => {
    if (event.target === overlay) close();
  });
  window.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && !overlay.hidden) close();
  });
  document.getElementById("compose-attach").addEventListener("click", async () => {
    try {
      const picked = await api.pickAttachments();
      composeAttachments = composeAttachments.concat(Array.isArray(picked) ? picked : []);
      renderComposeAttachments();
    } catch (err) {
      notify(err.message);
    }
  });
  document.getElementById("compose-send").addEventListener("click", () => {
    if (!composeDraft) return;
    const draft = {
      ...composeDraft,
      to: splitAddresses(document.getElementById("compose-to").value),
      cc: splitAddresses(document.getElementById("compose-cc").value),
      subject: document.getElementById("compose-subject").value,
      body: document.getElementById("compose-body").value,
      attachments: composeAttachments.map((item) => ({
        filename: item.filename,
        content_type: item.content_type,
        data: item.data,
      })),
    };
    debug("compose", `send to=${draft.to.length} cc=${draft.cc.length} bodyBytes=${draft.body.length}`);
    close();
    notify("Sending message…");
    void (async () => {
      try {
        const result = await api.send(draft);
        debug("compose", `send ok saved=${result && result.saved}`);
        if (result && result.saved === false) {
          notify(`Message sent but not saved to Sent: ${result.warning}`, 8000);
        } else {
          notify("Message sent and saved to Sent");
        }
      } catch (err) {
        debug("compose", `send failed ${err.message}`);
        notify(`Send failed: ${err.message}`, 8000);
      }
    })();
  });
}

async function composeMessage(kind, uid) {
  const targetUID = Number(uid || getState().activeUID);
  if (!targetUID) {
    notify("Select a message first");
    return;
  }
  setupCompose();
  const token = ++composeToken;
  const titles = { reply: "Reply", reply_all: "Reply all", redirect: "Redirect" };
  const overlay = document.getElementById("compose-overlay");
  const sendButton = document.getElementById("compose-send");
  const fields = ["compose-to", "compose-cc", "compose-subject", "compose-body"].map((id) => document.getElementById(id));
  const note = document.getElementById("compose-note");
  composeDraft = null;
  composeAttachments = [];
  renderComposeAttachments();
  document.getElementById("compose-title").textContent = titles[kind] || "Compose";
  fields.forEach((field) => {
    field.value = "";
    field.readOnly = true;
  });
  note.hidden = false;
  note.textContent = "Loading original message…";
  sendButton.disabled = true;
  overlay.hidden = false;
  fields[0].focus();
  try {
    const draft = await api.compose(kind, targetUID);
    if (token !== composeToken) return;
    if (kind === "redirect") {
      draft.to = [];
      draft.cc = [];
    }
    composeDraft = draft;
    fields[0].value = (draft.to || []).join(", ");
    fields[1].value = (draft.cc || []).join(", ");
    fields[2].value = draft.subject || "";
    fields[3].value = draft.body || "";
    note.hidden = kind !== "redirect";
    note.textContent = kind === "redirect" ? "Enter recipients manually; the original message is resent unchanged." : "";
  } catch (err) {
    if (token !== composeToken) return;
    overlay.hidden = true;
    composeDraft = null;
    notify(err.message);
    return;
  } finally {
    if (token === composeToken) {
      fields.forEach((field) => {
        field.readOnly = false;
      });
      sendButton.disabled = false;
      fields[0].focus();
    }
  }
}

function composeNew() {
  setupCompose();
  composeToken++;
  const overlay = document.getElementById("compose-overlay");
  const sendButton = document.getElementById("compose-send");
  const fields = ["compose-to", "compose-cc", "compose-subject", "compose-body"].map((id) => document.getElementById(id));
  const note = document.getElementById("compose-note");
  composeDraft = { to: [], cc: [], subject: "", body: "", attachments: [] };
  composeAttachments = [];
  renderComposeAttachments();
  document.getElementById("compose-title").textContent = "New email";
  fields.forEach((field) => {
    field.value = "";
    field.readOnly = false;
  });
  note.hidden = true;
  note.textContent = "";
  sendButton.disabled = false;
  overlay.hidden = false;
  fields[0].focus();
}

async function createFolder(name) {
  const clean = String(name || "").trim();
  if (!clean) return;
  const state = getState();
  try {
    const folder = await api.createFolder(clean, (state.selection || {}).account_id);
    const folders = (state.folders || []).filter((item) => !(
      item.account_id === folder.account_id && item.mailbox === folder.mailbox
    ));
    folders.push(folder);
    folders.sort((a, b) => String(a.account_id || "").localeCompare(String(b.account_id || ""))
      || String(a.mailbox || "").localeCompare(String(b.mailbox || "")));
    update({ folders: markSelectedFolder(folders, state.selection || {}) });
    notify(`Created folder: ${folder.mailbox || clean}`);
  } catch (err) {
    notify(err.message);
  }
}

async function addBlacklist(kind, value) {
  try {
    const entry = await api.addBlacklist(kind, value);
    applyBlacklistEntry(entry);
    notify(`Blocked ${kind}: ${entry.value}`);
  } catch (err) {
    notify(err.message);
  }
}

subscribe((state) => {
  renderList(state, select, addBlacklist, markUnread, archiveMessage, deleteMessage, toggleSelected);
  renderBulkToolbar(state, {
    onDelete: bulkDelete,
    onToggleRead: bulkToggleRead,
    onArchive: bulkArchive,
    onMove: bulkMove,
    onSelectAll: selectAllLoaded,
  });
  renderDetail(state, {
    reply: (uid) => composeMessage("reply", uid),
    replyAll: (uid) => composeMessage("reply_all", uid),
    redirect: (uid) => composeMessage("redirect", uid),
    delete: deleteMessage,
    move: moveMessage,
    downloadAttachment,
  });
  renderFetchProgress(state);
  renderBlacklist(state, notify);
  renderMailboxes(state, selectFolder);
  renderStatus(state);
  renderLoading(state);
  renderPanelVisibility(state);
  renderAccountsList(state, { confirmDialog, notify });
});

async function boot() {
  if (booted) return;
  booted = true;
  debug("main", "boot start");
  try {
    await loadBase();
    await loadCached();
    fetchNew();
  } catch (err) {
    update({ error: err.message });
    notify(err.message);
  }
}

onEvent("app.ready", (props) => {
  if (props) update({ status: props });
  api.accounts().then((a) => update({ accounts: a })).catch(() => {});
  boot();
});

onEvent("mail.archived", (properties) => {
  const uid = Number(properties && properties.uid);
  if (!sameScope(properties, getState().selection)) return;
  dropUID(uid);
});

onEvent("mail.deleted", (properties) => {
  const uid = Number(properties && properties.uid);
  if (!sameScope(properties, getState().selection)) return;
  dropUID(uid);
});

onEvent("mail.moved", (properties) => {
  const uid = Number(properties && properties.uid);
  if (!sameScope(properties, getState().selection)) return;
  dropUID(uid);
});

onEvent("mail.folder.status", (folder) => {
  if (!folder || !folder.account_id || !folder.mailbox) return;
  const folders = getState().folders.map((item) => (
    item.account_id === folder.account_id && item.mailbox === folder.mailbox ? { ...item, ...folder } : item
  ));
  const key = folder.selected ? folderKey(folder) : getState().selection;
  update({ folders: key ? markSelectedFolder(folders, key) : folders });
});

onEvent("mail.folders.changed", (folders) => {
  const next = Array.isArray(folders) ? folders : null;
  const apply = (items) => update({ folders: markSelectedFolder(items || [], getState().selection || {}) });
  if (next) apply(next);
  else api.folders().then(apply).catch(() => {});
});

onEvent("mail.changed", (properties) => {
  const state = getState();
  if (!sameScope(properties, state.selection)) return;
  const anchor = captureListPosition();
  debug("main", "mail.changed count=" + (properties && properties.count));
  Promise.all([api.status(), api.list(), api.stats()])
    .then(([status, messages, stats]) => {
      applyMessages(messages, stats, anchor);
      update({ status, loading: false, moreLoading: false });
    })
    .catch((err) => {
      update({ loading: false, moreLoading: false, error: err.message });
      notify(err.message);
    });
});

onEvent("mail.error", (properties) => {
  const message = String((properties && properties.message) || "sync failed");
  const state = getState();
  if (sameScope(properties, state.selection)) {
    update({ loading: false, moreLoading: false, error: message });
  }
  const folder = properties && properties.mailbox ? ` ${properties.mailbox}:` : "";
  notify(`Sync error${folder} ${message}`);
});

onEvent("mail.fetch_all_progress", (properties) => {
  const state = getState();
  if (!sameScope(properties, state.selection)) return;
  const error = String((properties && properties.error) || "");
  if (error || (properties && properties.complete)) {
    update({ fetchAll: null });
    if (error) notify(`Fetch all error: ${error}`, 5000);
    else notify("Fetch all complete");
    return;
  }
  update({
    fetchAll: {
      active: true,
      done: Number((properties && properties.done) || 0),
      total: Number((properties && properties.total) || 0),
      phase: String((properties && properties.phase) || ""),
    },
  });
});

onEvent("blacklist.changed", () => {
  api.blacklist().then((blacklist) => update({ blacklist })).catch(() => {});
});

document.getElementById("fetch-all").addEventListener("click", () => {
  fetchAll();
});

document.getElementById("refresh").addEventListener("click", () => {
  fetchNew();
});

document.getElementById("compose-new").addEventListener("click", () => {
  composeNew();
});

let scrollFrame = 0;

document.getElementById("messages").addEventListener("scroll", (event) => {
  if (scrollFrame) return;
  const ul = event.currentTarget;
  scrollFrame = requestAnimationFrame(() => {
    scrollFrame = 0;
    if (ul.scrollTop + ul.clientHeight >= ul.scrollHeight - 120) fetchMore();
  });
});

document.getElementById("mailboxes-toggle").addEventListener("click", () => {
  update({ mailboxesOpen: !getState().mailboxesOpen });
});

document.getElementById("mailboxes-close").addEventListener("click", () => {
  update({ mailboxesOpen: false });
});

const folderCreateForm = document.getElementById("folder-create-form");
const folderCreateInput = document.getElementById("folder-create-name");

document.getElementById("folder-create").addEventListener("click", () => {
  folderCreateForm.hidden = false;
  folderCreateInput.focus();
  folderCreateInput.select();
});

document.getElementById("folder-create-cancel").addEventListener("click", () => {
  folderCreateForm.hidden = true;
  folderCreateInput.value = "";
});

folderCreateForm.addEventListener("submit", (event) => {
  event.preventDefault();
  const value = folderCreateInput.value.trim();
  if (!value) return;
  folderCreateForm.hidden = true;
  folderCreateInput.value = "";
  void createFolder(value);
});

document.getElementById("blacklist-toggle").addEventListener("click", () => {
  update({ blacklistOpen: !getState().blacklistOpen });
});

document.getElementById("blacklist-close").addEventListener("click", () => {
  update({ blacklistOpen: false });
});

document.getElementById("accounts-toggle").addEventListener("click", async () => {
  const overlay = document.getElementById("accounts-overlay");
  overlay.hidden = false;
  try {
    const accounts = await api.accounts();
    update({ accounts });
  } catch (err) {
    notify(err.message);
  }
});

document.getElementById("accounts-close").addEventListener("click", () => {
  document.getElementById("accounts-overlay").hidden = true;
  document.getElementById("accounts-form").hidden = true;
});

function applyAccountsProvider(provider) {
  const gmail = provider === "gmail";
  document.getElementById("accounts-user-label").firstChild.textContent = gmail ? "Email" : "Username";
  document.getElementById("accounts-password-label").firstChild.textContent = gmail ? "App password" : "Password";
  document.getElementById("accounts-password").placeholder = gmail ? "16-character Google App Password" : "";
  document.getElementById("accounts-form-note").textContent = gmail
    ? "Use your Gmail address and an App Password (not your normal password)."
    : "Use your full mail.merhab.com email address and your normal password. No app password needed.";
}

document.getElementById("accounts-add-open").addEventListener("click", () => {
  document.getElementById("accounts-form").hidden = false;
  document.getElementById("accounts-form-title").textContent = "Add account";
  document.getElementById("accounts-provider").value = "merhab";
  document.getElementById("accounts-user").value = "";
  document.getElementById("accounts-name").value = "";
  document.getElementById("accounts-password").value = "";
  applyAccountsProvider("merhab");
});

document.getElementById("accounts-provider").addEventListener("change", (e) => {
  applyAccountsProvider(e.target.value);
});

document.getElementById("accounts-form-cancel").addEventListener("click", () => {
  document.getElementById("accounts-form").hidden = true;
});

document.getElementById("accounts-form-save").addEventListener("click", async () => {
  const provider = document.getElementById("accounts-provider").value;
  const user = document.getElementById("accounts-user").value.trim();
  const name = document.getElementById("accounts-name").value.trim();
  const password = document.getElementById("accounts-password").value;
  if (!user) {
    notify(provider === "gmail" ? "Email is required" : "Username is required");
    return;
  }
  if (!password.trim()) {
    notify(provider === "gmail" ? "App password is required" : "Password is required");
    return;
  }
  try {
    await api.accountsAdd({ provider, user, password, name });
    notify("Account added");
    document.getElementById("accounts-form").hidden = true;
    document.getElementById("accounts-password").value = "";
    const accounts = await api.accounts();
    update({ accounts });
    const folders = await api.folders();
    update({ folders: markSelectedFolder(folders, getState().selection || {}) });
  } catch (err) {
    notify(err.message);
  }
});

document.getElementById("search").addEventListener("input", (event) => {
  window.clearTimeout(searchTimer);
  const value = event.target.value;
  searchTimer = window.setTimeout(() => search(value), 250);
});

setupBlacklistForm(notify, applyBlacklistEntry);
setupAgent();
setupTools();
ready();
boot();

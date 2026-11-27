import { escapeHTML } from "../util/format.js";

let setup = false;

function selectableFolders(state) {
  const selection = state.selection || {};
  return (state.folders || []).filter((folder) => {
    const attributes = folder.attributes || [];
    const noselect = attributes.some((item) => String(item).toLowerCase() === "\\noselect");
    return folder.selectable !== false
      && !noselect
      && (!selection.account_id || !folder.account_id || folder.account_id === selection.account_id)
      && folder.mailbox !== selection.mailbox;
  });
}

function setupBulkToolbar(handlers) {
  if (setup) return;
  setup = true;
  const toolbar = document.getElementById("bulk-toolbar");
  toolbar.addEventListener("click", (event) => {
    const button = event.target.closest("button[data-bulk]");
    if (!button) return;
    const action = button.dataset.bulk;
    if (action === "delete" && handlers.onDelete) handlers.onDelete();
    if (action === "read" && handlers.onToggleRead) handlers.onToggleRead();
    if (action === "archive" && handlers.onArchive) handlers.onArchive();
  });
  const move = document.getElementById("bulk-move");
  move.addEventListener("change", (event) => {
    const target = event.currentTarget.value;
    event.currentTarget.value = "";
    if (target && handlers.onMove) handlers.onMove(target);
  });
  document.getElementById("select-all").addEventListener("change", (event) => {
    if (handlers.onSelectAll) handlers.onSelectAll(event.currentTarget.checked);
  });
}

export function renderBulkToolbar(state, handlers = {}) {
  setupBulkToolbar(handlers);
  const toolbar = document.getElementById("bulk-toolbar");
  const count = document.getElementById("bulk-count");
  const selectAll = document.getElementById("select-all");
  const readButton = toolbar.querySelector('button[data-bulk="read"]');
  const readLabel = readButton.querySelector("span");
  const move = document.getElementById("bulk-move");
  const uids = state.selectedUIDs || [];
  const selected = new Set(uids);
  const messages = state.messages || [];
  const selectedMessages = messages.filter((message) => selected.has(message.uid));

  toolbar.hidden = uids.length === 0;
  count.textContent = `${uids.length} selected`;
  const allSelected = messages.length > 0 && selectedMessages.length === messages.length;
  selectAll.checked = allSelected;
  selectAll.indeterminate = selectedMessages.length > 0 && !allSelected;
  const anyUnread = selectedMessages.some((message) => !message.seen);
  readLabel.textContent = anyUnread ? "Mark read" : "Mark unread";
  readButton.title = anyUnread ? "Mark all selected messages as read" : "Mark all selected messages as unread";

  const current = move.value;
  move.innerHTML = '<option value="">Move to…</option>' + selectableFolders(state).map((folder) => (
    `<option value="${escapeHTML(folder.mailbox)}">${escapeHTML(folder.mailbox)}</option>`
  )).join("");
  if (Array.from(move.options).some((option) => option.value === current)) move.value = current;
}

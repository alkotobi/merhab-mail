import { getState } from "../store.js";
import { escapeHTML, formatRelativeTime } from "../util/format.js";

const collapsedAccounts = new Set();
const expandedFolders = new Set();
let selectFolder = null;

function mailboxSpecial(attributes) {
  const labels = {
    "\\Archive": "archive",
    "\\Sent": "sent",
    "\\Trash": "trash",
    "\\Drafts": "drafts",
    "\\Junk": "junk",
    "\\Flagged": "flagged",
    "\\Important": "important",
  };
  for (const attr of attributes) {
    if (labels[attr]) return labels[attr];
  }
  return "";
}

function folderDetailKey(folder) {
  return `${encodeURIComponent(folder.account_id || "")}::${encodeURIComponent(folder.mailbox || "")}`;
}

function folderCounts(folder) {
  const stats = folder.stats || {};
  const fetched = Number(folder.fetched_count ?? stats.fetched ?? 0);
  const remote = Number(folder.remote_count ?? stats.total ?? 0);
  return {
    fetched: Number.isFinite(fetched) ? fetched : 0,
    remote: Number.isFinite(remote) ? remote : 0,
  };
}

function renderFolderDetails(folder, open) {
  const counts = folderCounts(folder);
  const error = String(folder.error || "").trim();
  const syncing = Boolean(folder.syncing);
  const lastSync = syncing ? "syncing…" : formatRelativeTime(folder.last_synced_at);
  return `
    <div class="folder-detail" ${open ? "" : "hidden"}>
      <div class="folder-detail-row">
        <span class="folder-detail-label">Last error</span>
        <span class="folder-detail-value ${error ? "error" : ""}">${escapeHTML(error || "None")}</span>
      </div>
      <div class="folder-detail-row">
        <span class="folder-detail-label">Last sync</span>
        <span class="folder-detail-value">${escapeHTML(lastSync)}</span>
      </div>
      <div class="folder-detail-row">
        <span class="folder-detail-label">Fetched</span>
        <span class="folder-detail-value">${counts.fetched} / ${counts.remote} emails</span>
      </div>
    </div>
  `;
}

export function renderMailboxes(state, onSelect) {
  if (onSelect) selectFolder = onSelect;
  const ul = document.getElementById("mailbox-entries");
  if (!ul) return;
  const folders = state.folders || [];
  document.getElementById("mailbox-count").textContent = String(folders.length);
  if (!folders.length) {
    ul.innerHTML = '<li class="entry muted">No folders available.</li>';
    return;
  }
  const accounts = state.accounts || [];
  const accountOrder = new Map(accounts.map((account, index) => [account.id, index]));
  const groups = new Map();
  for (const folder of folders) {
    const accountID = folder.account_id || "";
    if (!groups.has(accountID)) groups.set(accountID, []);
    groups.get(accountID).push(folder);
  }
  const accountIDs = [...groups.keys()].sort((a, b) => {
    const ai = accountOrder.has(a) ? accountOrder.get(a) : Number.MAX_SAFE_INTEGER;
    const bi = accountOrder.has(b) ? accountOrder.get(b) : Number.MAX_SAFE_INTEGER;
    return ai - bi || a.localeCompare(b);
  });
  const selection = state.selection || {};
  ul.innerHTML = accountIDs.map((accountID) => {
    const account = accounts.find((item) => item.id === accountID);
    const label = account ? account.name || account.user || account.id : accountID || "account";
    const accountFolders = groups.get(accountID);
    const collapsed = collapsedAccounts.has(accountID);
    const items = accountFolders.map((folder) => {
      const delimiter = folder.delimiter || "/";
      const depth = Math.max(0, folder.mailbox.split(delimiter).length - 1);
      const special = mailboxSpecial(folder.attributes || []);
      const isActive = folder.account_id === selection.account_id && folder.mailbox === selection.mailbox;
      const classes = ["mailbox", isActive ? "active" : "", folder.error ? "has-error" : ""].filter(Boolean).join(" ");
      const badge = folder.syncing
        ? '<span class="folder-syncing">syncing</span>'
        : folder.error
          ? `<span class="folder-error" title="${escapeHTML(folder.error)}">!</span>`
          : "";
      const detailKey = folderDetailKey(folder);
      const detailsOpen = expandedFolders.has(detailKey);
      return `
        <li class="folder-item">
          <div class="folder-row">
            <button class="${classes}" type="button"
              data-account-id="${escapeHTML(folder.account_id || "")}"
              data-mailbox="${escapeHTML(folder.mailbox)}" style="padding-left:${10 + depth * 14}px"
              title="${escapeHTML(folder.mailbox)}">
              <span class="mailbox-icon">${isActive ? "●" : folder.sync_enabled ? "▫" : "○"}</span>
              <span class="mailbox-name">${escapeHTML(folder.mailbox)}</span>
              ${special ? `<span class="mailbox-special">${escapeHTML(special)}</span>` : ""}
              ${badge}
            </button>
            <button class="folder-details-toggle" type="button" data-detail-key="${escapeHTML(detailKey)}"
              aria-expanded="${detailsOpen ? "true" : "false"}" aria-label="Toggle folder details"
              title="Folder details">${detailsOpen ? "▾" : "▸"}</button>
          </div>
          ${renderFolderDetails(folder, detailsOpen)}
        </li>
      `;
    }).join("");
    return `
      <li class="account-group ${collapsed ? "collapsed" : ""}">
        <button class="account-label" type="button" data-account-toggle="${escapeHTML(accountID)}"
          aria-expanded="${collapsed ? "false" : "true"}" title="Toggle account folders">
          <span class="account-caret">▾</span>
          <span class="account-name">${escapeHTML(label)}</span>
          <span class="account-count">${accountFolders.length}</span>
        </button>
        <ul ${collapsed ? "hidden" : ""}>${items}</ul>
      </li>
    `;
  }).join("");
  for (const btn of ul.querySelectorAll("button.mailbox")) {
    btn.addEventListener("click", () => {
      if (selectFolder) selectFolder(btn.dataset.accountId, btn.dataset.mailbox);
    });
  }
  for (const btn of ul.querySelectorAll("button.account-label")) {
    btn.addEventListener("click", () => {
      const accountID = btn.dataset.accountToggle || "";
      if (collapsedAccounts.has(accountID)) collapsedAccounts.delete(accountID);
      else collapsedAccounts.add(accountID);
      renderMailboxes(getState());
    });
  }
  for (const btn of ul.querySelectorAll("button.folder-details-toggle")) {
    btn.addEventListener("click", () => {
      const key = btn.dataset.detailKey || "";
      if (expandedFolders.has(key)) expandedFolders.delete(key);
      else expandedFolders.add(key);
      renderMailboxes(getState());
    });
  }
}

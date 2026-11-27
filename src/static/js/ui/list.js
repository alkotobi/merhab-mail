import { escapeHTML, formatDate } from "../util/format.js";
import { addressOf, domainOf } from "../util/blacklist.js";

let lastMessages = null;
let lastActiveUID = -1;
let lastSelectedUIDs = null;
let teleportedMenu = null;
let teleportedToggle = null;
let menuCallbacks = null;
let listenersInstalled = false;

const ACTIONS = [
  { kind: "unread", label: "Mark as unread", value: (m) => m.uid },
  { kind: "archive", label: "Send to archive", value: (m) => m.uid },
  { kind: "delete", label: "Delete permanently", value: (m) => m.uid },
  { kind: "sender", label: "Block sender", value: (m) => addressOf(m.from) },
  { kind: "domain", label: "Block domain", value: (m) => domainOf(m.from) },
  { kind: "subject", label: "Block subject", value: (m) => String(m.subject || "").trim() },
];

function menuItems(m) {
  return ACTIONS.map((item) => {
    const value = item.value(m);
    if (!value) return "";
    return `<button class="msg-menu-item" type="button" data-uid="${m.uid}" data-kind="${item.kind}" data-value="${escapeHTML(value)}">${escapeHTML(item.label)}</button>`;
  }).join("");
}

function installMenuListeners() {
  if (listenersInstalled) return;
  listenersInstalled = true;
  document.addEventListener("click", (event) => {
    if (!teleportedMenu) return;
    if (teleportedMenu.contains(event.target) || event.target.closest(".msg-toggle")) return;
    closeMenu();
  });
  document.addEventListener("scroll", closeMenu, true);
  window.addEventListener("resize", closeMenu);
  window.addEventListener("keydown", (event) => {
    if (event.key === "Escape") closeMenu();
  });
}

function closeMenu() {
  if (teleportedMenu) teleportedMenu.remove();
  if (teleportedToggle) teleportedToggle.setAttribute("aria-expanded", "false");
  teleportedMenu = null;
  teleportedToggle = null;
}

function openMenu(toggle, m, callbacks) {
  installMenuListeners();
  closeMenu();
  const menu = document.createElement("div");
  menu.className = "msg-menu teleported";
  menu.innerHTML = menuItems(m);
  document.body.appendChild(menu);

  const rect = toggle.getBoundingClientRect();
  const width = menu.offsetWidth;
  const height = menu.offsetHeight;
  let left = rect.right - width;
  let top = rect.top - height - 6;
  if (top < 8) top = rect.bottom + 6;
  left = Math.max(8, Math.min(left, window.innerWidth - width - 8));
  top = Math.max(8, Math.min(top, window.innerHeight - height - 8));
  menu.style.left = `${left}px`;
  menu.style.top = `${top}px`;

  menu.addEventListener("click", (event) => {
    const item = event.target.closest("button.msg-menu-item");
    if (!item) return;
    runAction(item, callbacks);
    closeMenu();
  });

  teleportedMenu = menu;
  teleportedToggle = toggle;
  toggle.setAttribute("aria-expanded", "true");
}

function runAction(item, callbacks) {
  const uid = Number(item.dataset.uid || item.dataset.value);
  if (!callbacks) return;
  if (item.dataset.kind === "unread") {
    callbacks.onUnread(uid);
  } else if (item.dataset.kind === "archive") {
    callbacks.onArchive(uid);
  } else if (item.dataset.kind === "delete") {
    callbacks.onDelete(uid);
  } else {
    callbacks.onBlock(item.dataset.kind, item.dataset.value);
  }
}

export function renderList(state, onSelect, onBlock, onUnread, onArchive, onDelete, onToggleSelected) {
  closeMenu();
  menuCallbacks = { onBlock, onUnread, onArchive, onDelete };
  if (state.messages === lastMessages && state.activeUID === lastActiveUID && state.selectedUIDs === lastSelectedUIDs) return;
  lastMessages = state.messages;
  lastActiveUID = state.activeUID;
  lastSelectedUIDs = state.selectedUIDs;
  const ul = document.getElementById("messages");
  const count = document.getElementById("list-count");
  count.textContent = String(state.messages.length);

  if (state.messages.length === 0) {
    ul.innerHTML = '<li class="detail empty">No important mail.</li>';
    ul.onclick = null;
    return;
  }

  const selected = new Set(state.selectedUIDs || []);
  ul.innerHTML = state.messages.map((m) => {
    const from = m.fromName || m.from || "unknown";
    const active = m.uid === state.activeUID ? " active" : "";
    const checked = selected.has(m.uid) ? " selected" : "";
    const dot = m.seen ? "dot seen" : "dot";
    const subject = String(m.subject || "").trim();
    const attachment = m.has_attachments ? '<span class="attachment-flag" title="Has attachments" aria-label="Has attachments"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M21.44 11.05l-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57a4 4 0 1 1 5.66 5.66l-8.49 8.49a2 2 0 0 1-2.83-2.83l8.49-8.48"/></svg></span>' : "";
    return `<li class="message-item${checked}">
      <input class="row-check" type="checkbox" data-uid="${m.uid}" aria-label="Select message from ${escapeHTML(from)}"${selected.has(m.uid) ? " checked" : ""}>
      <button class="message${active}" data-uid="${m.uid}" type="button">
        <span class="message-top">
          <span class="message-from"><span class="${dot}"></span>${escapeHTML(from)}</span>
          <time class="message-date">${escapeHTML(formatDate(m.date))}</time>
        </span>
        <div class="message-subject">${attachment}${escapeHTML(subject || "(no subject)")}</div>
        <div class="message-preview">${escapeHTML(m.preview || "")}</div>
      </button>
      <div class="message-actions">
        <button class="msg-toggle" type="button" data-uid="${m.uid}" aria-label="Message actions" aria-haspopup="true" aria-expanded="false">⋯</button>
      </div>
    </li>`;
  }).join("");

  ul.onclick = (event) => {
    const check = event.target.closest("input.row-check");
    if (check) {
      if (onToggleSelected) onToggleSelected(Number(check.dataset.uid), check.checked);
      return;
    }
    const select = event.target.closest("button.message");
    if (select) {
      onSelect(Number(select.dataset.uid));
      return;
    }
    const toggle = event.target.closest("button.msg-toggle");
    if (toggle) {
      if (teleportedToggle === toggle) {
        closeMenu();
        return;
      }
      const m = state.messages.find((item) => item.uid === Number(toggle.dataset.uid));
      if (m) openMenu(toggle, m, menuCallbacks);
    }
  };
}

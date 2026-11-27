import { escapeHTML, formatDate } from "../util/format.js";

function formatBytes(value) {
  const bytes = Number(value) || 0;
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function renderDetail(state, handlers = {}) {
  const article = document.getElementById("detail");
  const uid = document.getElementById("detail-uid");
  const d = state.detail;

  if (!d) {
    uid.textContent = "—";
    article.className = "detail empty";
    article.innerHTML = "<p>Select a message to read it.</p>";
    return;
  }

  uid.textContent = String(d.uid);
  article.className = "detail";
  const from = d.fromName ? `${d.fromName} <${d.from}>` : d.from;
  const body = d.format === "html" && d.html
    ? `<div class="detail-body mail-html">${d.html}</div>`
    : `<div class="detail-body">${escapeHTML(d.body || "")}</div>`;
  const selection = state.selection || {};
  const targets = (state.folders || []).filter((folder) => (
    folder.selectable !== false
    && !(folder.attributes || []).some((attr) => String(attr).toLowerCase() === "\\noselect")
    && folder.account_id === selection.account_id
    && folder.mailbox !== selection.mailbox
  ));
  const options = targets.map((folder) => (
    `<option value="${escapeHTML(folder.mailbox)}">${escapeHTML(folder.mailbox)}</option>`
  )).join("");
  const attachmentList = Array.isArray(d.attachments) ? d.attachments : [];
  const attachmentMarkup = attachmentList.length ? `
    <div class="attachments">
      <div class="attachments-title">Attachments</div>
      ${attachmentList.map((item) => {
    const key = `${d.uid}:${item.id}`;
    const busy = (state.downloadingAttachments || []).includes(key);
    return `
        <div class="attachment-item${busy ? " is-downloading" : ""}">
          <span class="attachment-icon" aria-hidden="true"><svg viewBox="0 0 24 24"><path d="M21.44 11.05l-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57a4 4 0 1 1 5.66 5.66l-8.49 8.49a2 2 0 0 1-2.83-2.83l8.49-8.48"/></svg></span>
          <span class="attachment-name">${escapeHTML(item.filename || "attachment")}</span>
          <span class="attachment-size">${formatBytes(item.size)}</span>
          <button type="button" class="ghost small attachment-download" data-action="downloadAttachment" data-attachment-id="${escapeHTML(item.id)}" ${busy ? 'disabled aria-busy="true"' : ""}>
            ${busy ? '<span class="spinner" aria-hidden="true"></span><span>Downloading…</span>' : "Download"}
          </button>
        </div>
      `;
  }).join("")}
    </div>
  ` : "";
  article.innerHTML = `
    <div class="message-toolbar">
      <button type="button" class="ghost" data-action="reply">Reply</button>
      <button type="button" class="ghost" data-action="replyAll">Reply all</button>
      <button type="button" class="ghost" data-action="redirect">Redirect</button>
      <button type="button" class="danger-btn" data-action="delete">Delete</button>
      <label class="move-control">Move to
        <select data-action="move" aria-label="Move to folder">
          <option value="">Choose folder…</option>
          ${options}
        </select>
      </label>
    </div>
    <h3>${escapeHTML(d.subject || "(no subject)")}</h3>
    <div class="detail-meta">
      ${escapeHTML(from)} · to ${escapeHTML(d.to || "—")} · ${escapeHTML(formatDate(d.date))}
    </div>
    ${body}
    ${attachmentMarkup}
  `;
  article.querySelectorAll("[data-action]").forEach((element) => {
    const action = element.dataset.action;
    if (action === "downloadAttachment") {
      element.addEventListener("click", () => {
        if (element.disabled || !handlers.downloadAttachment) return;
        handlers.downloadAttachment(d.uid, element.dataset.attachmentId);
      });
      return;
    }
    if (action === "move") {
      element.addEventListener("change", (event) => {
        const target = event.currentTarget.value;
        if (target && handlers.move) handlers.move(d.uid, target);
        event.currentTarget.value = "";
      });
      return;
    }
    element.addEventListener("click", () => {
      if (handlers[action]) handlers[action](d.uid);
    });
  });
}

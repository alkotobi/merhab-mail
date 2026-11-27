import { api } from "../api.js";
import { escapeHTML } from "../util/format.js";
import { getState, update } from "../store.js";

export function renderBlacklist(state, notify) {
  const ul = document.getElementById("blacklist-entries");
  const count = document.getElementById("blacklist-count");
  count.textContent = String(state.blacklist.length);

  if (state.blacklist.length === 0) {
    ul.innerHTML = '<li class="entry muted">No rules. All mail is important.</li>';
    return;
  }

  ul.innerHTML = state.blacklist.map((entry, index) => `
    <li class="entry" data-index="${index}">
      <span class="entry-value">
        <span class="entry-kind">${escapeHTML(entry.kind)}</span><br>
        ${escapeHTML(entry.value)}
      </span>
      <button class="entry-remove" type="button" title="Remove" aria-label="Remove rule">×</button>
    </li>
  `).join("");

  for (const btn of ul.querySelectorAll("button.entry-remove")) {
    btn.addEventListener("click", () => {
      const li = btn.closest("li.entry");
      const entry = state.blacklist[Number(li.dataset.index)];
      if (!entry) return;
      api.removeBlacklist(entry.kind, entry.value)
        .then(() => {
          update({
            blacklist: getState().blacklist.filter(
              (e) => !(e.kind === entry.kind && e.value === entry.value)
            ),
          });
        })
        .catch((err) => notify(err.message));
    });
  }
}

export function setupBlacklistForm(notify, onAdded) {
  const form = document.getElementById("blacklist-form");
  const kind = document.getElementById("blacklist-kind");
  const value = document.getElementById("blacklist-value");
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    const v = value.value.trim();
    if (!v) return;
    api.addBlacklist(kind.value, v)
      .then((entry) => {
        value.value = "";
        if (onAdded) onAdded(entry);
        notify("Rule added");
      })
      .catch((err) => notify(err.message));
  });
}

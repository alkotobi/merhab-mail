import { api } from "../api.js";
import { update } from "../store.js";
import { escapeHTML } from "../util/format.js";

export function renderAccountsList(state, { confirmDialog, notify }) {
  const el = document.getElementById("accounts-list");
  if (!el) return;
  const accounts = state.accounts || [];
  if (!accounts.length) {
    el.innerHTML = '<div class="entry muted">No accounts configured.</div>';
    return;
  }
  el.innerHTML = accounts.map((acc) => {
    const name = escapeHTML(acc.name || acc.id || "account");
    const user = escapeHTML(acc.user || "");
    const host = escapeHTML(acc.host || "");
    const auth = acc.auth_type === "oauth2" ? "OAuth2" : "Password/App password";
    return `
      <div class="account-row">
        <div class="account-info">
          <div class="account-title">${name}</div>
          <div class="account-sub">${user}${host ? " · " + host : ""} · ${auth}</div>
        </div>
        <div class="account-actions">
          <button class="ghost small" type="button" data-acc-edit="${escapeHTML(acc.id)}">Edit</button>
          <button class="ghost small danger-btn" type="button" data-acc-del="${escapeHTML(acc.id)}">Delete</button>
        </div>
      </div>
    `;
  }).join("");
  el.querySelectorAll("button[data-acc-del]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const id = btn.dataset.accDel;
      const acc = accounts.find((a) => a.id === id);
      const label = acc ? (acc.name || acc.user || id) : id;
      const ok = await confirmDialog("Delete account?", `Delete "${label}" and all locally stored mailbox data for it? This cannot be undone.`, "Delete");
      if (!ok) return;
      try {
        await api.accountsRemove(id);
        notify("Account deleted");
        const next = await api.accounts();
        update({ accounts: next });
      } catch (err) {
        notify(err.message);
      }
    });
  });
  el.querySelectorAll("button[data-acc-edit]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const id = btn.dataset.accEdit;
      const acc = accounts.find((a) => a.id === id);
      if (!acc) return;
      const newName = window.prompt("Display name", acc.name || "");
      if (newName === null) return;
      const changePass = window.confirm("Change password/app password for this account?");
      try {
        if (newName !== (acc.name || "")) {
          await api.accountsUpdate({ account_id: id, name: newName });
        }
        if (changePass) {
          const pw = window.prompt("New password/app password (input hidden in many terminals, here visible):", "");
          if (pw && pw.trim()) {
            await api.accountsSetPassword(id, pw.trim());
          }
        }
        notify("Account updated");
        const next = await api.accounts();
        update({ accounts: next });
      } catch (err) {
        notify(err.message);
      }
    });
  });
}


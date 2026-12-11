import { call } from "./bridge.js";
import { getState } from "./store.js";

function scope(extra = {}) {
  const selection = getState().selection || {};
  const params = {};
  if (selection.account_id) params.account_id = selection.account_id;
  if (selection.mailbox) params.mailbox = selection.mailbox;
  return { ...params, ...extra };
}

export const api = {
  refresh: (params) => call("mail.refresh", params || scope()),
  more: (count) => call("mail.more", scope({ count })),
  fetchAll: () => call("mail.fetch_all", scope()),
  downloadAttachment: (uid, attachmentID) => call("mail.attachment_download", scope({ uid, attachment_id: attachmentID }), 60000),
  pickAttachments: () => call("mail.attachment_pick", {}, 300000),
  list: () => call("mail.list", scope()),
  search: (query) => call("mail.search", scope({ query })),
  show: (uid) => call("mail.show", scope({ uid })),
  markUnread: (uid) => call("mail.unread", scope({ uid })),
  archive: (uid) => call("mail.archive", scope({ uid })),
  deleteMessage: (uid) => call("mail.delete", scope({ uid })),
  readMany: (uids, read) => call("mail.read", scope({ uids, read })),
  deleteMany: (uids) => call("mail.delete_many", scope({ uids })),
  archiveMany: (uids) => call("mail.archive_many", scope({ uids })),
  moveMany: (uids, target) => call("mail.move_many", scope({ uids, target })),
  move: (uid, target) => call("mail.move", scope({ uid, target })),
  compose: (kind, uid) => call("mail.compose", scope({ kind, uid })),
  send: (draft) => call("mail.send", { ...scope(), ...draft }, 120000),
  accounts: () => call("accounts.list"),
  accountsAdd: (payload) => call("accounts.add", payload || {}, 60000),
  accountsRemove: (accountID) => call("accounts.remove", { account_id: accountID }, 60000),
  accountsUpdate: (payload) => call("accounts.update", payload || {}, 60000),
  accountsSetPassword: (accountID, password) => call("accounts.set_password", { account_id: accountID, password }, 60000),
  folders: () => call("mail.folders"),
  createFolder: (name, accountID) => call("mail.folder_create", { name, account_id: accountID || scope().account_id || "" }),
  select: (accountID, mailbox) => call("mail.select", { account_id: accountID, mailbox }),
  stats: () => call("app.stats", scope()),
  status: () => call("app.status"),
  blacklist: () => call("blacklist.list"),
  addBlacklist: (kind, value) => call("blacklist.add", { kind, value }),
  removeBlacklist: (kind, value) => call("blacklist.remove", { kind, value }),
  agentSend: (text, context) => call("agent.send", { text, context }, 60000),
  agentAbort: () => call("agent.abort", {}, 30000),
  agentReset: () => call("agent.reset", {}, 30000),
  agentAnswer: (id, answers) => call("agent.answer", { id, answers }, 30000),
  agentQuestionReject: (id) => call("agent.question_reject", { id }, 30000),
  agentPermissionReply: (id, sessionID, response) => call("agent.permission_reply", { id, session_id: sessionID, response }, 30000),
  toolsList: () => call("tools.list"),
  toolsToggle: (name, enabled) => call("tools.toggle", { name, enabled }),
  toolsRemove: (name) => call("tools.remove", { name }),
};

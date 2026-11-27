const state = {
  status: null,
  stats: null,
  messages: [],
  detail: null,
  blacklist: [],
  accounts: [],
  folders: [],
  selection: null,
  activeUID: 0,
  selectedUIDs: [],
  error: null,
  loading: false,
  detailLoading: false,
  moreLoading: false,
  fetchAll: null,
  downloadingAttachments: [],
  blacklistOpen: false,
  mailboxesOpen: false,
};

const listeners = new Set();

export function getState() {
  return state;
}

export function update(patch) {
  Object.assign(state, patch);
  for (const fn of listeners) fn(state);
}

export function subscribe(fn) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

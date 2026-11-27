const labels = {
  headers: "Fetching headers",
  bodies: "Downloading messages",
  complete: "Finishing",
};

export function renderFetchProgress(state) {
  const row = document.getElementById("fetch-progress");
  const label = document.getElementById("fetch-progress-label");
  const bar = document.getElementById("fetch-progress-bar");
  const button = document.getElementById("fetch-all");
  const progress = state.fetchAll;
  if (!progress || !progress.active) {
    row.hidden = true;
    if (button) button.disabled = false;
    return;
  }
  row.hidden = false;
  if (button) button.disabled = true;
  const phase = labels[progress.phase] || progress.phase || "Fetching";
  const total = Number(progress.total) || 0;
  const done = Number(progress.done) || 0;
  label.textContent = `${phase}… ${done}/${total}`;
  bar.max = total > 0 ? total : 1;
  bar.value = done;
}

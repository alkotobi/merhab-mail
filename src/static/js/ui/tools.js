import { api } from "../api.js";

function toolRow(tool, reload) {
  const row = document.createElement("div");
  row.className = "tool-row";

  const main = document.createElement("div");
  main.className = "tool-main";
  const name = document.createElement("strong");
  name.textContent = tool.name;
  const description = document.createElement("p");
  description.className = "tool-description";
  description.textContent = tool.description || "No description";
  const path = document.createElement("code");
  path.className = "tool-path";
  path.textContent = tool.script_path;
  main.append(name, description, path);

  const actions = document.createElement("div");
  actions.className = "tool-actions";

  const toggleLabel = document.createElement("label");
  toggleLabel.className = "tool-toggle";
  const toggle = document.createElement("input");
  toggle.type = "checkbox";
  toggle.checked = Boolean(tool.enabled);
  toggle.addEventListener("change", () => {
    void api.toolsToggle(tool.name, toggle.checked)
      .catch((err) => {
        toggle.checked = !toggle.checked;
        window.alert(err.message);
      });
  });
  const toggleText = document.createElement("span");
  toggleText.textContent = "Enabled";
  toggleLabel.append(toggle, toggleText);

  const remove = document.createElement("button");
  remove.type = "button";
  remove.className = "danger-btn small";
  remove.textContent = "Remove";
  remove.addEventListener("click", () => {
    if (!window.confirm(`Remove tool "${tool.name}"? The script will be deleted.`)) return;
    void api.toolsRemove(tool.name)
      .then(() => reload())
      .catch((err) => window.alert(err.message));
  });

  actions.append(toggleLabel, remove);
  row.append(main, actions);
  return row;
}

async function load(list) {
  list.replaceChildren();
  const status = document.createElement("p");
  status.className = "compose-note";
  status.textContent = "Loading…";
  list.appendChild(status);
  let tools = [];
  try {
    tools = await api.toolsList();
  } catch (err) {
    status.textContent = err.message;
    return;
  }
  list.replaceChildren();
  if (!tools || tools.length === 0) {
    const empty = document.createElement("p");
    empty.className = "compose-note";
    empty.textContent = "No custom tools yet. Ask the agent to create one.";
    list.appendChild(empty);
    return;
  }
  const reload = () => load(list);
  for (const tool of tools) {
    list.appendChild(toolRow(tool, reload));
  }
}

export function setupTools() {
  const overlay = document.getElementById("tools-overlay");
  const openButton = document.getElementById("tools-toggle");
  const closeButton = document.getElementById("tools-close");
  const list = document.getElementById("tools-list");
  if (!overlay || !openButton || !closeButton || !list) return;

  const close = () => { overlay.hidden = true; };
  openButton.addEventListener("click", () => {
    overlay.hidden = false;
    void load(list);
  });
  closeButton.addEventListener("click", close);
  overlay.addEventListener("click", (event) => {
    if (event.target === overlay) close();
  });
  document.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && !overlay.hidden) close();
  });
}

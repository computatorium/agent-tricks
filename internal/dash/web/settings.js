import {element, heading, options} from "./dom.js";

const names = {
  "dash.screen": "Starting screen",
  "dash.interval": "Activity check interval",
  "dash.logo": "Terminal logo",
  "dash.tips": "Tips to show",
  "usage.range": "Default date range",
  "usage.filter": "Default usage filter",
  "usage.harnesses": "Harnesses to read",
  "usage.accounts": "Fetch account limits and balances",
  "usage.poll": "Account check interval",
  "usage.budget.daily": "Daily limit (USD)",
  "usage.budget.weekly": "Weekly limit (USD)",
  "usage.budget.monthly": "Monthly limit (USD)",
  "usage.budget.warn": "Warning threshold (%)",
  "usage.budget.basis": "Spend to count",
  "usage.stale_after": "Warn when provider data is older than",
  "usage.tips.hidden": "Hidden tips",
};

const labels = {
  overview: "Usage summary",
  plans: "Account limits",
  today: "Today",
  "7d": "Last 7 days",
  "30d": "Last 30 days",
  all: "All time",
  paid: "Money paid",
  value: "Value at API prices",
};

const preferenceOrder = ["Dashboard", "Usage defaults", "Accounts and data", "Budgets", "Tips"];
const saveDelay = 650;
const controls = new WeakMap();

function category(spec) {
  const name = spec.name;
  if (name === "dash.tips" || name.startsWith("usage.tips.")) return "Tips";
  if (name.startsWith("dash.")) return "Dashboard";
  if (name.startsWith("usage.budget.")) return "Budgets";
  if (name === "usage.range" || name === "usage.filter") return "Usage defaults";
  if (name.startsWith("usage.")) return "Accounts and data";
  return spec.group;
}

function choices(spec) {
  const set = element("fieldset", "setting-choices");
  set.id = "setting-" + spec.name;
  for (const value of spec.values) {
    const label = element("label");
    const box = element("input");
    box.type = "checkbox";
    box.value = value;
    label.append(box, heading(value.replaceAll("-", " ")));
    set.append(label);
  }
  return set;
}

function field(spec) {
  if (spec.kind === "list" && spec.values?.length) return choices(spec);
  const toggle = spec.kind === "bool" || (spec.kind === "enum" && spec.values?.length === 2 && spec.values.includes("on") && spec.values.includes("off"));
  const select = !toggle && spec.kind === "enum";
  const input = element(select ? "select" : "input");
  input.id = "setting-" + spec.name;
  if (toggle) input.type = "checkbox";
  if (spec.kind === "int") {
    input.type = "number";
    input.required = true;
    input.min = spec.values?.[0] || "0";
    if (spec.values?.[1]) input.max = spec.values[1];
  }
  if (select) options(input, spec.values, spec.value, value => labels[value] || heading(value));
  return input;
}

export function orderedChoices(values, saved) {
  const selected = new Set(saved.split(",").map(value => value.trim()));
  return values.filter(value => selected.has(value)).join(",");
}

function stateOf(input, spec, status, save) {
  const enabled = spec.kind === "bool" ? "true" : "on";
  const disabled = spec.kind === "bool" ? "false" : "off";
  const checkbox = input.type === "checkbox";
  const boxes = input.tagName === "FIELDSET" ? [...input.querySelectorAll("input")] : null;
  const value = () => {
    if (boxes) return boxes.filter(box => box.checked).map(box => box.value).join(",");
    return checkbox ? (input.checked ? enabled : disabled) : input.value;
  };
  const show = saved => {
    if (boxes) {
      const selected = new Set(saved.split(",").map(value => value.trim()));
      for (const box of boxes) box.checked = selected.has(box.value);
    } else if (checkbox) input.checked = saved === enabled;
    else input.value = saved;
  };
  let timer, saving = false, queued = false, edited = false;
  function refresh(saved) {
    if (boxes) saved = orderedChoices(spec.values, saved);
    const current = value();
    const wasSaved = current === input.dataset.saved;
    if (!saving && !timer && wasSaved) {
      show(saved);
      if (current !== saved) status.textContent = "";
    }
    input.dataset.saved = saved;
  }
  async function commit(retry = false) {
    clearTimeout(timer);
    timer = null;
    const draft = value();
    if (saving) {
      queued = true;
      return;
    }
    if (!edited && !retry) return;
    if (!input.validity.valid) {
      input.setAttribute("aria-invalid", "true");
      status.textContent = input.validationMessage;
      return;
    }
    input.removeAttribute("aria-invalid");
    if (draft === input.dataset.saved) {
      edited = false;
      status.textContent = "";
      return;
    }
    edited = false;
    saving = true;
    status.textContent = "Saving…";
    try {
      if (await save(spec.name, draft)) {
        input.dataset.saved = draft;
        status.textContent = value() === draft ? "Saved" : "";
      } else {
        status.textContent = "Couldn’t save this change";
      }
    } finally {
      saving = false;
      if (queued) {
        queued = false;
        commit();
      }
    }
  }
  input.addEventListener("input", event => {
    edited = true;
    if (boxes || checkbox || input.tagName === "SELECT" || event.isComposing) return;
    status.textContent = "";
    clearTimeout(timer);
    timer = setTimeout(commit, saveDelay);
  });
  input.addEventListener("change", () => {
    edited = true;
    commit();
  });
  input.addEventListener("blur", () => commit());
  show(spec.value);
  input.dataset.saved = value();
  return {refresh, commit};
}

function settingForm(spec, save) {
  const row = element("form", "setting");
  const copy = element("div", "setting-copy");
  const input = field(spec);
  const list = input.tagName === "FIELDSET";
  const label = element(list ? "span" : "label", "setting-label", names[spec.name] || heading(spec.name.split(".").at(-1).replaceAll("_", " ")));
  const meaning = element("p", "", spec.meaning);
  meaning.id = "meaning-" + spec.name;
  if (list) {
    label.id = "label-" + spec.name;
    input.setAttribute("aria-labelledby", label.id);
  } else label.htmlFor = input.id;
  const key = element("code", "setting-key", spec.name);
  copy.append(label, meaning, key);
  const control = element("div", "setting-control");
  const status = element("span", "setting-status");
  status.id = "status-" + spec.name;
  status.setAttribute("role", "status");
  input.setAttribute("aria-describedby", meaning.id + " " + status.id);
  control.append(input, status);
  row.append(copy, control);
  const state = stateOf(input, spec, status, save);
  controls.set(input, state);
  row.onsubmit = event => {
    event.preventDefault();
    state.commit(true);
  };
  return row;
}

function updateSettings(settings) {
  for (const spec of settings || []) {
    const input = document.getElementById("setting-" + spec.name);
    if (!input) continue;
    const state = controls.get(input);
    if (state) state.refresh(spec.value);
  }
}

function filterSettings(group, term, empty) {
  const search = term.trim().toLowerCase();
  let any = false;
  for (const section of group.querySelectorAll(".settings-group")) {
    for (const row of section.querySelectorAll(".setting")) row.hidden = !row.textContent.toLowerCase().includes(search);
    section.hidden = !section.querySelector(".setting:not([hidden])");
    if (search) {
      section.dataset.beforeSearch ??= String(section.open);
      section.open = !section.hidden;
    } else if (section.dataset.beforeSearch != null) {
      section.open = section.dataset.beforeSearch === "true";
      delete section.dataset.beforeSearch;
    }
    any ||= !section.hidden;
  }
  empty.hidden = any;
}

export function settingsView(settings, save, previous) {
  if (previous?.className === "settings-groups") {
    updateSettings(settings);
    return previous;
  }
  const group = element("div", "settings-groups");
  const search = element("input");
  search.type = "search";
  search.placeholder = "Find a setting";
  search.setAttribute("aria-label", "Find a setting");
  const tools = element("div", "settings-tools");
  const showKeys = element("label");
  const toggle = element("input");
  toggle.type = "checkbox";
  showKeys.append(toggle, "Show setting keys");
  tools.append(search, showKeys);
  group.append(tools);
  const entries = new Map(preferenceOrder.map(title => [title, []]));
  for (const spec of settings || []) {
    const title = category(spec);
    if (!entries.has(title)) entries.set(title, []);
    entries.get(title).push(spec);
  }
  for (const [title, specs] of entries) {
    if (!specs.length) continue;
    const section = element("details", "settings-group");
    section.open = title === "Dashboard" || title === "Usage defaults";
    const list = element("div", "settings-list");
    specs.forEach(spec => list.append(settingForm(spec, save)));
    section.append(element("summary", "", title), list);
    group.append(section);
  }
  const empty = element("p", "empty", "No settings match your search.");
  group.append(empty);
  search.oninput = () => filterSettings(group, search.value, empty);
  search.oninput();
  return group;
}

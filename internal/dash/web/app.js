import {icon} from "./icons.js";
import {failure, post, readView} from "./api.js";
import {detailRoute, navigation, route, routeURL, screenRoute} from "./navigation.js";
import {teamView} from "./team.js";
import {accountsView, agentsView} from "./activity.js";
import {button, element, enableBackdropDismiss, heading} from "./dom.js";
import {layoutEditor} from "./editor.js";
import {usageTable, settingsView, groupsView} from "./views.js";
import {overview} from "./widgets.js";

const byID = id => document.getElementById(id);
const content = byID("content");
const detail = byID("detail");
let query = new URLSearchParams(location.search);
let acceptedQuery = "";
const showNavigation = navigation(screen);
let liveTimer, filterTimer;
let detailKey = "";
let view, controller, lastETag = "", lastBody = "", lastActions = "";
let editing = false, dirtyFilter = false, revision = 0, pending = false;
const titleFor = (data, id) => heading(data.screens.find(item => item.id === id)?.title || id);

function message(text, error = false) {
  const node = byID(detail.open ? "detail-status" : "status");
  node.dataset.tone = error ? "bad" : "";
  node.textContent = text;
}

async function mutate(path, payload) {
  try {
    const result = await post(path, payload);
    byID("status").textContent = result.status || "Saved.";
    byID("status").dataset.tone = "";
    lastETag = "";
    return true;
  } catch (error) {
    message(error.message, true);
    return false;
  }
}

function navigate(changes, push = false) {
  clearTimeout(filterTimer);
  const next = route(changes, query);
  if (next.toString() !== query.toString()) {
    history[push ? "pushState" : "replaceState"](null, "", routeURL(next));
  }
  query = next;
  editing = false;
  if (detail.open && !query.has("dimension")) detail.close();
  byID("status").textContent = "";
  lastETag = "";
  load(true);
}

function screen(id, drill) {
  byID("main").focus({preventScroll: true});
  window.scrollTo(0, 0);
  const next = screenRoute(id, drill);
  if (dirtyFilter) {
    next.filter = byID("filter").value.trim();
    next.range = byID("range").value;
    dirtyFilter = false;
  }
  navigate(next, true);
}

function openRow(row) {
  navigate(detailRoute(row, query), true);
}

window.addEventListener("popstate", () => {
  clearTimeout(filterTimer);
  query = new URLSearchParams(location.search);
  lastBody = ""; // An immediate sort may have changed the table before its view arrived.
  byID("main").focus({preventScroll: true});
  editing = dirtyFilter = false;
  if (detail.open && !query.has("dimension")) detail.close();
  lastETag = "";
  load(true);
});

function chrome(data) {
  showNavigation(data, query, editing, dirtyFilter);
  content.dataset.screen = data.screen;
  const actionKey = JSON.stringify([data.screen, editing, data.ready, Boolean(data.groups?.some(group => group.table)), query.get("sources"), query.get("compare")]);
  if (lastActions !== actionKey) {
    const actions = byID("actions");
    actions.replaceChildren();
    if (data.screen === "overview" && !editing) {
      const edit = button("Edit layout", editLayout);
      edit.prepend(icon("edit"));
      edit.disabled = !data.ready;
      actions.append(edit);
    }
    if (data.screen === "agents" && data.groups?.some(group => group.table)) {
      const table = query.has("compare");
      actions.append(button(table ? "Show list" : "Show table", () => navigate({compare: table ? null : "true"}), "link"));
    }
    if (data.screen === "plans") {
      const sources = query.has("sources");
      actions.append(button(sources ? "Hide sources" : "Show sources", () => navigate({sources: sources ? null : "true"})));
    }
    lastActions = actionKey;
  }
}

function editLayout() {
  if (!view?.ready || pending) return;
  const baseline = view.layout_revision;
  editing = true;
  lastBody = "";
  suspendLive();
  chrome(view);
  const editor = layoutEditor(view, async draft => {
    pending = true;
    try {
      if (await mutate("layout", {layout: draft, revision: baseline})) await finishLayout(editor);
    }
    finally { pending = false; }
  }, () => finishLayout(editor));
  content.replaceChildren(editor);
}

async function finishLayout(editor) {
  if (!editing || !editor.isConnected) return;
  // Fetch the saved revision before allowing another editor to open.
  await load(true);
  if (!editing || !editor.isConnected) return;
  editing = false;
  lastBody = "";
  render(view);
  byID("actions").querySelector("button")?.focus();
  scheduleLive();
}

function preserveTableScroll(root) {
  const positions = new Map(Array.from(root.querySelectorAll(".table-wrap"), node =>
    [node.dataset.tableScope, [node.scrollLeft, node.scrollTop]]));
  return () => {
    for (const node of root.querySelectorAll(".table-wrap")) {
      const position = positions.get(node.dataset.tableScope);
      if (position) [node.scrollLeft, node.scrollTop] = position;
    }
  };
}

function showDetail(data) {
  if (!data.detail || !query.has("dimension")) return;
  const key = JSON.stringify([query.get("dimension"), query.get("value"), query.get("model_provider"), data.detail]);
  if (detail.open && detailKey === key) return;
  detailKey = key;
  const info = data.detail;
  const value = query.get("value");
  byID("detail-status").textContent = "";
  byID("detail-title").textContent = info.title;
  const body = byID("detail-body");
  const restoreScroll = preserveTableScroll(body);
  const focused = body.contains(document.activeElement) ? document.activeElement.dataset.focusKey : null;
  body.replaceChildren(groupsView(info.groups, openRow, 3, ["detail", query.get("dimension"), query.get("value")]));
  restoreScroll();
  if (info.range) {
    const filter = button("Show matching usage", () => {
      dirtyFilter = false;
      const destination = data.screen === "agents" ? "sessions" : "overview";
      const next = {...screenRoute(destination), filter: info.filter || "", range: info.range,
        provider: info.provider, account: info.account};
      navigate(next, true);
    });
    filter.prepend(icon("filter"));
    body.append(filter);
  }
  if (info.account_action) {
    const use = button("Use " + info.account_action + " for new launches", async () => {
      use.disabled = true;
      const saved = await mutate("accounts", {value, id: info.account_id});
      use.disabled = false;
      if (saved && detailKey === key) detail.close();
    });
    body.prepend(use);
  }
  if (!detail.open) detail.showModal();
  else if (focused) {
    const match = Array.from(body.querySelectorAll("[data-focus-key]")).find(control => control.dataset.focusKey === focused);
    (match || byID("close-detail")).focus({preventScroll: true});
  }
}

function render(data) {
  chrome(data);
  if (editing) return;
  const open = openRow;
  const key = JSON.stringify([data.screen, data.ready, data.widgets, data.settings, data.groups, data.table, data.tips, data.team, data.pulse, query.get("compare"), query.get("sort"), query.get("reverse")]);
  if (key !== lastBody) {
    const focused = content.contains(document.activeElement) ? document.activeElement.dataset.focusKey : null;
    const restoreScroll = preserveTableScroll(content);
    let node;
    if (data.screen === "team") node = teamView(data.team, post);
    else if (!data.ready && !["agents", "settings"].includes(data.screen)) node = element("p", "empty", "Reading local activity…");
    else if (data.screen === "overview") node = overview(data, async id => { if (await mutate("tips", {id})) load(true); }, screen, content.firstElementChild);
    else if (data.screen === "settings") node = settingsView(data.settings, async (name, value) => {
      const saved = await mutate("settings", {name, value});
      if (saved) load(true);
      return saved;
    }, content.firstElementChild);
    else if (data.screen === "agents") node = agentsView(data, open, screen, query.has("compare"), content.firstElementChild);
    else if (data.screen === "accounts" && !data.table) node = accountsView(data, open, screen);
    else if (data.table) node = usageTable(data.table, open, data.screen, query, titleFor(data, data.screen),
      (index, reverse) => navigate({screen: data.screen, sort: index, reverse: String(reverse)}, true));
    else node = groupsView(data.groups, open, 2, [data.screen]);
    if (content.firstElementChild !== node) content.replaceChildren(node);
    if (focused && !content.contains(document.activeElement)) {
      const match = Array.from(content.querySelectorAll("[data-focus-key]")).find(control => control.dataset.focusKey === focused);
      (match || byID("main")).focus({preventScroll: true});
    }
    restoreScroll();
    lastBody = key;
  }
  showDetail(data);
}

function suspendLive() {
  clearTimeout(liveTimer);
  if (controller) {
    revision++;
    controller.abort();
    controller = null;
  }
}

function canRefresh() {
  return !document.hidden && !editing && !controller && (!detail.open || query.get("dimension") === "run");
}

function scheduleLive(delay = 0) {
  clearTimeout(liveTimer);
  if (canRefresh()) {
    liveTimer = setTimeout(() => load(), delay);
  }
}

async function load(force = false) {
  if (!force && !canRefresh()) return;
  clearTimeout(liveTimer);
  const seq = ++revision;
  let delay = 2500;
  controller?.abort();
  controller = new AbortController();
  try {
    const response = await readView(query, lastETag, force, controller.signal);
    if (seq !== revision) return;
    if (response.headers.has("Preference-Applied") || (force && response.ok)) delay = 0;
    if (response.status === 304) return;
    if (!response.ok) {
      if (response.status === 400 && view) {
        const problem = await failure(response);
        if (seq !== revision) return;
        message(problem, true);
        dirtyFilter = true;
        query = new URLSearchParams(acceptedQuery);
        history.replaceState(null, "", routeURL(query));
        return;
      }
      throw new Error(await failure(response));
    }
    const data = await response.json();
    if (seq !== revision) return;
    lastETag = response.headers.get("ETag") || "";
    if (!lastETag) delay = 2500;
    acceptedQuery = query.toString();
    view = data;
    const connection = byID("connection");
    connection.dataset.state = data.ready ? "live" : "loading";
    connection.textContent = data.ready ? (data.offline ? "Live · local only" : "Live") : "Reading activity · " + data.progress + "%";
    if (data.status && !byID("status").textContent) message(data.status);
    render(data);
  } catch (error) {
    if (seq !== revision || error.name === "AbortError") return;
    byID("connection").textContent = "Disconnected";
    byID("connection").dataset.state = "error";
    message(error.message, true);
    lastETag = "";
  } finally {
    if (seq === revision) {
      controller = null;
      content.setAttribute("aria-busy", "false");
      scheduleLive(delay);
    }
  }
}

const searchField = byID("filter");
const periodField = byID("range");
function searchUsage(changes = {}) {
  clearTimeout(filterTimer);
  dirtyFilter = false;
  navigate({filter: searchField.value.trim(), range: periodField.value, ...detailRoute(), ...changes});
}
searchField.oninput = event => {
  dirtyFilter = true;
  clearTimeout(filterTimer);
  if (!event.isComposing) filterTimer = setTimeout(searchUsage, searchField.value ? 150 : 0);
};
searchField.oncompositionend = () => searchUsage();
byID("provider").onchange = event => searchUsage({provider: event.target.value, account: null});
byID("account").onchange = event => searchUsage({account: event.target.value});
periodField.onchange = () => {
  const words = searchField.value.trim().split(/\s+/);
  if (view?.ranges.includes(words[0])) searchField.value = words.slice(1).join(" ");
  searchUsage();
};
byID("filters").onsubmit = event => { event.preventDefault(); searchUsage(); };
byID("refresh").onclick = async () => {
  if (await mutate("refresh", {})) load(true);
};
byID("close-detail").onclick = () => detail.close();
enableBackdropDismiss(detail);
detail.addEventListener("close", () => {
  detailKey = "";
  if (detail.open) return;
  if (query.has("dimension")) {
    suspendLive();
    query = route(detailRoute(), query);
    history.replaceState(null, "", routeURL(query));
  }
  lastETag = "";
  scheduleLive();
});
document.addEventListener("visibilitychange", () => {
  if (document.hidden) suspendLive();
  else scheduleLive();
});
window.addEventListener("pagehide", suspendLive);
window.addEventListener("pageshow", () => { if (!controller) scheduleLive(); });
if (!document.hidden) load(true);

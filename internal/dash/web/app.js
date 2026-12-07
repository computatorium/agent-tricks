import {icon} from "./icons.js";
import {button, element, enableBackdropDismiss, heading, options} from "./dom.js";
import {layoutEditor} from "./editor.js";
import {usageTable, settingsView, groupsView} from "./views.js";
import {overview} from "./widgets.js";

const byID = id => document.getElementById(id);
const content = byID("content");
const detail = byID("detail");
let query = new URLSearchParams(location.search);
let acceptedQuery = "";
let token = "";
if (location.hash.length > 1 && location.hash !== "#main") {
  token = location.hash.slice(1);
  history.replaceState(null, "", location.pathname + location.search);
}
try {
  if (token) sessionStorage.setItem("ax-dashboard", token);
  else token = sessionStorage.getItem("ax-dashboard") || "";
} catch { /* The launch URL also works without browser storage. */ }

let liveTimer, filterTimer;
let detailKey = "";
let view, controller, lastETag = "", lastBody = "", lastActions = "", lastNav = "";
let editing = false, dirtyFilter = false, revision = 0, pending = false;
const periodNames = {today: "Today", "7d": "Last 7 days", "30d": "Last 30 days", all: "All time"};
const titleFor = (data, id) => heading(data.screens.find(item => item.id === id)?.title || id);

async function failure(response) {
  if (response.status === 403 || response.status === 401) return "Access expired. Open the complete URL printed by ax dash --web.";
  const body = await response.json().catch(() => ({}));
  return body.status || "Request failed (" + response.status + "). Select Refresh to retry.";
}

async function mutate(path, payload) {
  try {
    const response = await fetch("/api/" + path, {
      method: "POST", headers: {"Content-Type": "application/json", "X-Ax-CSRF": token}, body: JSON.stringify(payload),
    });
    if (!response.ok) {
      let message = await failure(response);
      if (response.status === 409 && path === "layout") {
        message += " Your draft is still open. Cancel and reopen Edit layout to load the latest layout.";
      }
      throw new Error(message);
    }
    const body = await response.json();
    byID("status").textContent = body.status || "Saved.";
    lastETag = "";
    return true;
  } catch (error) {
    byID("status").textContent = error.message;
    return false;
  }
}

function route(changes, base = query) {
  const next = new URLSearchParams(base);
  for (const [key, value] of Object.entries(changes)) {
    if (value == null || value === "") next.delete(key);
    else next.set(key, value);
  }
  return next;
}

function routeURL(params) {
  return location.pathname + (params.size ? "?" + params.toString() : "");
}

function navigate(changes, push = false) {
  clearTimeout(filterTimer);
  const next = route(changes);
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

function screenRoute(id, drill) {
  return {screen: id, sort: null, reverse: null, dimension: drill?.dimension, value: drill?.value, sources: null};
}

function screen(id, drill) {
  showNavigation(false);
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
  navigate({dimension: row.dimension, value: row.value}, true);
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
  const navKey = JSON.stringify([data.screen, data.screens, query.get("range"), query.get("filter")]);
  if (lastNav !== navKey) {
    const nav = byID("navigation");
    nav.replaceChildren(...data.screens.map(item => {
      const choice = element("a", "nav-item", heading(item.title));
      choice.href = routeURL(route(screenRoute(item.id)));
      choice.onclick = event => {
        if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        screen(item.id);
      };
      choice.prepend(icon(item.id));
      choice.dataset.screen = item.id;
      if (item.id === data.screen || (data.screen === "projects" && item.id === "sessions")) choice.setAttribute("aria-current", "page");
      return choice;
    }));
    lastNav = navKey;
  }
  const title = editing ? "Edit layout" : titleFor(data, data.screen);
  byID("title").textContent = title;
  document.title = title + " · ax";
  document.querySelector(".filters").hidden = editing || ["settings", "agents"].includes(data.screen);
  const range = byID("range");
  if (!range.options.length) options(range, data.ranges, data.range, value => periodNames[value] || value);
  if (!dirtyFilter) {
    range.value = data.range;
    const first = data.filter.split(" ")[0];
    if (document.activeElement !== byID("filter")) {
      byID("filter").value = data.ranges.includes(first) ? data.filter.slice(first.length).trimStart() : data.filter;
    }
  }
  const period = periodNames[data.range]?.toLowerCase();
  byID("description").textContent = data.description?.trim().toLowerCase() === period ? "" : data.description || "";
  const actionKey = JSON.stringify([data.screen, editing, data.ready, query.get("sources")]);
  if (lastActions !== actionKey) {
    const actions = byID("actions");
    actions.replaceChildren();
    if (data.screen === "overview" && !editing) {
      const edit = button("Edit layout", editLayout);
      edit.prepend(icon("edit"));
      edit.disabled = !data.ready;
      actions.append(edit);
    }
    if (["sessions", "projects"].includes(data.screen)) {
      const next = data.screen === "sessions" ? "projects" : "sessions";
      actions.append(button("View " + next, () => screen(next)));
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
  const key = JSON.stringify([query.get("dimension"), query.get("value"), data.detail]);
  if (detail.open && detailKey === key) return;
  detailKey = key;
  const info = data.detail;
  byID("detail-title").textContent = info.title;
  const body = byID("detail-body");
  const restoreScroll = preserveTableScroll(body);
  body.replaceChildren(groupsView(info.groups, openRow, 3, ["detail", query.get("dimension"), query.get("value")]));
  restoreScroll();
  if (info.filter) {
    const filter = button("Show matching usage", () => {
      dirtyFilter = false;
      const next = {dimension: null, value: null, filter: info.filter};
      if (data.screen === "agents") next.screen = "sessions";
      navigate(next, true);
    });
    filter.prepend(icon("filter"));
    body.append(filter);
  }
  if (info.account_action) body.append(button("Use " + info.account_action + " for new launches", async () => {
    if (await mutate("accounts", {value: query.get("value")})) detail.close();
  }));
  if (!detail.open) detail.showModal();
}

function render(data) {
  chrome(data);
  if (editing) return;
  const open = openRow;
  const key = JSON.stringify([data.screen, data.ready, data.widgets, data.settings, data.groups, data.table, data.tips, query.get("sort"), query.get("reverse")]);
  if (key !== lastBody) {
    const focused = content.contains(document.activeElement) ? document.activeElement.dataset.focusKey : null;
    const restoreScroll = preserveTableScroll(content);
    let node;
    if (!data.ready && !["agents", "settings"].includes(data.screen)) node = element("p", "empty", "Reading local activity…");
    else if (data.screen === "overview") node = overview(data, async id => { if (await mutate("tips", {id})) load(true); }, screen, content.firstElementChild);
    else if (data.screen === "settings") node = settingsView(data.settings, async (name, value) => {
      const saved = await mutate("settings", {name, value});
      if (saved) load(true);
      return saved;
    }, content.firstElementChild);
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

function scheduleLive(delay = 0) {
  clearTimeout(liveTimer);
  if (!document.hidden && !editing && !detail.open && !controller) {
    liveTimer = setTimeout(() => load(), delay);
  }
}

async function load(force = false) {
  if (!force && (controller || document.hidden || editing || detail.open)) return;
  clearTimeout(liveTimer);
  const seq = ++revision;
  let delay = 2500;
  controller?.abort();
  controller = new AbortController();
  try {
    const headers = {"X-Ax-CSRF": token};
    if (lastETag) {
      headers["If-None-Match"] = lastETag;
      if (!force) headers.Prefer = "wait=20";
    }
    const response = await fetch("/api/view?" + query.toString(), {headers, signal: controller.signal, cache: "no-store"});
    if (seq !== revision) return;
    if (response.headers.has("Preference-Applied") || (force && response.ok)) delay = 0;
    if (response.status === 304) return;
    if (!response.ok) {
      if (response.status === 400 && view) {
        byID("status").textContent = await failure(response);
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
    if (data.status) byID("status").textContent = data.status;
    render(data);
  } catch (error) {
    if (seq !== revision || error.name === "AbortError") return;
    byID("connection").textContent = "Disconnected";
    byID("connection").dataset.state = "error";
    byID("status").textContent = error.message;
    lastETag = "";
  } finally {
    if (seq === revision) {
      controller = null;
      content.setAttribute("aria-busy", "false");
      scheduleLive(delay);
    }
  }
}

const navToggle = byID("nav-toggle");
function showNavigation(open) {
  navToggle.setAttribute("aria-expanded", String(open));
  navToggle.replaceChildren(icon(open ? "close" : "menu"));
}
showNavigation(false);
navToggle.onclick = () => showNavigation(navToggle.getAttribute("aria-expanded") !== "true");
document.addEventListener("keydown", event => {
  if (event.key === "Escape" && navToggle.getAttribute("aria-expanded") === "true") {
    showNavigation(false);
    navToggle.focus();
  }
});
byID("refresh").append(icon("refresh"));
byID("filter-field").prepend(icon("search"));

const searchField = byID("filter");
const periodField = byID("range");
function searchUsage() {
  clearTimeout(filterTimer);
  dirtyFilter = false;
  navigate({filter: searchField.value.trim(), range: periodField.value, dimension: null, value: null});
}
searchField.oninput = event => {
  dirtyFilter = true;
  clearTimeout(filterTimer);
  if (!event.isComposing) filterTimer = setTimeout(searchUsage, searchField.value ? 150 : 0);
};
searchField.oncompositionend = searchUsage;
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
    query = route({dimension: null, value: null});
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

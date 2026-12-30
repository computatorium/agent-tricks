import {element, options} from "./dom.js";
import {icon} from "./icons.js";

const tabs = {agents: "Agents", team: "Plan team", overview: "Usage", accounts: "Accounts", settings: "Settings"};
const usageViews = {overview: "Summary", providers: "Providers", models: "Models", sessions: "Sessions", projects: "Projects"};
const accountViews = {accounts: "By provider", compare: "Compare", plans: "Limits"};
const periods = {today: "Today", "7d": "Last 7 days", "30d": "Last 30 days", all: "All time"};

export function tabFor(id) {
  if (Object.hasOwn(usageViews, id)) return "overview";
  if (Object.hasOwn(accountViews, id)) return "accounts";
  return id;
}

export function detailRoute(row, query) {
  const fromProvider = row?.dimension === "model" && query?.get("dimension") === "provider";
  return {dimension: row?.dimension, value: row?.value, model_provider: fromProvider ? query.get("value") : null};
}

export function screenRoute(id, drill) {
  return {
    screen: id === "compare" ? "accounts" : id, compare: id === "compare" ? "true" : null,
    sort: null, reverse: null, ...detailRoute(drill), sources: null,
  };
}

export function route(changes, base) {
  const next = new URLSearchParams(base);
  for (const [key, value] of Object.entries(changes)) {
    if (value == null || (value === "" && key !== "filter")) next.delete(key);
    else next.set(key, value);
  }
  return next;
}

export function routeURL(params) {
  return location.pathname + (params.size ? "?" + params.toString() : "");
}

function updateSelect(select, items, current) {
  const key = JSON.stringify(items);
  if (select.dataset.key !== key) {
    select.replaceChildren();
    for (const [value, label] of items) options(select, [value], current, () => label);
    select.dataset.key = key;
  }
  select.value = current;
}

export function accountChoices(scope, provider) {
  const names = new Map((scope?.providers || []).map(item => [item.value, item.label]));
  const accounts = (scope?.accounts || []).filter(item => !provider || item.provider === provider);
  const labels = accounts.map(a => !provider && names.has(a.provider) ? names.get(a.provider) + " · " + a.label : a.label);
  const seen = new Set(), duplicates = new Set();
  for (const label of labels) {
    if (seen.has(label)) duplicates.add(label);
    seen.add(label);
  }
  return accounts.map((a, i) => [a.value, duplicates.has(labels[i]) ? labels[i] + " · " + a.value : labels[i]]);
}

function selector(name, items, query) {
  const current = query.get(name) || "";
  if (current && !items.some(([id]) => id === current)) items.push([current, current]);
  updateSelect(document.getElementById(name), [["", "All " + name + "s"], ...items], current);
}

function bindLink(link, screen) {
  link.onclick = event => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    screen(link.dataset.screen);
  };
}

function subviews(views, current, query, screen) {
  const bar = document.getElementById("breakdown");
  if (!bar.querySelector('[data-screen="' + current + '"]')) {
    bar.replaceChildren(...Object.entries(views).map(([id, name]) => {
      const link = element("a", "", name);
      link.dataset.screen = id;
      bindLink(link, screen);
      return link;
    }));
  }
  for (const link of bar.children) {
    link.href = routeURL(route(screenRoute(link.dataset.screen), query));
    if (link.dataset.screen === current) link.setAttribute("aria-current", "page");
    else link.removeAttribute("aria-current");
  }
}

function showFilters(data, query, dirty, screen) {
  const tab = tabFor(data.screen);
  const views = tab === "overview" ? usageViews : accountViews;
  const compare = data.screen === "accounts" && query.get("compare") === "true";
  subviews(views, compare ? "compare" : data.screen, query, screen);
  const range = document.getElementById("range");
  const filter = document.getElementById("filter");
  if (!dirty) {
    updateSelect(range, data.ranges.map(id => [id, periods[id] || id]), data.range);
    if (document.activeElement !== filter) filter.value = data.scope?.search ?? query.get("filter") ?? "";
  }
  selector("provider", (data.scope?.providers || []).map(p => [p.value, p.label]), query);
  selector("account", accountChoices(data.scope, query.get("provider")), query);
  const description = document.getElementById("description");
  description.textContent = data.scope?.search ? data.description : "";
  if (filter.value && document.getElementById("filter-line").hidden) toggleSearch(true);
}

function toggleSearch(show) {
  const field = document.getElementById("filter-line");
  field.hidden = !show;
  const toggle = document.getElementById("search-toggle");
  toggle.setAttribute("aria-expanded", String(show));
  toggle.lastChild.textContent = show ? "Close search" : "Search";
}

export function navigation(screen) {
  const nav = document.getElementById("navigation");
  for (const [id, name] of Object.entries(tabs)) {
    const link = element("a", "", name);
    link.dataset.screen = id;
    nav.append(link);
  }
  const brand = document.querySelector(".brand");
  brand.dataset.screen = "agents";
  const links = [brand, ...nav.children];
  for (const link of links) bindLink(link, screen);
  document.getElementById("refresh").prepend(icon("refresh"));
  const toggle = document.getElementById("search-toggle");
  const filter = document.getElementById("filter");
  toggle.prepend(icon("search"));
  toggle.onclick = () => {
    const open = document.getElementById("filter-line").hidden;
    toggleSearch(open);
    if (open) filter.focus();
    else if (filter.value) {
      filter.value = "";
      filter.form.requestSubmit();
    }
  };
  filter.onkeydown = event => {
    if (event.key === "Escape" && !filter.value) {
      toggleSearch(false);
      toggle.focus();
    }
  };
  return (data, query, editing, dirty) => {
    const tab = tabFor(data.screen);
    for (const link of links) {
      const id = link.dataset.screen;
      link.href = routeURL(route(screenRoute(id), query));
      if (id === tab && link !== brand) link.setAttribute("aria-current", "page");
      else link.removeAttribute("aria-current");
    }
    const title = editing ? "Edit layout" : tabs[tab];
    document.getElementById("title").textContent = title;
    document.title = title + " · Agent Tricks";
    const filters = document.querySelector(".filters");
    filters.hidden = editing || !["overview", "accounts"].includes(tab);
    if (!filters.hidden) showFilters(data, query, dirty, screen);
  };
}

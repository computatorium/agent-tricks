import {button, element, heading} from "./dom.js";
import {definitionList, groupCredit, groupWindow, groupsView, listOf, usageTable} from "./views.js";
import {chart, chartSelection, restoreChartSelection} from "./chart.js";
import {format} from "./widgets.js";
import {icon} from "./icons.js";

function rowLink(item, label, open) {
  const control = button(label, () => open(item), "link");
  control.setAttribute("aria-haspopup", "dialog");
  control.dataset.focusKey = JSON.stringify([item.dimension, item.value]);
  return control;
}

function itemRow(item, open, session, duplicate = false) {
  const row = element("li", "work-row");
  const [label, state, a, b, detail, n, since] = item.cells;
  const project = session ? b : a;
  const host = session ? a : b;
  const title = session ? (project || host || label) : (label || "Untitled run");
  const identity = element("div", "work-name");
  identity.append(rowLink(item, title, open));
  const meta = session ? [host !== title && host, item.description, detail, duplicate && label] : [project, host];
  identity.append(element("span", "work-meta", meta.filter(Boolean).join(" · ")));
  const status = element("div", "work-state");
  status.dataset.state = state || "recent";
  const age = session ? (since || item.age) : n;
  status.append(element("span", "state-label", heading(state || "Recent")));
  if (age) status.append(element("span", "work-meta", age));
  const value = element("div", "work-value", session ? n : detail);
  if (session ? n : detail) value.append(element("span", "work-meta", session ? "API value" : "steps"));
  row.append(identity, status, value);
  return row;
}

function compactRows(group, open, session, previous) {
  const rows = group.table.rows;
  const id = session ? "sessions" : "runs";
  const seen = new Set(), duplicates = new Set();
  for (const {cells} of rows) {
    if (seen.has(cells[3])) duplicates.add(cells[3]);
    seen.add(cells[3]);
  }
  const show = row => itemRow(row, open, session, session && duplicates.has(row.cells[3]));
  const fragment = document.createDocumentFragment();
  const primary = session ? rows.slice(0, 6) : rows.filter(row => row.cells[1] !== "completed").slice(0, 5);
  const shown = new Set(primary);
  const other = rows.filter(row => !shown.has(row));
  if (primary.length) fragment.append(listOf(primary, "work-list", show));
  if (other.length) {
    const details = element("details", "work-more");
    details.dataset.list = id;
    details.open = previous?.querySelector('[data-list="' + id + '"]')?.open ?? false;
    const completed = !session && other.every(row => row.cells[1] === "completed");
    const text = completed ? "Completed runs" : "More " + id;
    const summary = element("summary", "", text + " (" + other.length + ")");
    summary.dataset.focusKey = "more-" + id;
    details.append(summary, listOf(other, "work-list", show));
    fragment.append(details);
  }
  return fragment;
}

function workList(group, open, screen, session, table, previous) {
  const section = element("section");
  const header = element("header", "page-header");
  header.append(element("h2", "", session ? "Sessions" : "Runs"));
  if (session) header.append(button("History", () => screen("sessions"), "link"));
  else header.append(button("Plan a team", () => screen("team")));
  section.append(header);
  if (group.table) {
    if (table) section.append(usageTable(group.table, open, group.title, null, group.title));
    else section.append(compactRows(group, open, session, previous));
  } else if (group.empty) {
    const message = element("p", "empty", group.empty + ".");
    if (session && group.command) message.append(" Enable live status with ", element("code", "", group.command), ".");
    section.append(message);
  }
  return section;
}

function activityChart(data, previous) {
  const section = element("section", "pulse");
  const title = element("h2", "", "Token activity");
  title.prepend(icon("activity"));
  const summary = element("p", "pulse-summary");
  const rate = data.metrics.find(item => item.unit === "tokens/min");
  const burn = data.metrics.find(item => item.unit === "usd/hour");
  if (rate) summary.append(element("strong", "accent", format(Math.round(rate.value), "")), " tokens/min");
  if (burn?.value > 0) summary.append(" · " + format(burn.value, burn.unit) + " API value");
  title.append(element("span", "hint", " · Last hour"));
  section.append(title, summary, chart(data, "wide", "pulse", format));
  if (previous) restoreChartSelection(section, chartSelection(previous));
  return section;
}

export function agentsView(data, open, screen, table, previous) {
  const view = element("div", "agents");
  const [now, sessions, runs, awake] = data.groups;
  if (!sessions) return groupsView([now], open);
  view.append(definitionList(now.metrics, "group-metrics"));
  if (now.notes) view.append(groupsView([{notes: now.notes}], open));
  view.append(workList(sessions, open, screen, true, table, previous),
    workList(runs, open, screen, false, table, previous));
  if (data.pulse) view.append(activityChart(data.pulse, previous));
  if (awake) {
    const details = element("details", "awake");
    details.open = previous?.querySelector(".awake")?.open ?? Boolean(awake.notes);
    const summary = element("summary", "", awake.title);
    const state = awake.facts?.[0]?.value;
    if (state) summary.append(element("span", "hint", " · " + state));
    summary.dataset.focusKey = "keep-awake";
    details.append(summary, groupsView([{...awake, title: "", facts: awake.facts?.slice(1)}], open));
    view.append(details);
  }
  return view;
}

function accountRow(item, open) {
  const row = element("section", "account-row");
  const header = element("header", "page-header");
  const title = element("h3");
  title.append(item.dimension ? rowLink(item, item.title, open) : item.title);
  header.append(title);
  if (item.metrics) header.append(element("span", "account-total",
    item.metrics.map(metric => metric.value + (metric.label === "Tokens" ? " tokens" : " API value")).join(" · ")));
  row.append(header);
  const meta = element("p", "account-meta");
  for (const {label, value} of item.facts || []) {
    if (label === "Used by") {
      const current = element("span", "current", " · " + heading(value));
      title.append(current);
    } else if (label !== "Reading" || !item.windows?.length) {
      const info = element("span", "", value);
      info.title = label;
      meta.append(info);
    }
  }
  if (meta.childElementCount) row.append(meta);
  for (const note of item.notes || []) row.append(element("p", "notice", note.text));
  if (item.windows) row.append(listOf(item.windows, "group-windows", w => groupWindow({...w, facts: []})));
  if (item.credits) row.append(listOf(item.credits, "group-credits", groupCredit));
  return row;
}

export function accountsView(data, open, screen) {
  const view = element("div", "account-groups");
  if (!data.groups?.length) {
    if (data.scope?.search) view.append(element("p", "empty", "No accounts match this filter."));
    else {
      const text = element("p", "empty", "No accounts found. Check configured logins with ");
      text.append(element("code", "", "ax account status"), ".");
      view.append(text);
    }
    view.append(button("View providers", () => screen("providers"), "link"));
  }
  for (const provider of data.groups || []) {
    const section = element("section", "account-group");
    const header = element("header", "page-header");
    const title = element("h2", "", provider.title);
    if (provider.groups?.length) title.append(element("span", "count", " (" + provider.groups.length + ")"));
    header.append(title);
    if (provider.dimension) header.append(rowLink(provider, "Details", open));
    section.append(header);
    for (const item of provider.groups || []) section.append(accountRow(item, open));
    if (provider.metrics) section.append(accountRow({title: "Unassigned usage", metrics: provider.metrics}, open));
    view.append(section);
  }
  return view;
}

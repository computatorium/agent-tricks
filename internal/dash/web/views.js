import {button, copyButton, element, heading} from "./dom.js";
import {icon} from "./icons.js";
export {settingsView} from "./settings.js";

function detailButton(label, target, open, className) {
  const control = button(label, () => open(target), className);
  control.append(icon("chevron"));
  control.setAttribute("aria-haspopup", "dialog");
  control.dataset.focusKey = JSON.stringify([target.dimension, target.value]);
  return control;
}

const tableOrders = new Map();
const collator = new Intl.Collator(undefined, {numeric: true, sensitivity: "base"});

export function orderedRows(rows, index, descending, numeric) {
  if (index < 0) return rows;
  const value = row => numeric ? row.numbers?.[index] : row.cells[index] || undefined;
  return [...rows].sort((a, b) => {
    const left = value(a), right = value(b);
    if (left == null || right == null) return Number(left == null) - Number(right == null);
    const order = numeric ? left - right : collator.compare(left, right);
    return descending ? -order : order;
  });
}

function tableHeading(column, scope, sort) {
  const cell = element("th", column.right ? "numeric" : "");
  cell.scope = "col";
  const label = heading(column.title);
  const control = button(label, sort, "sort-control");
  control.dataset.focusKey = JSON.stringify(["sort", scope, column.title]);
  const indicator = element("span", "sort-indicator");
  indicator.setAttribute("aria-hidden", "true");
  control.append(indicator);
  cell.append(control);
  return {cell, control, indicator, label};
}

export function routeOrder(columns, numeric, query) {
  const parameter = query.get("sort");
  if (!/^\d+$/.test(parameter || "")) return null;
  const index = Number(parameter);
  if (!columns[index]) return null;
  return {column: columns[index].title, descending: numeric[index] !== (query.get("reverse") === "true")};
}

function sortableBody(grid, table, scope, openDetail, query, onSort) {
  const header = grid.createTHead().insertRow();
  const body = grid.createTBody();
  const numeric = table.columns.map((column, index) =>
    column.right || table.rows.some(row => Number.isFinite(row.numbers?.[index])));
  let order = query ? routeOrder(table.columns, numeric, query) : tableOrders.get(scope);
  const headers = table.columns.map((column, index) => tableHeading(column, scope, () => {
    const descending = order?.column === column.title ? !order.descending : numeric[index];
    order = {column: column.title, descending};
    if (!query) {
      tableOrders.delete(scope);
      if (tableOrders.size >= 128) tableOrders.delete(tableOrders.keys().next().value);
      tableOrders.set(scope, order);
    }
    draw();
    onSort?.(index, numeric[index] !== descending);
  }));
  header.append(...headers.map(item => item.cell));
  const elements = new Map(table.rows.map(row => [row, tableRow(row, table.columns, openDetail)]));
  function draw() {
    const index = table.columns.findIndex(column => column.title === order?.column);
    const descending = Boolean(order?.descending);
    headers.forEach(({cell, control, indicator, label}, i) => {
      if (i === index) cell.setAttribute("aria-sort", descending ? "descending" : "ascending");
      else cell.removeAttribute("aria-sort");
      const symbol = i === index ? (descending ? "down" : "up") : "chevron-down";
      if (indicator.dataset.icon !== symbol) {
        indicator.dataset.icon = symbol;
        indicator.replaceChildren(icon(symbol));
      }
      const next = (i === index ? !descending : numeric[i]) ? "descending" : "ascending";
      control.title = control.ariaLabel = "Sort by " + label + ", " + next;
    });
    const rows = orderedRows(table.rows, index, descending, numeric[index]);
    const fragment = document.createDocumentFragment();
    for (const row of rows) fragment.append(elements.get(row));
    body.replaceChildren(fragment);
  }
  draw();
}

function tableRow(row, columns, openDetail) {
  const tr = element("tr");
  columns.forEach((column, index) => {
    const cell = element(index === 0 ? "th" : "td", column.right ? "numeric" : "");
    const text = row.cells[index];
    if (index === 0) cell.scope = "row";
    if (index === 0 && row.dimension) cell.append(detailButton(text, row, openDetail, "row-link"));
    else cell.textContent = text ?? "";
    if (index === 0 && row.description) cell.append(element("span", "row-description", row.description));
    if (index === 0 && row.status) cell.append(element("span", "cell-status", row.status));
    tr.append(cell);
  });
  return tr;
}

export function usageTable(table, openDetail, scope, query, name, onSort) {
  if (!table.rows?.length) {
    const filtered = query?.get("filter");
    const messages = {
      providers: "No provider activity for this period.",
      accounts: "No account activity or configured accounts for this period.",
      models: "No model usage for this period.",
      projects: "No project activity for this period.",
      sessions: "No sessions for this period.",
    };
    return element("p", "empty", table.empty || (filtered ? "No records match this filter." : messages[name?.toLowerCase()] || "No records to show."));
  }
  const wrap = element("div", "table-wrap");
  const title = table.title || name || "Usage records";
  wrap.dataset.tableScope = scope;
  wrap.setAttribute("role", "region");
  wrap.setAttribute("aria-label", title);
  wrap.tabIndex = 0;
  const grid = element("table", "data-table");
  grid.append(element("caption", "sr-only", title));
  sortableBody(grid, table, scope, openDetail, query, onSort);
  wrap.append(grid);
  return wrap;
}

function linkedText(value, href) {
  if (href) {
    try {
      const url = new URL(href);
      if (["http:", "https:"].includes(url.protocol) && !url.username && !url.password) {
        const link = element("a", "", value);
        link.href = url.href;
        link.target = "_blank";
        link.rel = "noopener noreferrer";
        return link;
      }
    } catch { /* A malformed source is still readable. */ }
  }
  return document.createTextNode(value);
}

export function definitionList(values, className) {
  const list = element("dl", className);
  for (const {label, value, tone, href} of values) {
    const pair = element("div");
    const data = element("dd");
    data.append(linkedText(value, href));
    if (tone) data.dataset.tone = tone;
    pair.append(element("dt", "", label), data);
    list.append(pair);
  }
  return list;
}

function friendlyDate(timestamp) {
  const date = new Date(timestamp);
  return Number.isNaN(date.valueOf()) ? timestamp : date.toLocaleString(undefined, {dateStyle: "medium", timeStyle: "short"});
}

function timestampNode(timestamp, label) {
  const node = element("time", "", label || friendlyDate(timestamp));
  node.dateTime = timestamp;
  node.title = friendlyDate(timestamp);
  return node;
}

export function groupWindow(window) {
  const item = element("li", "group-window");
  const label = window.label || window.span;
  const labelRow = element("div", "window-heading");
  labelRow.append(element("strong", "", heading(label || "Limit window")));
  if (window.span && window.span !== label && !["5-hour", "weekly"].includes(label)) labelRow.append(element("span", "window-span", window.span));
  if (Number.isFinite(window.used)) {
    labelRow.append(element("span", "", new Intl.NumberFormat(undefined, {style: "percent", maximumFractionDigits: 1}).format(window.used) + " used"));
    const meter = element("meter");
    meter.min = 0;
    meter.max = 100;
    meter.value = window.used * 100;
    meter.setAttribute("aria-label", label ? label + " used" : "Limit used");
    if (window.tone) item.dataset.tone = window.tone;
    item.append(labelRow, meter);
  } else item.append(labelRow);
  if (window.reset_at || window.resets_in) {
    const reset = element("p", "window-reset");
    reset.append(window.reset_at ? timestampNode(window.reset_at, window.resets_in) : document.createTextNode(window.resets_in));
    item.append(reset);
  }
  if (window.facts?.length) item.append(definitionList(window.facts, "group-facts"));
  return item;
}

export function groupCredit(credit) {
  const item = element("li");
  item.append(element("span", "", credit.label || credit.kind), element("strong", "", credit.value));
  if (credit.expiry) item.append(element("span", "credit-expiry", credit.expiry));
  return item;
}

function groupNote(note) {
  const item = element("li");
  if (note.tone) item.dataset.tone = note.tone;
  item.append(linkedText(note.text, note.href));
  return item;
}

export function listOf(values, className, create) {
  const list = element("ul", className);
  list.append(...values.map(create));
  return list;
}

function groupPanel(group, open, level, path) {
  const section = element(group.collapsed ? "details" : group.title ? "section" : "div", "view-group");
  if (group.collapsed) section.append(element("summary", "", group.title));
  else if (group.title) section.append(element("h" + Math.min(level, 6), "", group.title));
  if (group.description) section.append(element("p", "group-description", group.description));
  if (group.metrics?.length) section.append(definitionList(group.metrics, "group-metrics"));
  if (group.facts?.length) section.append(definitionList(group.facts, "group-facts"));
  if (group.windows?.length) section.append(listOf(group.windows, "group-windows", groupWindow));
  if (group.credits?.length) section.append(listOf(group.credits, "group-credits", groupCredit));
  if (group.table) section.append(usageTable(group.table, open, JSON.stringify(path), null, group.title));
  if (group.groups?.length) section.append(groupsView(group.groups, open, level + 1, path));
  if (group.notes?.length) section.append(listOf(group.notes, "group-notes", groupNote));
  if (group.empty) section.append(element("p", "empty", group.empty));
  if (group.command) {
    const command = element("p", "group-command");
    const text = element("code", "", group.command);
    command.append(text, copyButton(text));
    section.append(command);
  }
  if (group.dimension) section.append(detailButton(group.action || "View details", group, open, "group-details"));
  return section;
}

export function groupsView(groups, open, level = 2, path = []) {
  const view = element("div", "view-groups");
  const occurrences = new Map();
  for (const group of groups || []) {
    const id = JSON.stringify([group.title, group.dimension, group.value]);
    const ordinal = occurrences.get(id) || 0;
    occurrences.set(id, ordinal + 1);
    view.append(groupPanel(group, open, level, [...path, id, ordinal]));
  }
  return view;
}

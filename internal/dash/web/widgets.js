import {chart, chartSelection, restoreChartSelection} from "./chart.js";
import {instant, quotaRow} from "./widget-quota.js";
import {icon} from "./icons.js";
import {button, element} from "./dom.js";
import {updateTips} from "./tips.js";

const number = new Intl.NumberFormat(undefined, {maximumFractionDigits: 1});
const currency = digits => new Intl.NumberFormat(undefined, {
  style: "currency", currency: "USD", minimumFractionDigits: digits, maximumFractionDigits: digits,
});
const dollars = currency(0), cents = currency(2), mills = currency(3);

export function format(value, unit) {
  if (value == null || !Number.isFinite(value)) return "—";
  if (unit === "usd" || unit === "usd/hour") {
    const precision = value >= 1000 ? dollars : value >= 0.995 || value === 0 ? cents : mills;
    const amount = value > 0 && value < 0.01 ? "<" + cents.format(0.01) : precision.format(value);
    return amount + (unit === "usd/hour" ? "/h" : "");
  }
  const suffix = {percent: "%", "tokens/min": "/min", count: "", tokens: ""};
  return number.format(value) + (suffix[unit] ?? (unit ? " " + unit : ""));
}

function metricList(values) {
  const metrics = element("dl", "metrics");
  for (const metric of values) {
    const pair = element("div", "metric");
    pair.dataset.metric = metric.label.toLowerCase();
    pair.append(element("dt", "metric-label", metric.label), element("dd", "metric-value", format(metric.value, metric.unit)));
    metrics.append(pair);
  }
  return metrics;
}

function shareMeter(row, maximum, title) {
  const meter = element("meter", "share-meter");
  meter.min = 0;
  meter.max = maximum;
  meter.value = row.value;
  meter.setAttribute("aria-label", row.label + " " + title);
  return meter;
}

// A card links to the screen containing the underlying records.
const screens = {
  activity: "agents", inventory: "agents", surfaces: "agents",
  spend: "accounts", billing: "accounts", accounts: "accounts", credits: "accounts",
  models: "models", cache: "models", context: "models", reasoning: "models", unitcost: "models", coverage: "models",
  providers: "providers", projects: "projects", sessions: "sessions", delegation: "sessions", intensity: "sessions",
  usage: "models", trend: "sessions", pulse: "sessions", velocity: "sessions",
  limits: "plans", budgets: "plans", outlook: "plans", runway: "plans", resets: "plans", history: "plans",
};
const detailScreens = {model: "models", provider: "providers", project: "projects", session: "sessions", account: "accounts", work: "agents", run: "agents"};

function budgetRow(row) {
  const li = element("li", "budget-item");
  const budget = row.budget;
  const title = element("div", "quota-heading");
  title.append(element("strong", "row-label", row.label), element("span", "row-value", format(row.value, "percent")));
  li.append(title, element("p", "row-detail", format(budget.spent, "usd") + " of " + format(budget.limit, "usd")),
    shareMeter(row, 100, "budget used"));
  if (budget.forecast || budget.end) {
    const info = element("details", "quota-meta");
    info.dataset.disclosure = "budget-" + row.label;
    info.append(element("summary", "", "Period details"));
    if (budget.forecast) info.append(element("p", "", "Projected spend " + format(budget.forecast, "usd")));
    if (budget.end) { const end = element("p", "", "Period ends "); end.append(instant(budget.end)); info.append(end); }
    li.append(info);
  }
  return li;
}

function rowList(rows, spec, goScreen) {
  if (rows.every(row => row.budget)) {
    const list = element("ul", "widget-rows quota-list");
    rows.forEach(row => list.append(budgetRow(row)));
    return list;
  }
  if (rows.every(row => row.quota)) {
    const list = element("ul", "widget-rows quota-list");
    rows.forEach(row => list.append(quotaRow(row.quota, spec.id)));
    return list;
  }
  const total = spec.id === "usage" ? rows.reduce((sum, row) => sum + row.value, 0) : 0;
  const ranked = ["models","providers","projects","context","reasoning","delegation","intensity","surfaces","unitcost"].includes(spec.id);
  const peak = ranked ? Math.max(...rows.map(row => row.value ?? 0)) : 0;
  const list = element(ranked ? "ol" : "ul", "widget-rows" + (ranked ? " ranked" : ""));
  for (const row of rows) {
    const li = element("li", "widget-row");
    const text = element("div", "row-copy");
    const target = row.target;
    if (goScreen && target && detailScreens[target.dimension]) {
      const open = button(row.label, () => goScreen(detailScreens[target.dimension], target), "row-open");
      open.dataset.focusKey = JSON.stringify([spec.id, target.dimension, target.value]);
      text.append(open);
    } else text.append(element("strong", "row-label", row.label));
    if (row.work) {
      const description = row.work.task || row.work.project;
      if (description) text.append(element("small", "row-detail", description));
      const status = element("span", "work-state", row.work.state);
      status.dataset.state = row.work.state;
      if (row.work.since) {
        const when = instant(row.work.since);
        status.title = "Since " + when.title;
      }
      li.append(text, status);
      list.append(li);
      continue;
    }
    if (row.detail) text.append(element("small", "row-detail", row.detail));
    if (row.unit === "percent" && row.value >= 0 && row.value <= 100) text.append(shareMeter(row, 100, "percent"));
    else if (peak > 0 && row.unit) text.append(shareMeter(row, peak, "relative to highest shown value"));
    li.append(text);
    if (row.unit) li.append(element("span", "row-value", format(row.value, row.unit)));
    if (total > 0) li.append(shareMeter(row, total, "share of token breakdown"));
    list.append(li);
  }
  return list;
}

export function widgetBody(item, goScreen) {
  const {spec, data, placement} = item;
  const body = element("div", "widget-body");
  if (data.metrics?.length) body.append(metricList(data.metrics));
  if (data.series?.length) body.append(chart(data, placement.size, spec.id, format));
  if (data.rows?.length) {
    const rows = rowList(data.rows, spec, goScreen);
    const shown = spec.id === "usage" ? 4 : data.rows[0]?.quota ? 2 :
      ({compact: 2, standard: 4, wide: 6}[placement.size] ?? data.rows.length);
    if (data.rows.length > shown) {
      const more = element("details", "more-rows");
      more.dataset.disclosure = "rows";
      const rest = element(rows.localName, rows.className);
      if (rest.localName === "ol") rest.start = shown + 1;
      while (rows.children.length > shown) rest.append(rows.children[shown]);
      more.append(element("summary", "", rest.children.length + (rest.children.length === 1 ? " more row" : " more rows")), rest);
      body.append(rows, more);
    } else body.append(rows);
  }
  if (data.empty) body.append(element("p", "empty", data.empty));
  return body;
}

export function widget(item, goScreen) {
  const card = element("article", "widget");
  card.dataset.size = item.placement.size;
  card.dataset.widget = item.spec.id;
  card.dataset.kind = item.data.series?.length ? "chart" : item.data.rows?.length ? "list" : "metrics";
  const title = element("header", "widget-header");
  const heading = element("h2", "", item.spec.title);
  heading.prepend(icon(item.spec.id));
  if (["providers", "models", "projects", "trend"].includes(item.spec.id)) {
    heading.append(element("span", "hint", "· API value"));
  }
  title.append(heading);
  const destination = screens[item.spec.id];
  if (destination && goScreen) {
    const open = button("", () => goScreen(destination), "widget-open");
    open.append(icon("later"));
    open.title = "View " + destination;
    open.setAttribute("aria-label", item.spec.title + ": view " + destination);
    open.dataset.focusKey = "widget-" + item.spec.id;
    title.append(open);
  }
  card.append(title, widgetBody(item, goScreen));
  return card;
}

export function overview(view, hideTip, goScreen, previous) {
  const result = previous?.className === "overview" ? previous : element("div", "overview");
  const grid = result.querySelector(".widget-grid") || element("section", "widget-grid");
  grid.setAttribute("aria-label", "Dashboard widgets");
  const old = new Map(Array.from(grid.children, card => [card.dataset.widget, card]));
  (view.widgets || []).forEach((item, index) => {
    const id = item.spec.id;
    const key = JSON.stringify(item);
    let card = old.get(id);
    if (card?.renderKey !== key) {
      const replacement = widget(item, goScreen);
      replacement.renderKey = key;
      const expanded = new Set(Array.from(card?.querySelectorAll("details[open]") || [], node => node.dataset.disclosure));
      for (const details of replacement.querySelectorAll("details")) details.open = expanded.has(details.dataset.disclosure);
      const active = card?.contains(document.activeElement) && document.activeElement;
      const focusedKey = active?.dataset?.focusKey;
      const disclosure = active?.closest?.("details")?.dataset.disclosure;
      const selection = chartSelection(card);
      card?.replaceWith(replacement);
      if (focusedKey) {
        Array.from(replacement.querySelectorAll("[data-focus-key]")).find(control => control.dataset.focusKey === focusedKey)?.focus({preventScroll: true});
      } else if (disclosure) {
        const details = Array.from(replacement.querySelectorAll("details")).find(node => node.dataset.disclosure === disclosure);
        details?.querySelector(active.localName === "input" ? "input" : "summary")?.focus({preventScroll: true});
      }
      restoreChartSelection(replacement, selection);
      card = replacement;
    }
    if (grid.children[index] !== card) grid.insertBefore(card, grid.children[index] || null);
    old.delete(id);
  });
  old.forEach(card => card.remove());
  if (!grid.children.length) grid.append(element("p", "empty", view.adaptive ?
    "No usage matches this period and filter." : "Use Edit layout to show widgets."));
  if (!grid.parentNode) result.append(grid);
  updateTips(result, view.tips || [], hideTip, goScreen);
  return result;
}

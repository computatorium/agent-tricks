import {element, heading} from "./dom.js";

const dateFormat = new Intl.DateTimeFormat(undefined, {month: "short", day: "numeric", hour: "numeric", minute: "2-digit"});

export function instant(value) {
  const date = new Date(value);
  const label = element("time", "", dateFormat.format(date));
  label.dateTime = date.toISOString();
  label.title = date.toLocaleString();
  return label;
}

function fact(list, term, value) {
  const pair = element("div");
  const definition = element("dd");
  definition.append(value);
  pair.append(element("dt", "", term), definition);
  list.append(pair);
}

export function quotaRow(q, mode) {
  const li = element("li", "quota-item");
  const header = element("div", "quota-heading");
  const name = element("div", "row-copy");
  name.append(element("strong", "row-label", q.window), element("small", "row-detail", q.account));
  header.append(name);
  if (q.reading === "stale") name.append(element("small", "quota-state", "Stale reading"));
  if (q.pending) header.append(element("span", "quota-state", "Awaiting reading"));
  else {
    const percentage = new Intl.NumberFormat(undefined, {style: "percent", maximumFractionDigits: 1}).format(q.used);
    header.append(element("span", "row-value", percentage + " used"));
  }
  li.append(header);
  if (!q.pending) {
    const meter = element("meter", "share-meter quota-meter");
    meter.min = 0; meter.max = 1; meter.value = q.used;
    meter.setAttribute("aria-label", q.window + " usage");
    li.append(meter);
  }
  const facts = element("dl", "quota-facts");
  if (q.pending) fact(facts, "Gifted reset", instant(q.pending));
  if (mode === "runway" && !q.pending) {
    if (q.used >= 1) fact(facts, "Status", "Limit reached");
    else if (q.forecast) {
      const f = q.forecast;
      fact(facts, "Expected exhaustion", f.exhausts_at ? instant(f.exhausts_at) : "No exhaustion before reset");
      fact(facts, "Projected at reset", Math.round(f.projected_used * 100) + "%");
    }
  }
  if (q.reset) fact(facts, "Scheduled reset", instant(q.reset));
  li.append(facts);
  const details = element("details", "quota-meta");
  details.dataset.disclosure = JSON.stringify([q.account, q.window]);
  const evidence = element("dl", "quota-facts");
  if (q.reading) fact(evidence, "Reading", heading(q.reading));
  if (q.observed) fact(evidence, "Observed", instant(q.observed));
  if (q.last_gift && !q.pending) fact(evidence, "Last gifted reset", instant(q.last_gift));
  if (q.forecast && !q.pending) {
    fact(evidence, "Forecast confidence", heading(q.forecast.confidence));
    fact(evidence, "Observation intervals", String(q.forecast.samples));
  }
  if (evidence.children.length) {
    details.append(element("summary", "", "Reading details"), evidence);
    li.append(details);
  }
  return li;
}

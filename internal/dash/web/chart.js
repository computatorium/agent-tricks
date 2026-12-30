import {element} from "./dom.js";

const width = 640, height = 100;
const top = 8, baseline = 91;
const sampleTime = new Intl.DateTimeFormat(undefined, {month: "short", day: "numeric", hour: "2-digit", minute: "2-digit"});
const selections = new WeakMap();

function svgNode(tag, attributes) {
  const node = document.createElementNS("http://www.w3.org/2000/svg", tag);
  for (const [key, value] of Object.entries(attributes)) node.setAttribute(key, value);
  return node;
}

function chartMarks(series, peak, bars) {
  const y = value => baseline - (baseline - top) * value / (peak || 1);
  if (!bars) {
    return series.map((value, index) => ({
      index, x: series.length === 1 ? width / 2 : width * index / (series.length - 1), y: y(value),
    }));
  }
  // Each narrow-chart bar represents the peak of its group of source samples.
  const count = Math.min(32, series.length);
  return Array.from({length: count}, (_, slot) => {
    const start = Math.floor(slot * series.length / count);
    const end = Math.floor((slot + 1) * series.length / count);
    let index = start;
    for (let i = start + 1; i < end; i++) {
      if (series[i] > series[index]) index = i;
    }
    return {index, x: (slot + .5) * width / count, y: y(series[index])};
  });
}

function drawSeries(svg, marks, bars) {
  if (bars) {
    const half = .4 * width / marks.length;
    const path = marks.map(({x, y}) => `M${x - half},${baseline}V${y}h${half * 2}V${baseline}z`).join("");
    svg.append(svgNode("path", {d: path, class: "chart-bars"}));
    return;
  }
  const points = marks.length === 1
    ? `0,${marks[0].y} ${width},${marks[0].y}`
    : marks.map(({x, y}) => x.toFixed(2) + "," + y.toFixed(2)).join(" ");
  svg.append(svgNode("polygon", {points: `0,${baseline} ${points} ${width},${baseline}`, class: "chart-fill"}),
    svgNode("polyline", {points, class: "chart-line", fill: "none", "vector-effect": "non-scaling-stroke"}));
}

function bindPointers(plot, selectAt, hide) {
  let pending, frame = 0, touch;
  function cancelFrame() {
    if (frame) cancelAnimationFrame(frame);
    frame = 0;
  }
  plot.onpointermove = event => {
    if (!event.isPrimary || (event.pointerType === "touch" && touch !== event.pointerId)) return;
    pending = event;
    if (frame) return;
    frame = requestAnimationFrame(() => {
      frame = 0;
      selectAt(pending, pending.pointerType === "touch" ? "touch" : "hover");
    });
  };
  plot.onpointerdown = event => {
    if (!event.isPrimary || event.button !== 0) return;
    cancelFrame();
    if (event.pointerType === "touch") touch = event.pointerId;
    selectAt(event, event.pointerType === "touch" ? "touch" : "hover");
  };
  plot.onpointerup = event => {
    if (touch !== event.pointerId) return;
    cancelFrame();
    touch = null;
    selectAt(event, "touch");
    plot.focus({preventScroll: true});
  };
  plot.onpointerleave = event => {
    if (event.pointerType === "touch") return;
    cancelFrame();
    hide("hover");
  };
  plot.onpointercancel = event => {
    if (touch !== event.pointerId) return;
    cancelFrame();
    touch = null;
    hide("touch");
  };
}

function chartControl(plot, marks, bars, data, readValue, cursor) {
  const marker = element("span", "chart-marker");
  const tooltip = element("div", "chart-tooltip");
  const time = element("span", "chart-time");
  const value = element("strong", "chart-value");
  for (const node of [marker, tooltip]) {
    node.hidden = true;
    node.setAttribute("aria-hidden", "true");
  }
  tooltip.append(time, value);
  plot.append(marker, tooltip);
  let index = marks.length - 1, mode = "", pointer, rendered = -1;

  function show(next, source, position) {
    index = next;
    mode = source;
    pointer = position;
    if (rendered !== index) {
      rendered = index;
      const mark = marks[index];
      const instant = (data.first_bucket || 0) + mark.index * data.bucket_ms;
      time.textContent = data.bucket_ms > 0 && Number.isFinite(instant) ? sampleTime.format(instant) : "Sample " + (mark.index + 1);
      value.textContent = readValue(data.series[mark.index]);
      plot.setAttribute("aria-valuenow", index + 1);
      plot.setAttribute("aria-valuetext", time.textContent + ", " + value.textContent);
      plot.style.setProperty("--sample-x", mark.x / width * 100 + "%");
      plot.style.setProperty("--sample-y", mark.y / height * 100 + "%");
      tooltip.dataset.side = mark.x <= width / 2 ? "right" : "left";
      cursor.setAttribute("x1", mark.x);
      cursor.setAttribute("x2", mark.x);
    }
    if (!mode || !tooltip.hidden) return;
    marker.hidden = tooltip.hidden = false;
    cursor.setAttribute("visibility", "visible");
  }

  function hide(source = mode) {
    if (source !== mode) return;
    mode = "";
    pointer = null;
    marker.hidden = tooltip.hidden = true;
    cursor.setAttribute("visibility", "hidden");
  }

  function selectAt({clientX, clientY}, source, inside = false) {
    const rect = plot.getBoundingClientRect();
    if (!rect.width || (inside && (clientX < rect.left || clientX > rect.right ||
      clientY < rect.top || clientY > rect.bottom))) return;
    const fraction = (clientX - rect.left) / rect.width;
    const next = bars ? Math.floor(fraction * marks.length) : Math.round(fraction * (marks.length - 1));
    show(Math.max(0, Math.min(marks.length - 1, next)), source, {clientX, clientY});
  }

  function key(event) {
    const offset = {ArrowLeft: -1, ArrowRight: 1, ArrowDown: -1, ArrowUp: 1}[event.key];
    let next;
    if (offset) next = Math.max(0, Math.min(marks.length - 1, index + offset));
    else if (event.key === "Home") next = 0;
    else if (event.key === "End") next = marks.length - 1;
    else if (event.key === "Escape" && mode) {
      hide();
      event.stopPropagation();
    } else return;
    event.preventDefault();
    if (next !== undefined) show(next, "keyboard");
  }

  plot.onfocus = () => { if (!mode) show(index, "keyboard"); };
  plot.onblur = () => { if (mode !== "hover") hide(); };
  plot.onkeydown = key;
  bindPointers(plot, selectAt, hide);
  show(index, "");
  return {
    selection: () => ({
      source: mode, pointer, index: marks[index].index,
      time: data.bucket_ms ? (data.first_bucket || 0) + marks[index].index * data.bucket_ms : null,
    }),
    restore(selection) {
      hide();
      if (selection.source === "hover") {
        selectAt(selection.pointer, "hover", true);
        return;
      }
      const wanted = selection.time != null && data.bucket_ms
        ? (selection.time - (data.first_bucket || 0)) / data.bucket_ms : selection.index;
      const sample = Math.max(0, Math.min(data.series.length - 1, Math.round(wanted)));
      const slot = bars ? Math.ceil((sample + 1) * marks.length / data.series.length) - 1 : sample;
      show(slot, selection.source);
    },
  };
}

export function chartSelection(card) {
  const plot = card?.querySelector(".chart-plot");
  const selection = selections.get(plot)?.selection();
  if (selection?.source || plot === document.activeElement) return selection;
}

export function restoreChartSelection(card, selection) {
  if (selection) selections.get(card.querySelector(".chart-plot"))?.restore(selection);
}

export function chart(data, size, id, format) {
  const series = data.series;
  const figure = element("figure", "trend-chart");
  const peak = series.reduce((value, sample) => Math.max(value, sample), 0);
  const label = data.series_label || "Usage trend";
  const readValue = value => format(value, data.series_unit) + (data.series_unit === "tokens" ? " tokens" : "");
  const bars = size === "compact" || size === "tall";
  const marks = chartMarks(series, peak, bars);
  const plot = element("div", "chart-plot");
  plot.dataset.focusKey = "chart-" + id;
  plot.tabIndex = 0;
  plot.setAttribute("role", "slider");
  plot.setAttribute("aria-label", label + " samples");
  plot.setAttribute("aria-valuemin", "1");
  plot.setAttribute("aria-valuemax", marks.length);
  const svg = svgNode("svg", {viewBox: `0 0 ${width} ${height}`, preserveAspectRatio: "none", "aria-hidden": "true"});
  drawSeries(svg, marks, bars);
  const cursor = svgNode("line", {y1: 4, y2: 92, class: "chart-cursor", visibility: "hidden"});
  svg.append(cursor);
  plot.append(svg);
  if (!bars) {
    const end = element("span", "chart-end");
    const last = marks.at(-1);
    end.style.setProperty("left", last.x * 100 / width + "%");
    end.style.setProperty("top", last.y * 100 / height + "%");
    plot.append(end);
  }
  const axis = element("div", "chart-axis");
  axis.append(element("span", "", data.series_start || "Oldest"), element("span", "", data.series_end || "Latest"));
  figure.append(plot, axis, element("figcaption", "", label + " · 0 to " + readValue(peak)));
  selections.set(plot, chartControl(plot, marks, bars, data, readValue, cursor));
  return figure;
}

import assert from "node:assert/strict";
import test from "node:test";
import {chart, chartSelection, restoreChartSelection} from "../web/chart.js";

function chartDocument(t) {
  function node(tag) {
    return {
      tag, dataset: {}, children: [], attrs: {}, style: {setProperty() {}},
      append(...children) { this.children.push(...children); },
      setAttribute(name, value) { this.attrs[name] = String(value); },
      getBoundingClientRect() { return {left: 0, right: 320, top: 0, bottom: 100, width: 320}; },
      focus() { document.activeElement = this; this.onfocus?.(); },
      querySelector(selector) {
        return this.children.find(child => child.className === selector.slice(1));
      },
    };
  }
  const savedDocument = globalThis.document;
  globalThis.document = {createElement: node, createElementNS: (_, tag) => node(tag)};
  t.after(() => { globalThis.document = savedDocument; });
}

const options = {series_unit: "tokens", first_bucket: Date.UTC(2026, 0, 1), bucket_ms: 60000};
const key = key => ({key, preventDefault() {}, stopPropagation() {}});
const pointer = (clientX, pointerType = "mouse") => ({
  isPrimary: true, button: 0, pointerId: 1, pointerType, clientX, clientY: 20,
});
const createChart = (data, size) => chart(data, size, "trend", String);
const plotOf = figure => figure.querySelector(".chart-plot");

test("narrow plot selectors inspect the actual peak of a displayed bar", t => {
  chartDocument(t);
  const figure = createChart({...options, series: Array.from({length: 64}, (_, index) => index)}, "compact");
  const plot = plotOf(figure);
  const tooltip = plot.querySelector(".chart-tooltip");
  assert.equal(tooltip.hidden, true);
  plot.onpointerdown(pointer(9));
  assert.equal(plot.attrs["aria-valuenow"], "1");
  assert.match(plot.attrs["aria-valuetext"], /, 1 tokens$/);
  assert.equal(tooltip.hidden, false);
  plot.onpointerleave(pointer(9));
  assert.equal(tooltip.hidden, true);
  plot.focus();
  plot.onkeydown(key("End"));
  assert.match(plot.attrs["aria-valuetext"], /, 63 tokens$/);
  plot.onkeydown(key("ArrowLeft"));
  assert.match(plot.attrs["aria-valuetext"], /, 61 tokens$/);
  plot.onkeydown(key("Escape"));
  assert.equal(tooltip.hidden, true);
});

test("live chart replacements preserve a focused or touched timestamp", t => {
  chartDocument(t);
  for (const source of ["keyboard", "touch"]) {
    const old = createChart({...options, series: [10, 11, 12]}, "wide");
    const plot = plotOf(old);
    if (source === "keyboard") {
      plot.focus();
      plot.onkeydown(key("ArrowLeft"));
    } else {
      plot.onpointerdown(pointer(160, "touch"));
      plot.onpointerup(pointer(160, "touch"));
    }
    const selection = chartSelection(old);
    assert.equal(selection.source, source);
    const current = createChart({...options, first_bucket: options.first_bucket + options.bucket_ms, series: [11, 12, 13]}, "wide");
    plot.onblur();
    restoreChartSelection(current, selection);
    const currentPlot = plotOf(current);
    assert.equal(currentPlot.attrs["aria-valuenow"], "1");
    assert.match(currentPlot.attrs["aria-valuetext"], /, 11 tokens$/);
    assert.equal(currentPlot.querySelector(".chart-tooltip").hidden, false);
  }
});

test("a single value without a bucket time remains inspectable", t => {
  chartDocument(t);
  const plot = plotOf(createChart({series: [0]}, "large"));
  plot.focus();
  plot.onkeydown(key("Home"));
  assert.equal(plot.attrs["aria-valuenow"], "1");
  assert.equal(plot.attrs["aria-valuetext"], "Sample 1, 0");
});

import assert from "node:assert/strict";
import test from "node:test";
import {move, moveBeside} from "../web/editor.js";
import {format} from "../web/widgets.js";

test("reordering inserts the dragged tile and preserves all other positions", () => {
  const items = ["a", "b", "c", "d"];
  move(items, 0, 3);
  assert.deepEqual(items, ["b", "c", "d", "a"]);
  move(items, 3, -2);
  assert.deepEqual(items, ["b", "a", "c", "d"]);
  move(items, 3, 1);
  assert.deepEqual(items, ["b", "a", "c", "d"]);
});

test("inserting beside a tile preserves the order and visibility of other tiles", () => {
  const items = ["a", "hidden", "b", "c"];
  assert.equal(moveBeside(items, "a", "b", "after"), true);
  assert.deepEqual(items, ["hidden", "b", "a", "c"]);
  assert.equal(moveBeside(items, "c", "b", "before"), true);
  assert.deepEqual(items, ["hidden", "c", "b", "a"]);
  assert.equal(moveBeside(items, "c", "b", "before"), false);
  assert.equal(moveBeside(items, "a", "a", "before"), false);
  assert.equal(moveBeside(items, "a", "missing", "after"), false);
  assert.deepEqual(items, ["hidden", "c", "b", "a"]);
});

test("tiny spend remains visible and rates retain their units", () => {
  assert.match(format(0.005, "usd"), /^</);
  assert.match(format(0.938, "usd"), /938/);
  assert.match(format(0, "usd"), /0[.,]00/);
  assert.equal(format(null, "usd"), "—");
  assert.match(format(1.25, "usd/hour"), /\/h$/);
  assert.equal(format(60, "tokens/min"), "60/min");
  assert.equal(format(80, "percent"), "80%");
  assert.equal(format(NaN, "tokens"), "—");
});

function testDocument(t) {
  const nodes = [];
  const savedDocument = globalThis.document;
  globalThis.document = {
    createElement(tag) {
      const events = new Map();
      const node = {tagName: tag.toUpperCase(), dataset: {}, value: "", children: [], validity: {valid: true},
        append(...children) { this.children.push(...children); },
        addEventListener(type, act) { events.set(type, act); },
        dispatch(type) { return events.get(type)?.({}); },
        setAttribute() {}, removeAttribute() {}, querySelectorAll() { return []; }};
      nodes.push(node);
      return node;
    },
    createElementNS(_namespace, tag) { return this.createElement(tag); },
    createTextNode: textContent => ({textContent}),
    getElementById: id => nodes.find(node => node.id === id),
  };
  t.after(() => {
    if (savedDocument === undefined) delete globalThis.document;
    else globalThis.document = savedDocument;
  });
  return nodes;
}

test("run tips keep the full task and copyable command inside a disclosure", async t => {
  const {tipRow} = await import("../web/tips.js");
  const nodes = testDocument(t);
  const detail = "Check the long project path. ".repeat(80);
  const command = "ax resume example --project '/work/project with spaces'";
  const events = [];
  const row = tipRow({id: "run-unfinished", text: "2 unfinished runs", detail, command, screen: "agents"},
    id => events.push(id), screen => events.push(screen));
  const disclosure = row.children.find(node => node.tagName === "DETAILS");
  assert.equal(row.children[0].textContent, "2 unfinished runs");
  assert.ok(!disclosure.open);
  assert.deepEqual(disclosure.children.map(node => node.textContent), ["Run details", detail, command]);
  nodes.find(node => node.className === "tip-open").dispatch("click");
  nodes.find(node => node.className === "tip-hide").dispatch("click");
  assert.deepEqual(events, ["agents", "run-unfinished"]);
});

test("older browsers dismiss dialogs only for a primary gesture starting and ending on the backdrop", async () => {
  const {enableBackdropDismiss} = await import("../web/dom.js");
  const events = new Map();
  let closed = 0;
  const dialog = {
    getBoundingClientRect: () => ({left: 20, right: 80, top: 30, bottom: 90}),
    addEventListener: (name, handler) => events.set(name, handler),
    close: () => closed++,
  };
  enableBackdropDismiss(dialog);
  function tap(type, x, button = 0) {
    events.get(type)({target: dialog, pointerId: 1, isPrimary: true, button, clientX: x, clientY: 50});
  }
  for (const [start, end, button] of [[40, 40, 0], [10, 40, 0], [40, 10, 0], [10, 10, 2]]) {
    tap("pointerdown", start, button);
    tap("pointerup", end, button);
  }
  assert.equal(closed, 0);
  tap("pointerdown", 10);
  tap("pointerup", 10);
  assert.equal(closed, 1);
});

test("live settings refresh adopts external changes while retaining the current draft", async t => {
  const {settingsView} = await import("../web/views.js");
  testDocument(t);
  const interval = {name: "dash.interval", kind: "duration", value: "1s"};
  const tips = {name: "dash.tips", kind: "int", value: "2"};
  const previous = settingsView([interval, tips], null);
  const intervalInput = document.getElementById("setting-dash.interval");
  const tipsInput = document.getElementById("setting-dash.tips");
  intervalInput.value = "90s";
  const refreshed = [{...interval, value: "3s"}, {...tips, value: "4"}];
  assert.equal(settingsView(refreshed, null, previous), previous);
  assert.equal(intervalInput.value, "90s");
  assert.equal(intervalInput.dataset.saved, "3s");
  assert.equal(tipsInput.value, "4");
});

test("setting controls persist the most recent value after an in-flight change", async t => {
  const {settingsView} = await import("../web/views.js");
  testDocument(t);
  const writes = [];
  let done;
  const save = (name, value) => {
    writes.push(value);
    return new Promise(resolve => { done = resolve; });
  };
  settingsView([{name: "dash.tips", kind: "int", value: "2"}], save);
  const input = document.getElementById("setting-dash.tips");
  for (const value of ["3", "4", "5"]) {
    input.value = value;
    input.dispatch("change");
  }
  assert.deepEqual(writes, ["3"]);
  done(true);
  await Promise.resolve();
  assert.deepEqual(writes, ["3", "5"]);
  done(true);
  await Promise.resolve();
  assert.equal(input.dataset.saved, "5");
});

test("structured limit windows display fractions as percentages and provider reset labels verbatim", async t => {
  const {groupsView} = await import("../web/views.js");
  const nodes = testDocument(t);
  const reset = "2026-12-08T14:30:00Z";
  groupsView([{title: "Limits", windows: [{label: "Weekly", used: .8, reset_at: reset, resets_in: "Resets in 1d"}]}]);
  const meter = nodes.find(node => node.tagName === "METER");
  assert.equal(meter.value, 80);
  assert.equal(meter.max, 100);
  const time = nodes.find(node => node.tagName === "TIME");
  assert.equal(time.dateTime, reset);
  assert.equal(time.textContent, "Resets in 1d");
});

test("spend, navigation and reorder controls render distinct, decorative vector icons", async t => {
  const {icon} = await import("../web/icons.js");
  const previous = globalThis.document;
  t.after(() => {
    if (previous === undefined) delete globalThis.document;
    else globalThis.document = previous;
  });
  globalThis.document = {
    createElementNS(namespace, tag) {
      assert.equal(namespace, "http://www.w3.org/2000/svg");
      return {tag, attributes: {}, setAttribute(key, value) { this.attributes[key] = value; },
        append(child) { this.child = child; }};
    },
  };
  const icons = ["overview", "spend", "refresh", "earlier", "later"].map(icon);
  for (const svg of icons) {
    assert.equal(svg.tag, "svg");
    assert.equal(svg.attributes.viewBox, "0 0 24 24");
    assert.equal(svg.attributes["aria-hidden"], "true");
    assert.equal(svg.attributes.focusable, "false");
    assert.equal(svg.child.tag, "use");
    assert.match(svg.child.attributes.href, /^\.\/icons\.svg#/);
  }
  assert.equal(new Set(icons.map(svg => svg.child.attributes.href)).size, icons.length);
});

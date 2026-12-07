import assert from "node:assert/strict";
import test from "node:test";
import {orderedRows, routeOrder} from "../web/views.js";

const row = (label, display, value) => ({cells: [label, display], numbers: value == null ? {} : {1: value}});
const names = rows => rows.map(item => item.cells[0]);

test("sorting uses original values, including rounded amounts, durations and unknowns", () => {
  const costs = [row("unpriced", "—"), row("A", "$0.01", .014), row("B", "$0.01", .009), row("C", "$0.00", 0)];
  assert.deepEqual(names(orderedRows(costs, 1, true, true)), ["A", "B", "C", "unpriced"]);
  assert.deepEqual(names(orderedRows(costs, 1, false, true)), ["C", "B", "A", "unpriced"]);
  assert.equal(costs[0].cells[0], "unpriced");
  const durations = [row("ten", "10m", 600), row("two", "2h", 7200), row("day", "1d", 86400)];
  assert.deepEqual(names(orderedRows(durations, 1, false, true)), ["ten", "two", "day"]);
});

test("text sort is natural and numeric ties keep source order", () => {
  const rows = [row("model 10", "50%", .5), row("Model 2", "50%", .5)];
  assert.deepEqual(names(orderedRows(rows, 0, false, false)), ["Model 2", "model 10"]);
  assert.deepEqual(names(orderedRows(rows, 1, true, true)), ["model 10", "Model 2"]);
  assert.deepEqual(orderedRows(rows, -1, false, false), rows);
});

test("top-level ordering comes only from this route, including an unsorted history entry", () => {
  const columns = [{title: "Name"}, {title: "Cost"}], numeric = [false, true];
  const read = search => routeOrder(columns, numeric, new URLSearchParams(search));
  assert.deepEqual(read("sort=1"), {column: "Cost", descending: true});
  assert.deepEqual(read("sort=1&reverse=true"), {column: "Cost", descending: false});
  assert.deepEqual(read("sort=0&reverse=true"), {column: "Name", descending: true});
  for (const search of ["", "sort=", "sort=xyz", "sort=90"]) assert.equal(read(search), null);
});

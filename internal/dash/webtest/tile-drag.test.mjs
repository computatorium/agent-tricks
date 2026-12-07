import assert from "node:assert/strict";
import test from "node:test";
import {tileDestination} from "../web/tile-drag.js";

function tile(row, left, top, right, bottom) {
  return {row, rect: {left, top, right, bottom}};
}

test("two-dimensional dragging resolves the insertion side and grid gaps", () => {
  const tiles = [
    tile("first", 0, 0, 100, 100),
    tile("second", 110, 0, 210, 100),
    tile("wide", 0, 110, 210, 220),
  ];
  assert.deepEqual(tileDestination(tiles, "wide", 40, 75), {target: tiles[0], horizontal: true, side: "before"});
  assert.deepEqual(tileDestination(tiles, "wide", 106, 30), {target: tiles[1], horizontal: true, side: "before"});
  assert.deepEqual(tileDestination(tiles, "first", 180, 30), {target: tiles[1], horizontal: true, side: "after"});
  assert.deepEqual(tileDestination(tiles, "first", 170, 190), {target: tiles[2], horizontal: false, side: "after"});
  assert.equal(tileDestination(tiles, "first", 120, 30), null);
  assert.equal(tileDestination(tiles, "first", 10, 30), null);
});

test("single-column dragging uses the vertical midpoint", () => {
  const tiles = [
    tile("first", 0, 0, 300, 100),
    tile("second", 0, 110, 300, 210),
    tile("third", 0, 220, 300, 320),
  ];
  assert.deepEqual(tileDestination(tiles, "third", 290, 30), {target: tiles[0], horizontal: false, side: "before"});
  assert.deepEqual(tileDestination(tiles, "first", 10, 195), {target: tiles[1], horizontal: false, side: "after"});
  assert.equal(tileDestination(tiles, "second", 290, 70), null);
});

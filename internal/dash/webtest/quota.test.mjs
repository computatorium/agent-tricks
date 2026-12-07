import assert from "node:assert/strict";
import test from "node:test";
import {quotaRow} from "../web/widget-quota.js";

function fixtureElement(tag) {
  return {
    tag, dataset: {}, children: [], textContent: "",
    append(...children) { this.children.push(...children); },
    setAttribute(key, value) { this[key] = value; },
  };
}

function flatten(node) {
  return [node, ...(node.children || []).flatMap(flatten)];
}

test("quota components distinguish used capacity, projected exhaustion and pending gifted resets", t => {
  const oldDocument = globalThis.document;
  t.after(() => {
    if (oldDocument === undefined) delete globalThis.document;
    else globalThis.document = oldDocument;
  });
  globalThis.document = {createElement: fixtureElement};
  const quota = {
    account: "Work", window: "Weekly", used: 0.3, reading: "stale",
    reset: "2026-12-07T18:00:00Z", observed: "2026-12-07T14:00:00Z",
    forecast: {projected_used: 1.4, exhausts_at: "2026-12-07T17:00:00Z", confidence: "low", samples: 3},
  };
  const projected = flatten(quotaRow(quota, "runway"));
  assert.equal(projected.find(node => node.tag === "meter").value, 0.3);
  assert.ok(projected.includes("140%"));
  assert.ok(projected.includes("Low"));
  assert.ok(projected.some(node => node.tag === "time" && node.dateTime === "2026-12-07T17:00:00.000Z"));
  const pending = flatten(quotaRow({...quota, pending: "2026-12-07T15:00:00Z"}, "runway"));
  assert.ok(pending.some(node => node.textContent === "Awaiting reading"));
  assert.ok(!pending.some(node => node.tag === "meter"));
  assert.ok(!pending.includes("140%"));
});

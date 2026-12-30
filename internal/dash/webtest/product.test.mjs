import assert from "node:assert/strict";
import test from "node:test";
import {accountChoices, detailRoute, route, screenRoute, tabFor} from "../web/navigation.js";
import {orderedChoices} from "../web/settings.js";
import {teamRequest} from "../web/team.js";

test("five tabs retain their scopes when opening and closing a detailed report", () => {
  const selected = new URLSearchParams({screen: "accounts", range: "7d", filter: "", provider: "p*", account: "a,b",
    sort: "2", reverse: "true", sources: "true", dimension: "account", value: "a,b"});
  const compare = route(screenRoute("compare"), selected);
  assert.deepEqual(Object.fromEntries(compare), {screen: "accounts", range: "7d", filter: "", provider: "p*", account: "a,b", compare: "true"});
  for (const [tab, views] of Object.entries({
    agents: ["agents"], team: ["team"], overview: ["overview", "providers", "sessions", "models", "projects"],
    accounts: ["accounts", "compare", "plans"], settings: ["settings"],
  })) {
    for (const view of views) {
      const next = route(screenRoute(view), compare);
      assert.equal(tabFor(next.get("screen")), tab);
      assert.equal(next.has("compare"), view === "compare");
      assert.equal(next.get("account"), "a,b");
    }
  }
  assert.equal(selected.get("value"), "a,b");
});

test("account options are unambiguous across providers and within a provider", () => {
  const scope = {
    providers: [{value: "alpha", label: "Alpha"}, {value: "beta", label: "Beta"}],
    accounts: [{value: "key0", provider: "alpha", label: "Work"},
      {value: "key1", provider: "beta", label: "Work"},
      {value: "key2", provider: "beta", label: "Work"},
      {value: "login", label: "Local"}],
  };
  assert.deepEqual(accountChoices(scope, "alpha"), [["key0", "Work"]]);
  assert.deepEqual(accountChoices(scope, "beta"), [["key1", "Work · key1"], ["key2", "Work · key2"]]);
  assert.deepEqual(accountChoices(scope, ""), [
    ["key0", "Alpha · Work"], ["key1", "Beta · Work · key1"], ["key2", "Beta · Work · key2"], ["login", "Local"],
  ]);
});

test("the team form sends only filled fields and keeps checks, workflows and role overrides distinct", () => {
  assert.deepEqual(teamRequest([["task", " Review Sam's project "], ["checks", "   "], ["shape", ""]]),
    {task: "Review Sam's project", overrides: {}});
  const request = teamRequest([["task", " Plan this "], ["harness", "codex"], ["shape", "2x2"], ["workflow", "build+review"],
    ["checks", " test-one \r\n  \n test-two "], ["max-parallel", "2"], ["repairs", "0"], ["model", "base"],
    ["model.reviewer", "specific"], ["effort.reviewer", "high"], ["effort.builder", ""]]);
  assert.deepEqual(request, {task: "Plan this", harness: "codex", shape: "2x2", workflow: "build+review", checks: ["test-one", "test-two"],
    overrides: {"max-parallel": ["2"], repairs: ["0"], model: ["base", "reviewer=specific"], effort: ["reviewer=high"]}});
});

test("a provider's model detail retains only its parent scope", () => {
  const parent = new URLSearchParams({dimension: "provider", value: "fast*", account: "studio"});
  const row = {dimension: "model", value: "shared"};
  const child = route(detailRoute(row, parent), parent);
  assert.equal(child.get("model_provider"), "fast*");
  assert.equal(child.get("value"), "shared");
  for (const change of [detailRoute(), detailRoute(row, child), screenRoute("models")]) {
    const next = route(change, child);
    assert.equal(next.get("account"), "studio");
    assert(!next.has("model_provider"));
  }
});

test("list preferences compare by selection even if the saved order differs", () => {
  const values = ["first", "second", "third"];
  assert.equal(orderedChoices(values, "second, first,second"), "first,second");
  assert.equal(orderedChoices(values, ""), "");
});

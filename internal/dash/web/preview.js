import {copyButton, element, heading, options} from "./dom.js";
import {icon} from "./icons.js";
import {format} from "./widgets.js";

function plural(count, noun) {
  return count + " " + noun + (count === 1 ? "" : "s");
}

function duration(seconds) {
  const minutes = Math.max(1, Math.round(seconds / 60));
  if (minutes < 60) return minutes + " min";
  const remainder = minutes % 60;
  return Math.floor(minutes / 60) + " h" + (remainder ? " " + remainder + " min" : "");
}

function estimate(data) {
  const section = element("section");
  const facts = element("dl", "group-metrics");
  const unpriced = data.unpriced ? plural(data.unpriced, "session") + " unpriced" : "";
  const stats = [
    ["Input tokens", format(data.input_tokens, "tokens")],
    ["Output tokens", format(data.output_tokens, "tokens")],
    ["API value", unpriced || format(data.cost_usd, "usd")],
    ["Duration", duration(data.seconds)],
  ];
  for (const [label, value] of stats) {
    const pair = element("div");
    pair.append(element("dt", "", label), element("dd", "", value));
    facts.append(pair);
  }
  section.append(element("h3", "", "Estimated usage"), facts);
  if (data.conditional_input_tokens || data.conditional_output_tokens) {
    const extra = data.conditional_input_tokens + data.conditional_output_tokens;
    section.append(element("p", "hint", "Conditional work could add " + format(extra, "tokens") + " tokens."));
  }
  return section;
}

function warning(message, fix) {
  const note = element("div", "notice");
  const body = element("div");
  body.append(element("p", "", message));
  if (fix) body.append(element("p", "hint", fix));
  note.append(icon("alert-circle"), body);
  return note;
}

function notices(plan, runNote) {
  const list = document.createDocumentFragment();
  for (const {message, fix} of plan.warnings || []) list.append(warning(message, fix));
  if (runNote) list.append(warning(runNote, "Use ax expand to export the team instructions."));
  for (const item of plan.suggestions || []) {
    const suggestion = [item.model, item.effort].filter(Boolean).join(" · ");
    list.append(warning(heading(item.role) + " · " + suggestion, item.reason));
  }
  return list;
}

function assignment(job, est) {
  const details = element("details", "assignment");
  const summary = element("summary");
  const model = job.model;
  const name = [model.provider, model.id].filter(Boolean).join("/");
  const step = job.wave ? "Wave " + job.wave : "Root";
  summary.append(element("span", "step", step),
    element("strong", "", job.id === "root" ? heading(job.role) : job.id),
    element("span", "assignment-model", name || "Harness default"),
    element("span", "hint", model.native_effort || model.effort || ""));
  details.append(summary);
  const body = element("div", "assignment-body");
  body.append(element("p", "", job.does));
  const scope = element("dl", "group-facts");
  const facts = [
    ["Reports to", job.owner], ["Workflow", job.workflow], ["Writes", job.writes], ["After", job.after],
    ["Condition", job.condition], ["Checks", job.checks?.join("\n")], ["Model choice", model.notice || model.default_basis],
  ];
  if (est) facts.push(["Estimate", [format(est.input_tokens + est.output_tokens, "tokens") + " tokens",
    est.cost_usd == null ? "Unpriced" : format(est.cost_usd, "usd"), duration(est.seconds)].join(" · ")]);
  for (const [label, value] of facts) {
    if (!value) continue;
    const pair = element("div");
    pair.append(element("dt", "", label), element("dd", "", value));
    scope.append(pair);
  }
  body.append(scope);
  details.append(body);
  return details;
}

function roster(plan) {
  const section = element("section");
  section.append(element("h3", "", "Assignments"));
  const estimates = new Map((plan.estimates?.assignments || []).map(a => [a.id, a]));
  const rows = element("div", "assignments");
  const conditional = element("details", "conditional");
  conditional.append(element("summary", "", "Conditional assignments (" + plan.conditional + ")"));
  for (const job of [plan.root, ...(plan.nodes || [])]) {
    const group = job.conditional ? conditional : rows;
    group.append(assignment(job, estimates.get(job.id)));
  }
  section.append(rows);
  if (conditional.childElementCount > 1) section.append(conditional);
  return section;
}

function commands(values) {
  const section = element("section", "commands");
  const control = element("select");
  control.setAttribute("aria-label", "Command to copy");
  const code = element("code");
  const labels = {plan: "Preview in terminal", expand: "Export instructions", run: "Run the team"};
  options(control, Object.keys(labels).filter(id => values[id]), "plan", id => labels[id]);
  const update = () => { code.textContent = values[control.value]; };
  control.onchange = update;
  update();
  const actions = element("div", "actions");
  actions.append(control, copyButton(code));
  const raw = element("details");
  raw.append(element("summary", "", "Show command"), code);
  section.append(element("h3", "", "Terminal command"), actions, raw);
  return section;
}

export function preview({plan, harness, commands: values, run_note: note}) {
  const result = element("div", "preview-result");
  const header = element("header");
  const title = element("h2", "", heading(plan.workflow) + " · ");
  title.append(element("code", "", plan.shape));
  const summary = [harness, plural(plan.delegated, "delegate"), plural(plan.waves, "wave"), "Up to " + plan.max_parallel + " sessions at once"];
  header.append(title, element("p", "hint", summary.join(" · ")));
  if (plan.recommendation) header.append(element("p", "", heading(plan.recommendation.reason)));
  result.append(header, notices(plan, note));
  if (plan.estimates) result.append(estimate(plan.estimates));
  result.append(roster(plan));
  if (plan.checks?.length) {
    const checks = element("section");
    checks.append(element("h3", "", "Acceptance checks"), element("code", "", plan.checks.join("\n")));
    result.append(checks);
  }
  result.append(commands(values));
  return result;
}

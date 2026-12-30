import {button, element, heading, options} from "./dom.js";
import {preview} from "./preview.js";

function input(name, placeholder, rows) {
  const control = element(rows ? "textarea" : "input");
  control.name = name;
  control.placeholder = placeholder;
  if (rows) control.rows = rows;
  else control.spellcheck = false;
  return control;
}

function choice(name, values, empty, display = heading) {
  const select = element("select");
  select.name = name;
  options(select, ["", ...values], "", value => value ? display(value) : empty);
  return select;
}

function field(label, control, hint) {
  const row = element("div", "field");
  const name = element("label", "", label);
  const body = element("div");
  control.id = "team-" + (control.name || "project");
  name.htmlFor = control.id;
  body.append(control);
  if (hint) {
    const note = element("p", "hint", hint);
    note.id = control.id + "-hint";
    control.setAttribute("aria-describedby", note.id);
    body.append(note);
  }
  row.append(name, body);
  return row;
}

function suggested(name, values, placeholder) {
  const control = input(name, placeholder);
  const list = element("datalist");
  list.id = "choices-" + name;
  options(list, values);
  control.setAttribute("list", list.id);
  return {control, list};
}

function teamFields(config) {
  const task = input("task", "What should the team do?", 3);
  task.required = true;
  task.maxLength = 12000;
  const hosts = new Map(config.hosts.map(host => [host.name, host.display]));
  const host = choice("harness", [...hosts.keys()], "Default · " + hosts.get(config.harness), id => hosts.get(id));
  const flow = suggested("workflow", [...config.workflows, "build+review", "review,build"], "Choose from the task");
  const shape = suggested("shape", [".x2", ".x3", ".x5", "2x2", "2x3", "_"], "Recommend a team");
  const main = element("div", "fields");
  const examples = element("details", "examples");
  examples.append(element("summary", "", "Team examples"));
  for (const [count, workflow, description] of [
    [".x3", "review", "Three reviewers"],
    ["2x2", "build+review", "Build, then review"],
    ["2x2", "review,build", "Review and build in parallel"],
  ]) {
    const use = button(description, () => {
      flow.control.value = workflow;
      shape.control.value = count;
      shape.control.dispatchEvent(new Event("input", {bubbles: true}));
    }, "link");
    const line = element("div");
    line.append(use, element("code", "", count + " " + workflow));
    examples.append(line);
  }
  main.append(field("Project", element("output", "project-name", config.project)),
    field("Task", task), field("Harness", host),
    field("Workflow", flow.control), flow.list,
    field("Team shape", shape.control), shape.list, examples,
    field("Checks", input("checks", "One command per line", 2)));
  return main;
}

function number(name, minimum) {
  const control = input(name, "Default");
  control.type = "number";
  control.min = minimum;
  control.step = 1;
  return control;
}

function modelFields(config) {
  const models = element("details", "model-choices");
  const body = element("div", "fields");
  const model = input("model", "Default model");
  body.append(field("Provider", input("provider", "Harness default")), field("Model", model),
    field("Effort", choice("effort", config.efforts, "Default")));
  const roles = element("details", "roles");
  roles.append(element("summary", "", "Override by role"));
  const fields = element("div", "fields");
  for (const role of config.roles) {
    const model = input("model." + role, "Default model");
    model.setAttribute("aria-label", heading(role) + " model");
    const effort = choice("effort." + role, config.efforts, "Default effort");
    effort.setAttribute("aria-label", heading(role) + " effort");
    const row = field(heading(role), model);
    row.lastChild.append(effort);
    fields.append(row);
  }
  roles.append(fields);
  models.append(element("summary", "", "Models and effort"), body, roles);
  return models;
}

function scheduling(config) {
  const section = element("details");
  const body = element("div", "fields");
  const phases = suggested("phases", [...config.phases, config.phases.join(",")], "Optional phases");
  body.append(field("Max parallel", number("max-parallel", 1), "Concurrent sessions, including the root."),
    field("Count agents", choice("counts", config.counts, "Default", id => id === "each" ? "Per lead" : "Across the team")),
    field("Total delegates", number("agents", 0), "Overrides the number of delegates in the shape."),
    field("Extra phases", phases.control, "Separate phases with commas."), phases.list,
    field("Repair rounds", number("repairs", 0)));
  section.append(element("summary", "", "Scheduling and phases"), body);
  return section;
}

export function teamRequest(entries) {
  const request = {overrides: {}};
  for (const [field, raw] of entries) {
    const value = raw.trim();
    if (!value) continue;
    if (field === "checks") request.checks = value.split(/\r?\n/).map(line => line.trim()).filter(Boolean);
    else if (["task", "harness", "workflow", "shape"].includes(field)) request[field] = value;
    else {
      const [key, role] = field.split(".");
      (request.overrides[key] ??= []).push(role ? role + "=" + value : value);
    }
  }
  return request;
}

function bindPreview(form, submit, status, results, post) {
  let pending;
  function invalidate() {
    pending?.abort();
    pending = null;
    results.replaceChildren();
    status.textContent = "";
    submit.disabled = false;
  }
  form.oninput = form.onreset = invalidate;
  form.onkeydown = event => {
    if ((event.ctrlKey || event.metaKey) && event.key === "Enter") {
      event.preventDefault();
      if (!pending) form.requestSubmit();
    }
  };
  form.onsubmit = async event => {
    event.preventDefault();
    invalidate();
    const {signal} = pending = new AbortController();
    submit.disabled = true;
    status.textContent = "Planning…";
    status.dataset.tone = "";
    try {
      const response = await post("team", teamRequest(new FormData(form)), signal);
      if (signal.aborted) return;
      results.replaceChildren(preview(response));
      status.textContent = "";
      if (results.isConnected) {
        results.focus({preventScroll: true});
        results.scrollIntoView({block: "start"});
      }
    } catch (error) {
      if (signal.aborted) return;
      status.dataset.tone = "bad";
      status.textContent = error.message;
    } finally {
      if (!signal.aborted) {
        submit.disabled = false;
        pending = null;
      }
    }
  };
}

// Retain the draft across tab changes in memory, never in browser storage.
let draft;
export function teamView(config, post) {
  if (draft) return draft;
  const view = element("div", "team");
  const form = element("form", "planner");
  form.autocomplete = "off";
  const submit = element("button", "", "Preview team");
  const reset = button("Clear", () => form.reset(), "link");
  const status = element("p", "plan-status");
  status.setAttribute("role", "status");
  const actions = element("div", "actions");
  actions.append(submit, reset, element("span", "hint", "No agents or checks will run."));
  const results = element("div", "preview");
  results.tabIndex = -1;
  results.setAttribute("role", "region");
  results.setAttribute("aria-label", "Team preview");
  const advanced = element("details", "advanced");
  advanced.append(element("summary", "", "Advanced options"), modelFields(config), scheduling(config));
  form.append(teamFields(config), advanced, actions, status);
  view.append(form, results);
  bindPreview(form, submit, status, results, post);
  draft = view;
  return view;
}

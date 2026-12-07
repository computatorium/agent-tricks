// Feather Icons 4.29.2. The bundled license is available in ax help licenses.
const names = {
  overview: "grid",
  activity: "activity",
  providers: "layers",
  accounts: "users",
  models: "box",
  sessions: "terminal",
  limits: "sliders",
  settings: "settings",
  projects: "folder",
  spend: "dollar-sign",
  usage: "bar-chart-2",
  trend: "trending-up",
  budgets: "pie-chart",
  inventory: "server",
  cache: "database",
  context: "maximize",
  reasoning: "cpu",
  delegation: "git-branch",
  billing: "file-text",
  coverage: "shield",
  resets: "calendar",
  history: "rotate-ccw",
  credits: "credit-card",
  clock: "clock",
  edit: "edit-2",
  refresh: "refresh-cw",
  search: "search",
  menu: "menu",
  close: "x",
  grip: "move",
  earlier: "arrow-left",
  later: "arrow-right",
  agents: "activity",
  plans: "sliders",
  pulse: "activity",
  velocity: "trending-up",
  surfaces: "monitor",
  intensity: "bar-chart-2",
  unitcost: "dollar-sign",
  outlook: "trending-up",
  runway: "clock",
  remove: "minus",
  add: "plus",
  chevron: "chevron-right",
  external: "external-link",
  filter: "filter",
  check: "check",
  copy: "copy",
  up: "arrow-up",
  down: "arrow-down",
};

export function icon(name) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("class", "icon");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("focusable", "false");
  const use = document.createElementNS(ns, "use");
  use.setAttribute("href", "./icons.svg#" + (names[name] || name));
  svg.append(use);
  return svg;
}

import {button, element} from "./dom.js";
import {icon} from "./icons.js";

export function tipRow(tip, hideTip, goScreen) {
  const row = element("li", "tip-row");
  row.dataset.tip = tip.id;
  const message = element("p", "tip-message", tip.text);
  const hide = button("", () => hideTip(tip.id), "tip-hide");
  hide.dataset.focusKey = tip.id + "-hide";
  hide.title = "Hide tip";
  hide.setAttribute("aria-label", "Hide tip: " + tip.text);
  hide.append(icon("close"));
  row.append(message, hide);
  if (tip.screen) {
    const open = button("Open " + tip.screen, () => goScreen(tip.screen), "tip-open");
    open.dataset.focusKey = tip.id + "-open";
    open.append(icon("later"));
    row.append(open);
  }
  if (tip.detail || tip.command) {
    const details = element("details", "tip-details");
    const toggle = element("summary", "", tip.detail ? "Run details" : "Command");
    toggle.dataset.focusKey = tip.id + "-details";
    details.append(toggle);
    if (tip.detail) details.append(element("p", "tip-task", tip.detail));
    if (tip.command) details.append(element("code", "tip-command", tip.command));
    row.append(details);
  }
  return row;
}

export function updateTips(overview, tips, hideTip, goScreen) {
  let list = overview.querySelector(".tips");
  if (!tips.length) {
    list?.closest(".tip-section").remove();
    return;
  }
  if (!list) {
    list = element("ul", "tips");
    const details = element("details", "tip-section");
    details.append(element("summary"), list);
    overview.append(details);
  }
  const summary = list.closest(".tip-section").querySelector("summary");
  summary.textContent = "Tips (" + tips.length + ")";
  const old = new Map(Array.from(list.children, row => [row.dataset.tip, row]));
  tips.forEach((tip, index) => {
    let row = old.get(tip.id);
    const key = JSON.stringify(tip);
    if (row?.renderKey !== key) {
      const replacement = tipRow(tip, hideTip, goScreen);
      replacement.renderKey = key;
      const details = replacement.querySelector("details");
      if (details && row?.querySelector("details")?.open) details.open = true;
      row?.replaceWith(replacement);
      row = replacement;
    }
    if (list.children[index] !== row) list.insertBefore(row, list.children[index] || null);
    old.delete(tip.id);
  });
  old.forEach(row => row.remove());
}

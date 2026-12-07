// Values from local logs and configuration always enter the page as text.
export function element(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text != null) node.textContent = text;
  return node;
}

export function button(label, act, className) {
  const node = element("button", className, label);
  node.type = "button";
  node.addEventListener("click", act);
  return node;
}

export function options(select, values, current, label = value => value) {
  for (const value of values) {
    const node = element("option", "", label(value));
    node.value = value;
    node.selected = value === current;
    select.append(node);
  }
}

export function heading(value) {
  return value.charAt(0).toUpperCase() + value.slice(1);
}

export function panel(title, content) {
  const section = element("section", "widget");
  const header = element("header", "widget-header");
  header.append(element("h2", "", title));
  content.classList.add("widget-body");
  section.append(header, content);
  return section;
}

export function enableBackdropDismiss(dialog) {
  if ("closedBy" in dialog) return;
  let pointer;
  function outside(event) {
    const {left, right, top, bottom} = dialog.getBoundingClientRect();
    return event.target === dialog && (event.clientX < left || event.clientX >= right ||
      event.clientY < top || event.clientY >= bottom);
  }
  dialog.addEventListener("pointerdown", event => {
    pointer = event.isPrimary && event.button === 0 && outside(event) ? event.pointerId : null;
  });
  dialog.addEventListener("pointerup", event => {
    if (pointer === event.pointerId && outside(event)) dialog.close();
    pointer = null;
  });
  dialog.addEventListener("pointercancel", () => { pointer = null; });
}

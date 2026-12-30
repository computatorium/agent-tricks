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

export function copyButton(source, label = "Copy") {
  let timer;
  const copy = button(label, async () => {
    clearTimeout(timer);
    try {
      await navigator.clipboard.writeText(source.textContent);
      copy.textContent = "Copied";
    } catch {
      const disclosure = source.closest("details");
      if (disclosure) disclosure.open = true;
      const range = document.createRange();
      range.selectNodeContents(source);
      const selection = window.getSelection();
      selection.removeAllRanges();
      selection.addRange(range);
      copy.textContent = "Selected for copying";
    }
    timer = setTimeout(() => { copy.textContent = label; }, 2200);
  });
  return copy;
}

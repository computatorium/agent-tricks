import {icon} from "./icons.js";
import {button, element, heading, options} from "./dom.js";
import {widget, widgetBody} from "./widgets.js";
import {tileDrag} from "./tile-drag.js";

export function move(layout, index, direction) {
  const target = index + direction;
  if (target < 0 || target >= layout.length) return;
  layout.splice(target, 0, layout.splice(index, 1)[0]);
}

export function moveBeside(layout, item, anchor, side) {
  const index = layout.indexOf(item);
  const target = layout.indexOf(anchor);
  if (index < 0 || target < 0 || index === target) return false;
  const destination = target + (side === "after" ? 1 : 0) - (index < target ? 1 : 0);
  if (destination === index) return false;
  move(layout, index, destination - index);
  return true;
}

function catalogFilters(update) {
  const bar = element("div", "catalog-filters");
  const search = element("input");
  search.type = "search";
  search.placeholder = "Find a widget";
  search.setAttribute("aria-label", "Find a widget");
  const scope = element("select");
  scope.setAttribute("aria-label", "Widget visibility");
  options(scope, ["all", "shown", "hidden"], "all", value => value === "all" ? "All widgets" : heading(value));
  const count = element("span", "catalog-count");
  count.setAttribute("role", "status");
  search.oninput = scope.onchange = () => update();
  bar.append(search, scope, count);
  return {bar, search, scope, count};
}

function tileButton(name, label, action) {
  const control = button("", action, "tile-control");
  control.append(icon(name));
  control.title = label;
  control.setAttribute("aria-label", label);
  return control;
}

export function layoutEditor(view, save, cancel) {
  const draft = view.layout.map(item => ({...item}));
  const specs = new Map(view.catalog.map(spec => [spec.id, spec]));
  const records = new Map((view.widgets || []).map(item => [item.spec.id, item.data]));
  const cards = new Map();
  const section = element("section", "layout-editor");
  const grid = element("section", "widget-grid layout-grid layout-preview");
  grid.setAttribute("aria-label", "Layout preview");
  const items = new WeakMap();
  const drag = tileDrag(grid, (source, target, side) => {
    reorder(items.get(source), items.get(target), side, "handle");
  });
  const filters = catalogFilters(filter);
  const instruction = element("p", "layout-instruction", "Drag tiles by their move handles, or select a handle for move buttons.");
  const announce = element("div", "sr-only");
  announce.setAttribute("role", "status");
  announce.setAttribute("aria-atomic", "true");
  let visible;

  const library = element("details", "widget-library");
  const libraryList = element("ul", "library-list");
  const libraryRows = new Map();
  const librarySummary = element("summary", "", "Widget library");
  const libraryCount = element("span", "library-count");
  librarySummary.append(libraryCount);
  const empty = element("p", "empty", "Choose widgets from the library to build your dashboard.");
  library.append(librarySummary, filters.bar, libraryList);

  function filter() {
    const term = filters.search.value.trim().toLowerCase();
    let matches = 0;
    for (const item of draft) {
      const entry = libraryRows.get(item.id);
      const visible = entry.search.includes(term) && (filters.scope.value === "all" || (filters.scope.value === "hidden") === item.hidden);
      entry.row.hidden = !visible;
      entry.check.checked = !item.hidden;
      if (visible) matches++;
    }
    filters.count.textContent = matches ? matches + " of " + draft.length : "No matching widgets";
  }

  function updatePreview() {
    visible = draft.filter(item => !item.hidden);
    visible.forEach((item, index) => {
      if (!cards.has(item.id)) addCard(item);
      const card = cards.get(item.id);
      card.earlier.disabled = index === 0;
      card.later.disabled = index === visible.length - 1;
      if (grid.children[index] !== card.row) grid.insertBefore(card.row, grid.children[index] || null);
    });
    for (const item of draft) if (item.hidden) cards.get(item.id)?.row.remove();
    empty.hidden = visible.length > 0;
    libraryCount.textContent = visible.length + " shown";
    filter();
  }

  function toggle(item, show) {
    drag.cancel();
    item.hidden = !show;
    updatePreview();
    announce.textContent = specs.get(item.id).title + (show ? " added to the dashboard." : " removed from the dashboard.");
  }

  function reorder(item, target, side, action) {
    if (!moveBeside(draft, item, target, side)) return;
    updatePreview();
    const card = cards.get(item.id), control = card[action];
    (control.disabled ? card.handle : control).focus();
    announce.textContent = specs.get(item.id).title + " moved to position " + (visible.indexOf(item) + 1) + " of " + visible.length + ".";
  }

  function addLibraryRow(item) {
    const spec = specs.get(item.id);
    const row = element("li", "library-row");
    const label = element("label");
    const check = element("input");
    check.type = "checkbox";
    const copy = element("span", "library-copy");
    const name = element("strong", "", spec.title);
    const description = element("small", "", spec.description);
    name.id = "library-name-" + item.id;
    description.id = "library-description-" + item.id;
    check.setAttribute("aria-labelledby", name.id);
    check.setAttribute("aria-describedby", description.id);
    copy.append(name, description);
    label.append(check, copy);
    check.onchange = () => {
      toggle(item, check.checked);
      if (row.hidden) filters.search.focus();
    };
    row.append(label);
    libraryRows.set(item.id, {row, check, search: [spec.id, spec.title, spec.description].join(" ").toLowerCase()});
    libraryList.append(row);
  }

  function addCard(item) {
    const spec = specs.get(item.id);
    const model = {spec, placement: item, data: records.get(item.id) || {empty: spec.description}};
    const row = widget(model);
    items.set(row, item);
    const controls = element("div", "widget-actions");
    const movement = element("div", "tile-movement");
    movement.id = "tile-movement-" + item.id;
    movement.hidden = true;
    const handle = tileButton("grip", "Move " + spec.title, () => setMovement(movement.hidden));
    function setMovement(open) {
      movement.hidden = !open;
      handle.setAttribute("aria-expanded", String(open));
    }
    handle.setAttribute("aria-controls", movement.id);
    handle.setAttribute("aria-keyshortcuts", "ArrowUp ArrowDown ArrowLeft ArrowRight Home End");
    setMovement(false);
    drag.bind(handle, row);
    const header = row.querySelector("header");
    header.append(handle);
    header.after(controls);
    const hide = tileButton("remove", "Hide " + spec.title, () => {
      const index = visible.indexOf(item);
      toggle(item, false);
      const next = visible[Math.min(index, visible.length - 1)];
      if (next) cards.get(next.id).handle.focus();
      else { library.open = true; librarySummary.focus(); }
    });
    hide.classList.add("tile-hide");
    hide.append(element("span", "tile-hide-label", "Hide"));
    const size = element("select");
    size.setAttribute("aria-label", spec.title + " size");
    options(size, view.sizes, item.size, heading);
    size.onchange = () => {
      item.size = size.value;
      row.dataset.size = item.size;
      row.querySelector(".widget-body").replaceWith(widgetBody(model));
      announce.textContent = spec.title + " resized to " + heading(item.size) + ".";
    };
    const neighbor = step => visible[visible.indexOf(item) + step];
    const earlier = tileButton("earlier", "Move " + spec.title + " earlier", () => reorder(item, neighbor(-1), "before", "earlier"));
    const later = tileButton("later", "Move " + spec.title + " later", () => reorder(item, neighbor(1), "after", "later"));
    handle.onkeydown = event => {
      const actions = {
        ArrowUp: [neighbor(-1), "before"], ArrowLeft: [neighbor(-1), "before"],
        ArrowDown: [neighbor(1), "after"], ArrowRight: [neighbor(1), "after"],
        Home: [visible[0], "before"], End: [visible.at(-1), "after"],
      };
      if (!Object.hasOwn(actions, event.key) || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
      event.preventDefault();
      reorder(item, ...actions[event.key], "handle");
    };
    function closeMovement(event) {
      if (event.key !== "Escape" || movement.hidden || event.defaultPrevented) return;
      event.preventDefault();
      handle.focus();
      setMovement(false);
    }
    handle.addEventListener("keydown", closeMovement);
    movement.addEventListener("keydown", closeMovement);
    movement.append(earlier, later);
    const sizeLabel = element("label", "tile-size");
    sizeLabel.append(element("span", "tile-size-label", "Size"), size);
    controls.append(movement, sizeLabel, hide);
    cards.set(item.id, {row, handle, earlier, later});
  }

  const bar = element("div", "layout-toolbar");
  const saveButton = button("Save layout", () => submit(draft), "layout-save");
  const cancelButton = button("Cancel", () => submit(null));
  const reset = button("Reset to automatic", () => submit([]), "layout-reset");
  let submitting = false;
  async function submit(layout) {
    if (submitting) return;
    submitting = true;
    drag.cancel();
    grid.inert = library.inert = true;
    for (const control of bar.children) control.setAttribute("aria-disabled", "true");
    const active = layout === null ? cancelButton : layout.length ? saveButton : reset;
    const label = active.textContent;
    active.textContent = layout === null ? "Closing…" : "Saving…";
    try {
      if (layout === null) await cancel();
      else await save(layout);
    } finally {
      submitting = false;
      active.textContent = label;
      grid.inert = library.inert = false;
      for (const control of bar.children) control.removeAttribute("aria-disabled");
    }
  }
  bar.append(saveButton, cancelButton, reset);
  draft.forEach(addLibraryRow);
  library.open = !draft.some(item => !item.hidden);
  section.append(bar, library, instruction, announce, grid, empty);
  updatePreview();
  queueMicrotask(() => librarySummary.focus({preventScroll: true}));
  return section;
}

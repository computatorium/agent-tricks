const edgeSize = 64;

export function tileDestination(tiles, source, x, y) {
  let target, distance = Infinity;
  for (const tile of tiles) {
    const {left, right, top, bottom} = tile.rect;
    const squared = Math.max(left - x, x - right, 0) ** 2 + Math.max(top - y, y - bottom, 0) ** 2;
    if (squared >= distance) continue;
    target = tile;
    distance = squared;
  }
  if (!target || target.row === source) return null;

  const {left, right, top, bottom} = target.rect;
  const horizontal = tiles.some(({row, rect}) => row !== target.row &&
    (rect.right <= left || rect.left >= right) && rect.bottom > top && rect.top < bottom);
  const side = (horizontal ? x < (left + right) / 2 : y < (top + bottom) / 2) ? "before" : "after";
  const sourceIndex = tiles.findIndex(tile => tile.row === source);
  const targetIndex = tiles.indexOf(target);
  if (sourceIndex === targetIndex + Number(side === "after") - Number(sourceIndex < targetIndex)) return null;
  return {target, horizontal, side};
}

function scrollStep(y, height) {
  const edge = Math.min(edgeSize, height / 3);
  if (y < edge) return -Math.ceil(18 * Math.min(1, (edge - y) / edge));
  if (y > height - edge) return Math.ceil(18 * Math.min(1, (y - height + edge) / edge));
  return 0;
}

function suppressDragClick(win, id) {
  const listeners = new AbortController();
  const options = {signal: listeners.signal, capture: true};
  const cleanup = () => listeners.abort();
  win.addEventListener("click", click => {
    if (!click.detail || (click.pointerId !== undefined && click.pointerId !== id)) return;
    click.preventDefault();
    click.stopImmediatePropagation();
    cleanup();
  }, options);
  win.addEventListener("pointerup", event => {
    if (event.pointerId === id) win.setTimeout(cleanup, 0);
  }, options);
  win.addEventListener("pointercancel", event => {
    if (event.pointerId === id) cleanup();
  }, options);
  win.addEventListener("pointerdown", event => {
    if (event.isPrimary) cleanup();
  }, options);
}

export function tileDrag(grid, reorder) {
  const doc = grid.ownerDocument;
  const win = doc.defaultView;
  const marker = doc.createElement("div");
  marker.className = "tile-drop-marker";
  marker.setAttribute("aria-hidden", "true");

  const ghost = doc.createElement("div");
  ghost.className = "tile-drag-ghost";
  ghost.setAttribute("aria-hidden", "true");
  let active, frame;

  function destination(x, y) {
    const bounds = grid.getBoundingClientRect();
    if (x < bounds.left - 16 || x > bounds.right + 16 || y < bounds.top - 16 || y > bounds.bottom + 16) return null;
    const tiles = Array.from(grid.children, row => ({row, rect: row.getBoundingClientRect()}));
    return tileDestination(tiles, active.row, x, y);
  }

  function draw(x, y) {
    const drop = destination(x, y);
    marker.hidden = !drop;
    ghost.style.left = Math.max(4, Math.min(x + 14, win.innerWidth - ghost.offsetWidth - 4)) + "px";
    ghost.style.top = Math.max(4, Math.min(y + 18, win.innerHeight - ghost.offsetHeight - 4)) + "px";
    if (!drop) return;
    const {target, horizontal, side} = drop;
    const {left, right, top, bottom, width, height} = target.rect;
    const before = side === "before";
    marker.style.left = (horizontal ? (before ? left - 3 : right) : left) + "px";
    marker.style.top = (horizontal ? top : (before ? top - 3 : bottom)) + "px";
    marker.style.width = (horizontal ? 3 : width) + "px";
    marker.style.height = (horizontal ? height : 3) + "px";
  }

  function update() {
    frame = undefined;
    if (!grid.isConnected || !grid.contains(active.row)) {
      cancel();
      return;
    }
    const {x, y} = active;
    const step = scrollStep(y, win.innerHeight);
    const previousScroll = win.scrollY;
    if (step && x >= 0 && x <= win.innerWidth && y >= 0 && y <= win.innerHeight) {
      win.scrollBy({top: step, behavior: "instant"});
    }
    draw(x, y);
    if (previousScroll !== win.scrollY) schedule();
  }

  function schedule() {
    if (active?.dragging && frame === undefined) frame = win.requestAnimationFrame(update);
  }

  function cancel() {
    if (!active) return;
    const {row, handle, id, listeners} = active;
    active = undefined;
    listeners.abort();
    win.cancelAnimationFrame(frame);
    frame = undefined;
    row.classList.remove("is-dragging");
    grid.classList.remove("is-reordering");
    ghost.remove();
    marker.remove();
    if (handle.hasPointerCapture(id)) handle.releasePointerCapture(id);
  }

  function start(event, handle, row) {
    if (!event.isPrimary || event.button !== 0 || active) return;
    const id = event.pointerId;
    const listeners = new AbortController();
    const options = {signal: listeners.signal};
    const startX = event.clientX, startY = event.clientY;
    active = {handle, row, id, listeners, x: startX, y: startY};
    handle.setPointerCapture(id);

    handle.addEventListener("pointermove", move => {
      if (move.pointerId !== id) return;
      active.x = move.clientX;
      active.y = move.clientY;
      if (!active.dragging) {
        if (Math.hypot(active.x - startX, active.y - startY) < 6) return;
        active.dragging = true;
        // A click can follow pointerup even after the drag is canceled with Escape.
        suppressDragClick(win, id);
        row.classList.add("is-dragging");
        grid.classList.add("is-reordering");
        ghost.textContent = row.querySelector("h2").textContent;
        marker.hidden = true;
        doc.body.append(marker, ghost);
      }
      schedule();
    }, options);
    handle.addEventListener("pointerup", up => {
      if (up.pointerId !== id) return;
      const drop = active.dragging && destination(up.clientX, up.clientY);
      cancel();
      if (drop) reorder(row, drop.target.row, drop.side);
    }, options);
    const cancelPointer = end => {
      if (end.pointerId === id) cancel();
    };
    handle.addEventListener("pointercancel", cancelPointer, options);
    handle.addEventListener("lostpointercapture", cancelPointer, options);
    win.addEventListener("blur", cancel, options);
    win.addEventListener("scroll", schedule, options);
    win.addEventListener("resize", schedule, options);
    win.addEventListener("keydown", key => {
      if (key.key !== "Escape") return;
      key.preventDefault();
      key.stopImmediatePropagation();
      cancel();
    }, {...options, capture: true});
  }

  return {
    bind(handle, row) {
      handle.classList.add("tile-drag-handle");
      handle.addEventListener("pointerdown", event => start(event, handle, row));
    },
    cancel,
  };
}

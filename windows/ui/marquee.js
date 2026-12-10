'use strict';

// Start a band on the background. Files themselves retain their native drag gesture.
window.ResourceMarquee = (() => {
  function bind(scroller, state, paint) {
    let suppressClick = false;
    scroller.addEventListener('click', (event) => {
      if (suppressClick && event.detail) {
        event.stopPropagation();
        event.preventDefault();
      }
    }, true);

    scroller.addEventListener('pointerdown', (down) => {
      suppressClick = false;
      if (down.button !== 0 || down.pointerType !== 'mouse' || !down.isPrimary) return;
      const table = scroller.querySelector('.commander-table');
      if (!table || down.target.closest('input,button,a,select,thead')) return;
      const rect = scroller.getBoundingClientRect();
      const left = rect.left + scroller.clientLeft, top = rect.top + scroller.clientTop;
      const width = scroller.clientWidth, height = scroller.clientHeight;
      if (down.clientX < left || down.clientX >= left + width ||
          down.clientY < top || down.clientY >= top + height) return;
      const row = down.target.closest('.commander-row');
      if (row) {
        const cell = down.target.closest('td');
        if (table.matches('.view-tiles,.view-icons') || !cell || cell.matches('.col-check')) return;
        if (cell.matches('.col-name')) {
          const lastLabel = cell.querySelector('.row-name').lastElementChild;
          if (down.clientX <= lastLabel.getBoundingClientRect().right + 2) return;
        } else {
          // In Details only the painted value, not the surrounding whitespace, is a file drag handle.
          const value = new Range();
          value.selectNodeContents(cell);
          const text = value.getBoundingClientRect();
          if (down.clientX >= text.left - 2 && down.clientX <= text.right + 2) return;
        }
      }

      const listeners = new AbortController();
      const options = { capture: true, signal: listeners.signal };
      const initial = new Set(state.selection);
      const oldAnchor = state.anchor, oldCursor = state.cursor;
      const toggle = down.ctrlKey, extend = down.shiftKey;
      const originX = down.clientX - left + scroller.scrollLeft;
      const originY = down.clientY - top + scroller.scrollTop;
      let x = down.clientX, y = down.clientY;
      let box, items, frame, previousTime;
      const draggable = row?.draggable;
      // A blank part of a remote row can start a band even though its icon is draggable.
      if (draggable) row.draggable = false;
      // Capture on the original target so a sub-threshold click still selects its row normally.
      const captureTarget = down.target;
      captureTarget.setPointerCapture(down.pointerId);

      function draw() {
        const endX = scroller.scrollLeft + Math.max(0, Math.min(width, x - left));
        const endY = scroller.scrollTop + Math.max(0, Math.min(height, y - top));
        const x1 = Math.min(originX, endX), x2 = Math.max(originX, endX);
        const y1 = Math.min(originY, endY), y2 = Math.max(originY, endY);
        box.style.left = x1 + 'px';
        box.style.top = y1 + 'px';
        box.style.width = x2 - x1 + 'px';
        box.style.height = y2 - y1 + 'px';
        const next = toggle || extend ? new Set(initial) : new Set();
        let first = null, last = null;
        for (const item of items) {
          if (item.right <= x1 || item.left >= x2 || item.bottom <= y1 || item.top >= y2) continue;
          if (toggle && initial.has(item.id)) next.delete(item.id);
          else {
            next.add(item.id);
            first ??= item.id;
            last = item.id;
          }
        }
        const reverse = endY < originY || (endY === originY && endX < originX);
        const cursor = (reverse ? first : last) || (next.has(oldCursor) ? oldCursor : null);
        const anchor = (toggle || extend) && next.has(oldAnchor) ? oldAnchor : (reverse ? last : first);
        if (next.size === state.selection.size && cursor === state.cursor && anchor === state.anchor &&
            [...next].every((id) => state.selection.has(id))) return;
        state.selection = next;
        state.anchor = anchor;
        state.cursor = cursor;
        paint();
      }

      function tick(time) {
        frame = null;
        if (!table.isConnected) { finish(true); return; }
        const edge = Math.min(24, height / 4);
        const above = Math.max(0, edge - (y - top));
        const below = Math.max(0, edge - (top + height - y));
        const speed = Math.max(-1, Math.min(1, (below - above) / edge));
        const oldScroll = scroller.scrollTop;
        if (speed) {
          const elapsed = Math.min(40, Math.max(1, previousTime ? time - previousTime : 16));
          scroller.scrollTop += Math.sign(speed) * Math.ceil(Math.abs(speed) * elapsed * 0.75);
        }
        previousTime = time;
        draw();
        if (oldScroll !== scroller.scrollTop) frame = requestAnimationFrame(tick);
      }
      function move(event) {
        if (event.pointerId !== down.pointerId) return;
        x = event.clientX;
        y = event.clientY;
        if (!box) {
          if (Math.max(Math.abs(x - down.clientX), Math.abs(y - down.clientY)) < 4) return;
          if (!table.isConnected) { finish(true); return; }
          // Snapshot item rectangles once in content coordinates so scrolling needs no layout reads.
          const dx = scroller.scrollLeft - left, dy = scroller.scrollTop - top;
          items = [...table.querySelectorAll('.commander-row')].map((item) => {
            const r = item.getBoundingClientRect();
            return { id: item.dataset.id, left: r.left + dx, right: r.right + dx,
              top: r.top + dy, bottom: r.bottom + dy };
          });
          box = document.createElement('div');
          box.className = 'selection-marquee';
          box.setAttribute('aria-hidden', 'true');
          scroller.append(box);
          table.focus({ preventScroll: true });
          suppressClick = true;
        }
        event.preventDefault();
        if (!frame) frame = requestAnimationFrame(tick);
      }
      function finish(cancelled) {
        listeners.abort();
        cancelAnimationFrame(frame);
        if (row && draggable) row.draggable = true;
        if (captureTarget.hasPointerCapture(down.pointerId)) captureTarget.releasePointerCapture(down.pointerId);
        if (!box) return;
        box.remove();
        if (cancelled && table.isConnected) {
          state.selection = initial;
          state.anchor = oldAnchor;
          state.cursor = oldCursor;
          paint();
        }
      }
      window.addEventListener('pointermove', move, options);
      window.addEventListener('pointerup', (event) => {
        if (event.pointerId !== down.pointerId) return;
        if (box && table.isConnected) {
          x = event.clientX;
          y = event.clientY;
          draw();
        } else if (!row && table.isConnected && !toggle && !extend) {
          state.selection.clear();
          state.anchor = state.cursor = null;
          paint();
          table.focus({ preventScroll: true });
        }
        finish(false);
      }, options);
      const cancelPointer = (event) => { if (event.pointerId === down.pointerId) finish(true); };
      window.addEventListener('pointercancel', cancelPointer, options);
      scroller.addEventListener('lostpointercapture', cancelPointer, options);
      window.addEventListener('blur', (event) => {
        if (event.target === window) finish(true);
      }, options);
      window.addEventListener('resize', () => finish(true), options);
      window.addEventListener('keydown', (event) => {
        if (event.key === 'Escape') {
          event.preventDefault();
          event.stopPropagation();
          finish(true);
        }
      }, options);
    });
  }
  return { bind };
})();

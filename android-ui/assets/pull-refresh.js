'use strict';

window.MobilePull = (() => {
  const indicator = document.getElementById('pull-refresh');
  const glyph = indicator.firstElementChild;
  const label = indicator.lastElementChild;
  const threshold = 68;
  let page, start, refreshing;

  function reset() {
    start = null;
    indicator.hidden = true;
    indicator.classList.remove('refreshing');
  }

  function update(next) {
    if (next === page) return;
    reset();
    page = next;
  }

  function install(scroller, refresh) {
    glyph.innerHTML = FxIcon('refresh', 21);
    scroller.addEventListener('touchstart', (e) => {
      const eligible = page.page === 'devices' || (page.page === 'resources' && !page.detail);
      if (refreshing || !eligible || e.touches.length !== 1 || scroller.scrollTop > 0 ||
          e.target.closest('input,textarea,[contenteditable=true]') || document.querySelector('#overlay > *')) {
        if (!refreshing) reset();
        return;
      }
      start = { x:e.touches[0].clientX, y:e.touches[0].clientY, distance:0 };
    }, { passive:true });
    scroller.addEventListener('touchmove', (e) => {
      if (!start) return;
      if (e.touches.length !== 1) { reset(); return; }
      const dy = e.touches[0].clientY - start.y, dx = e.touches[0].clientX - start.x;
      if (Math.max(Math.abs(dx), Math.abs(dy)) < 6 && indicator.hidden) return;
      if (dy < 0 || scroller.scrollTop > 0 || Math.abs(dx) > dy || !e.cancelable ||
          document.querySelector('#overlay > *')) { reset(); return; }
      e.preventDefault();
      start.distance = dy;
      indicator.hidden = false;
      indicator.style.setProperty('--pull-y', Math.min(54, dy * 0.55) + 'px');
      glyph.style.transform = 'rotate(' + Math.min(210, dy * 2) + 'deg)';
      const message = dy >= threshold ? '松开刷新' : '下拉刷新';
      if (label.textContent !== message) label.textContent = message;
    }, { passive:false });
    scroller.addEventListener('touchcancel', () => { if (start) reset(); }, { passive:true });
    scroller.addEventListener('touchend', async () => {
      if (!start) return;
      if (start.distance < threshold || refreshing) { reset(); return; }
      start = null;
      const requested = page;
      refreshing = requested;
      indicator.style.setProperty('--pull-y', '40px');
      indicator.classList.add('refreshing');
      label.textContent = '正在刷新';
      try { await refresh(requested); }
      catch (error) { if (page === requested) UI.toast(error.message || String(error)); }
      finally { refreshing = null; if (page === requested) reset(); }
    }, { passive:true });
  }
  return { install, update };
})();

'use strict';
(() => {
  let next = 0;
  const pending = new Map();
  let composerActive = false;
  function syncEditor() {
    const active = document.visibilityState === 'visible' && Boolean(window.MobileComposer?.acceptsPaste());
    if (active !== composerActive) {
      composerActive = active;
      window.AndroidPipe?.composerFocus?.(active);
    }
  }
  document.addEventListener('focusin', syncEditor, true);
  document.addEventListener('focusout', () => Promise.resolve().then(syncEditor), true);
  document.addEventListener('visibilitychange', syncEditor);
  Object.defineProperty(window, 'FaxNative', {value: Object.freeze({
    call(op, args = {}) {
      return new Promise((resolve, reject) => {
        const id = ++next;
        pending.set(id, {resolve, reject});
        try { window.AndroidPipe.post(JSON.stringify({id, op, args})); }
        catch (err) { pending.delete(id); reject(err); }
      });
    },
    reply(raw) {
      const msg = JSON.parse(raw);
      const call = pending.get(msg.id);
      if (!call) return;
      pending.delete(msg.id);
      if (msg.error) call.reject(new Error(msg.error));
      else call.resolve(msg.value);
    }
  })});
})();

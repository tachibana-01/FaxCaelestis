(() => {
  if (window.top !== window || location.origin !== 'https://faxcaelestis.invalid') return;
  const web = window.chrome.webview;
  const waiting = new Map();
  let sequence = 0;
  web.addEventListener('message', ({data}) => {
    if (data.type === 'searchQuery' || data.type === 'locate') {
      const search = data.type === 'searchQuery';
      window.dispatchEvent(new CustomEvent(search ? 'faxsearchquery' : 'faxlocate', {
        detail: search ? { query: data.query } : { path: data.path },
      }));
      return;
    }
    if (data.type === 'changed') {
      window.dispatchEvent(new CustomEvent('faxchanged', {detail: {op: data.op}}));
      return;
    }
    if (data.type === 'dragStatus') {
      window.dispatchEvent(new CustomEvent('faxdragstatus', {detail: data.message}));
      return;
    }
    if (data.type !== 'reply') return;
    const entry = waiting.get(data.id);
    if (!entry) return;
    waiting.delete(data.id);
    if (data.error) entry.reject(new Error(data.error));
    else entry.resolve(data.value);
  });
  function request(op, args, files) {
      const id = ++sequence;
      return new Promise((resolve, reject) => {
        waiting.set(id, {resolve, reject});
        try {
          const message = {type:'rpc', id, op, args};
          if (files) web.postMessageWithAdditionalObjects(message, files);
          else web.postMessage(message);
        }
        catch (error) { waiting.delete(id); reject(error); }
      });
  }
  window.FaxNative = Object.freeze({
    call: (op, args = {}) => request(op, args),
    registerDropped: files => request('registerDropped', {}, files)
  });
})();

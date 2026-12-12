'use strict';

// Directory responses are owned by endpoint and logical path. Late replies can
// therefore never populate a different device or a different navigation target.
window.LiveRA = (() => {
  const directories = new Map();
  const peers = [];
  const local = { id: '', name: '', address: '' };
  const policy = { password: false, whiteOnly: false };
  const settings = { destination: '', background: true };
  let interfaces = [], frame = 0;
  const keyOf = (peer, path) => JSON.stringify([peer, path]);
  function notify() {
    if (!frame) frame = requestAnimationFrame(() => {
      frame = 0;
      window.dispatchEvent(new Event('faxdirectory'));
    });
  }
  function call(op, args = {}) {
    if (!window.FaxNative?.call) return Promise.reject(Error('需要从 FaxCaelestis Windows 应用打开。'));
    return window.FaxNative.call(op, args);
  }
  const kinds = new Set(['file','folder','text','image','code','zip','video']);
  function adapt(peer, row, path) {
    if (!row || typeof row.name !== 'string' || !row.name || /[/\\\x00-\x1f]/.test(row.name) ||
        row.name === '.' || row.name === '..' || row.id !== (path ? path + '/' : '') + row.name)
      throw Error('对端返回了无效的资源位置');
    const item = {
      id: row.id, name: row.name, type: kinds.has(row.kind) ? row.kind : 'file', size: Number.isSafeInteger(row.size) && row.size >= 0 ? row.size : null,
      created: row.created, date: row.modified, invalid: row.available === false,
      sourcePath: peer === 'local' ? row.sourcePath : undefined, temp: Boolean(row.temporary),
    };
    if (item.type === 'folder') Object.defineProperty(item, 'children', {
      get: () => directory(peer, item.id).rows,
    });
    return item;
  }
  function directory(peer, path = '') {
    const key = keyOf(peer, path);
    let entry = directories.get(key);
    if (!entry) {
      entry = {peer,path,rows:[],files:[],clips:[],status:'loading',error:'',version:0,signature:''};
      directories.set(key, entry);
      reload(peer, path);
    }
    return entry;
  }
  function reload(peer, path = '', force = false) {
    const entry = directories.get(keyOf(peer,path));
    if (!entry) return directory(peer,path).pending;
    if (entry.pending && !force) return entry.pending;
    const version = ++entry.version;
    entry.pending = (async () => {
      const prev = entry.status;
      entry.checked = Date.now();
      try {
        const rows = (await call('list', {peer,path})) || [];
        if (version !== entry.version) return;
        if (!Array.isArray(rows)) throw Error('目录返回格式错误');
        const signature = JSON.stringify(rows);
        entry.status = 'ready';
        entry.error = '';
        if (prev !== 'ready' || signature !== entry.signature) {
          entry.rows = rows.map(row => adapt(peer,row,path));
          entry.files = path ? entry.rows : entry.rows.filter(item=>!item.temp);
          entry.clips = path ? [] : entry.rows.filter(item=>item.temp);
          entry.signature = signature;
          notify();
        }
      } catch (e) {
        if (version !== entry.version) return;
        const changed = prev !== 'error' || entry.error !== e.message;
        entry.status = 'error';
        entry.error = e.message || String(e);
        entry.rows = []; entry.files = []; entry.clips = [];
        entry.signature = '';
        if (changed) { window.MediaPreviews?.clear(); notify(); }
      } finally {
        if (version === entry.version) entry.pending = null;
      }
    })();
    return entry.pending;
  }
  function drop(peer) {
    let removed = false;
    for (const [key,entry] of directories) if (entry.peer === peer) {
      entry.version++;
      directories.delete(key);
      removed = true;
    }
    if (removed) window.MediaPreviews?.clear();
  }
  function snapshot(value) {
    Object.assign(local, value.local);
    Object.assign(policy, value.policy);
    interfaces = value.interfaces || [];
    const previous = new Map(peers.map(p => [p.id,p]));
    const next = (value.peers || []).map(p=>{
      const old = previous.get(p.id) || {};
      if ((old.online && !p.online) || (old.outbound === 'allowed' && p.outbound !== 'allowed')) drop(p.id);
      previous.delete(p.id);
      return Object.assign(old, p, {list:p.list || 'none',alias:p.alias || ''});
    });
    for (const id of previous.keys()) drop(id);
    peers.splice(0, peers.length, ...next);
  }
  const byId = (peer, id) => directory(peer,id.split('/').slice(0,-1).join('/'));
  async function resolveItems(peer, ids) {
    const parents = new Map();
    for (const id of ids) {
      const path = id.split('/').slice(0,-1).join('/');
      if (!parents.has(path)) parents.set(path, reload(peer,path));
    }
    await Promise.all(parents.values());
    return ids.map(id=>byId(peer,id).rows.find(r=>r.id===id && !r.invalid)).filter(Boolean);
  }
  return {peers,local,policy,settings,call,snapshot,directory,reload,resolveItems,drop,get interfaces(){return interfaces;}};
})();

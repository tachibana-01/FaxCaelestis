'use strict';

window.FileSearch = (() => {
  let page, input, status, results, stopButton;
  let current, draft = '';
  const icons = { folder:'folder', image:'image', video:'video', text:'file', code:'code', zip:'archive' };
  const allowed = (id) => id === 'local' || FX.peers.some(p => p.id === id && p.online && p.outbound === 'allowed');
  const device = (id) => id === 'local' ? '本机开放区' : FX.deviceLabel(id);

  function cancel(group) {
    if (group.request) {
      FX.call('cancelSearch', {searchId:group.request}).catch(() => {});
      group.request = null;
    }
  }
  function clear() {
    if (current) for (const group of current.groups.values()) cancel(group);
    current = null;
    results?.replaceChildren();
    if (page) updateStatus();
  }
  function updateStatus() {
    if (!current) {
      stopButton.hidden = true;
      status.textContent = draft.trim() ? '按 Enter 开始搜索。' : '可搜索本机开放区和已获授权的在线设备，包括子目录。';
      return;
    }
    let hits = 0, pending = 0;
    for (const g of current.groups.values()) {
      hits += g.count;
      if (g.state === 'waiting' || g.state === 'running') pending++;
    }
    stopButton.hidden = pending === 0;
    const summary = [hits + ' 项匹配'];
    if (pending) summary.push(pending + ' 台设备正在搜索');
    if (current.stopped) summary.push('已停止搜索');
    const offline = FX.peers.filter(p => !p.online).length;
    const restricted = FX.peers.filter(p => p.online && p.outbound !== 'allowed').length;
    if (offline) summary.push(offline + ' 台离线');
    if (restricted) summary.push(restricted + ' 台未获访问权限');
    if (FX.peers.some(p => allowed(p.id) && !current.groups.has(p.id))) summary.push('设备范围已变化，可重新搜索');
    const message = summary.join(' · ');
    if (status.textContent !== message) status.textContent = message;
  }
  function addGroup(id) {
    const section = document.createElement('section');
    section.className = 'search-group';
    section.dataset.searchPeer = id;
    section.innerHTML = '<h2>' + FX.icon('desktop', 16) +
      '<span></span><small></small></h2><div class="search-matches"></div>';
    const heading = section.querySelector('h2 span');
    heading.id = 'search-device-' + id;
    section.setAttribute('aria-labelledby', heading.id);
    heading.id = 'search-heading-' + id;
    heading.textContent = heading.title = device(id);
    section.setAttribute('aria-labelledby', heading.id);
    results.append(section);
    const body = section.querySelector('.search-matches');
    body.textContent = '等待搜索…';
    return {id, section, heading, body, count:0, state:'waiting', request:null};
  }
  function showMatches(group, response) {
    const items = response.items || [];
    group.count = items.length;
    group.section.querySelector('small').textContent = items.length + ' 项';
    group.body.replaceChildren();
    if (!items.length) group.body.textContent = response.truncated ? '' : '没有匹配的资源。';
    const fragment = document.createDocumentFragment();
    for (const item of items) {
      const separator = item.id.lastIndexOf('/');
      const parent = separator < 0 ? '开放区' : '开放区 / ' + item.id.slice(0,separator).split('/').join(' / ');
      const row = document.createElement('button');
      row.type = 'button';
      row.className = 'search-match';
      row.dataset.path = item.id;
      row.setAttribute('aria-describedby', group.heading.id);
      row.title = '在资源窗口中定位\n' + parent + ' / ' + item.name;
      row.innerHTML = FX.icon(icons[item.kind] || 'file', 18) +
        '<span class="search-name">' + FX.esc(item.name) + '</span><span class="search-path">' + FX.esc(parent) + '</span>';
      fragment.append(row);
    }
    if (response.truncated) {
      const note = document.createElement('p');
      note.textContent = '仅显示部分结果，或有目录未能搜索。';
      fragment.append(note);
    }
    group.body.append(fragment);
  }
  function reconcile() {
    if (!current) return;
    for (const [id,g] of current.groups) {
      if (!allowed(id)) {
        current.groups.delete(id);
        cancel(g);
        g.section.remove();
      } else if (g.heading.textContent !== device(id)) {
        g.heading.textContent = g.heading.title = device(id);
      }
    }
    updateStatus();
  }
  async function searchGroup(job, group) {
    if (!allowed(group.id) || group.state !== 'waiting') return;
    group.state = 'running';
    group.body.textContent = '正在搜索…';
    const request = group.request = crypto.randomUUID();
    try {
      const response = await FX.call('search', {peer:group.id, query:job.query, searchId:request});
      if (current === job && group.request === request && allowed(group.id)) showMatches(group,response);
    } catch (e) {
      if (current === job && group.request === request) group.body.textContent = e.message || '无法搜索此设备。';
    } finally {
      if (current === job && group.request === request) {
        group.request = null;
        group.state = 'done';
        reconcile();
      }
    }
  }
  function submit(value) {
    draft = value;
    input.value = value;
    clear();
    const query = value.trim();
    if (!query) return;
    const job = current = {query, groups:new Map(), stopped:false};
    const ids = ['local', ...FX.peers.filter(p => allowed(p.id)).map(p => p.id)
      .sort((a,b) => device(a).localeCompare(device(b), 'zh-CN', {numeric:true}))];
    for (const id of ids) job.groups.set(id, addGroup(id));
    updateStatus();
    const remaining = job.groups.values();
    async function worker() {
      for (const group of remaining) {
        if (current !== job || job.stopped) return;
        await searchGroup(job, group);
      }
    }
    for (let i=0; i<Math.min(3,ids.length); i++) FX.run(worker());
  }
  function stop() {
    if (!current) return;
    current.stopped = true;
    for (const group of current.groups.values()) {
      if (group.state === 'done') continue;
      cancel(group);
      group.state = 'stopped';
      group.body.textContent = '已停止搜索。';
    }
    updateStatus();
    input.focus();
  }
  function mount(content) {
    if (page?.isConnected) { reconcile(); return; }
    content.innerHTML = '<section class="resource-search"><h1>文件搜索</h1>' +
      '<form role="search"><label>' + FX.icon('search',17) +
      '<input type="search" aria-label="文件或资源名称" placeholder="文件或资源名称" autocomplete="off" maxlength="256"></label>' +
      '<button class="btn" type="submit">搜索</button><button class="btn" data-search-stop type="button" hidden>停止</button></form>' +
      '<p class="search-status" role="status"></p><div class="search-groups"></div></section>';
    page = content.firstElementChild;
    input = page.querySelector('input');
    status = page.querySelector('.search-status');
    results = page.querySelector('.search-groups');
    stopButton = page.querySelector('[data-search-stop]');
    input.value = draft;
    input.oninput = () => { draft = input.value; clear(); };
    page.querySelector('form').onsubmit = e => { e.preventDefault(); submit(input.value); };
    page.onkeydown = e => {
      if (e.key === 'F3' || (e.ctrlKey && e.key.toLowerCase() === 'f')) {
        e.preventDefault();
        input.focus();
        input.select();
      } else if (e.key === 'F5') {
        e.preventDefault();
        submit(input.value);
      }
    };
    stopButton.onclick = stop;
    results.onclick = e => {
      const row = e.target.closest('button[data-path]');
      if (!row) return;
      const peer = row.closest('[data-search-peer]').dataset.searchPeer;
      if (current?.groups.has(peer) && allowed(peer)) FX.run(FX.call('locateResource',{peer,path:row.dataset.path}));
    };
    updateStatus();
    input.focus();
  }
  window.addEventListener('faxsearchquery', e => {
    if (page?.isConnected && typeof e.detail?.query === 'string') {
      submit(e.detail.query);
      input.focus();
    }
  });
  window.addEventListener('faxchanged', e => {
    if (!current || !['register','remove','temp'].includes(e.detail?.op)) return;
    const local = current.groups.get('local');
    cancel(local);
    local.count = 0;
    local.state = 'done';
    local.section.querySelector('small').textContent = '';
    local.body.textContent = '本机开放区已变化，重新搜索可查看最新结果。';
    updateStatus();
  });
  window.addEventListener('pagehide', clear);
  return { mount, clear };
})();

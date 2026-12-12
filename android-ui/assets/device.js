window.MobileDevices = (function () {
  'use strict';
  const h = (s) => UI.esc(s),
    icon = (k, s) => UI.icon(k, s);
  const routes = (id) => UI.go({ page: 'resources', peer: id, path: '' });
  const rule = {
    allowed: '允许访问',
    password: '需要密码',
    denied: '已拒绝',
    whitelist: '仅限白名单',
    'whitelist-only': '仅限白名单',
  };
  const job = { version: 0, ids: new Set(), results: new Map(), query: '', busy: false };
  let openRow, pressTimer;
  function art(platform) {
    if (!platform) return '<span class="art">' + icon('link', 25) + '</span>';
    const phone = platform === 'android' || platform === 'ios';
    const body = phone
      ? '<rect x="11" y="3" width="22" height="36" rx="4" fill="#385679"/><rect x="13" y="5" width="18" height="31" rx="2" fill="#dceaff"/><path d="m13 31 18-20v25H13z" fill="#a9cbec"/><path d="M19 5h6" stroke="#385679" stroke-width="2"/><circle cx="22" cy="37.6" r=".8" fill="white"/>'
      : '<rect x="3" y="5" width="38" height="27" rx="2.5" fill="#41556b"/><rect x="5" y="7" width="34" height="22" rx="1" fill="#d2e5f3"/><path d="m5 25 11-9 7 6 9-10 7 7v10H5z" fill="#87b6da"/><path d="m5 28 10-7 8 4 9-5 7 3v6H5z" fill="#557ea2"/><path d="M19 32h6v4l6 1v2H13v-2l6-1z" fill="#61768b"/>';
    return `<span class="art ${phone ? 'phone' : ''}"><svg viewBox="0 0 44 42" class="dev-art" aria-hidden="true">${body}</svg></span>`;
  }
  function status(p) {
    return `<span class="badge ${p.online ? 'online' : ''}">${p.online ? '<i class="dot"></i>在线' : '离线'}</span>`;
  }
  function actions(p) {
    const toggle = (list) => UI.setList(p.id, p.list === list ? '' : list);
    return [
      {
        label: p.pinOrder ? '取消置顶' : '置顶',
        key: 'pin',
        icon: 'pin',
        run: () => UI.mutate('setPinned', { id: p.id, pinned: !p.pinOrder }),
      },
      {
        label: p.list === 'white' ? '移出白名单' : '白名单',
        key: 'white',
        icon: 'shield',
        run: () => toggle('white'),
      },
      {
        label: p.list === 'black' ? '移出黑名单' : '黑名单',
        key: 'black',
        icon: 'lock',
        run: () => toggle('black'),
      },
      {
        label: '重命名',
        key: 'alias',
        icon: 'edit',
        run: () =>
          UI.prompt(
            '本机备注',
            p.alias || '',
            (alias) => UI.mutate('alias', { id: p.id, alias: alias.trim() }),
            { message: '留空即可恢复设备原名。' },
          ),
      },
    ];
  }
  function menu(id) {
    const p = UI.device(id);
    if (!p) return;
    UI.sheet(UI.name(id), [
      { label: '设备信息', icon: 'info', run: () => UI.go({ page: 'info', peer: id }) },
      ...actions(p),
    ]);
  }
  function row(p) {
    const subs = [p.type, p.alias ? p.name : '', p.pinOrder ? '已置顶' : ''].filter(Boolean).join(' · ');
    return `<div class="peer-wrap" data-peer="${h(p.id)}"><div class="swipe-actions" aria-hidden="true">${actions(
      p,
    )
      .map(
        (a) =>
          `<button class="sw-${a.key}" data-action="${a.key}" tabindex="-1" aria-label="${h(a.label)}">${icon(a.icon, 17)}${h(a.label)}</button>`,
      )
      .join(
        '',
      )}</div><button class="peer-face" aria-label="${h(UI.name(p.id))}，${p.online ? '在线' : '离线'}">${art(p.platform)}<span class="card-text"><span class="device-line"><strong class="device-name">${h(UI.name(p.id))}</strong>${status(p)}</span><small>${h(subs)}</small></span><span class="peer-end">${icon(p.pinOrder ? 'pin' : 'right', 15)}</span></button></div>`;
  }
  function blank(glyph, title, text, action = '') {
    return `<div class="blank">${icon(glyph, 27)}<b>${h(title)}</b>${h(text)}${action}</div>`;
  }
  function home() {
    const { state } = UI;
    const peers = [...state.peers].sort(
      (a, b) =>
        b.pinOrder - a.pinOrder ||
        Number(b.online) - Number(a.online) ||
        UI.name(a.id).localeCompare(UI.name(b.id), 'zh-CN'),
    );
    return `<section class="home"><button class="local-card" data-local>${art('android')}<span class="card-text"><strong>本机开放区</strong><small>${h(state.local.name)}</small><span class="local-desc"><i class="dot" ${state.ready ? '' : 'hidden'}></i>${state.ready ? '管理已开放的文件与资源' : '正在连接设备服务'}</span></span>${icon('right', 18)}</button><button class="jump" data-search>${icon('search', 18)}搜索设备或文件</button><div class="group-head"><h2>外部设备</h2><small>${peers.filter(p => p.online).length} / ${peers.length} 在线</small><button class="icon-btn" data-network aria-label="设备连接">${icon('wifi', 17)}</button></div>${state.error ? '<p class="error-note">' + h(state.error) + '</p>' : ''}<div class="group">${peers.length ? peers.map(row).join('') : blank('wifi', state.ready ? '正在发现附近设备' : '正在启动', '同一局域网中运行 FaxCaelestis 的设备会出现在这里。', '<br><button class="btn" data-network>查看连接信息</button>')}</div></section>`;
  }
  function info(r) {
    const p = UI.device(r.peer);
    if (!p) return UI.header('设备信息') + blank('info', '设备记录已清除', '返回设备页继续。');
    const attr = (n, value) =>
      `<div class="info-row"><span>${h(n)}</span><span>${h(value || '—')}</span></div>`;
    return (
      UI.header('设备信息') +
      `<section class="info-wrap"><h2>${h(UI.name(p.id))}</h2><div class="group">${attr('设备原名', p.name)}${attr('本机备注', p.alias)}${attr('设备类型', p.type)}${attr('状态', p.online ? '在线' : '离线')}${attr('TP ID', p.id)}${attr('已知通信方式', (p.media || []).join('、'))}${attr('连接地址', p.address)}</div><h2>访问方向</h2><div class="group">${attr('对方访问我的开放区', rule[p.inbound])}${attr('我访问对方的开放区', p.online ? rule[p.outbound] : '设备离线')}</div><h2>管理设备</h2><div class="group">${actions(
        p,
      )
        .map(
          (a) =>
            `<button class="info-action" data-manage="${a.key}">${icon(a.icon, 18)}${h(a.label)}</button>`,
        )
        .join('')}</div></section>`
    );
  }
  function resetRow() {
    if (openRow) {
      const face = openRow.querySelector('.peer-face');
      if (face) face.style.transform = '';
      expose(openRow, false);
    }
    openRow = null;
  }
  function expose(w, on) {
    const a = w.querySelector('.swipe-actions');
    a.setAttribute('aria-hidden', String(!on));
    a.querySelectorAll('button').forEach((b) => (b.tabIndex = on ? 0 : -1));
  }
  function bindRows(root) {
    root.querySelectorAll('[data-peer]').forEach((w) => {
      const face = w.querySelector('.peer-face'),
        actionsBox = w.querySelector('.swipe-actions'),
        id = w.dataset.peer;
      let sx,
        sy,
        start,
        pan = false,
        navigable = true,
        canceled = false;
      face.onpointerdown = (e) => {
        clearTimeout(pressTimer);
        if (e.button !== 0) return;
        if (openRow && openRow !== w) resetRow();
        sx = e.clientX;
        sy = e.clientY;
        start = openRow === w ? -actionsBox.offsetWidth : 0;
        pan = false;
        navigable = true;
        canceled = false;
        pressTimer = setTimeout(() => {
          navigable = false;
          canceled = true;
          resetRow();
          menu(id);
        }, 540);
      };
      face.onpointermove = (e) => {
        if (sx == null || canceled) return;
        const dx = e.clientX - sx,
          dy = e.clientY - sy;
        if (Math.max(Math.abs(dx), Math.abs(dy)) > 7) clearTimeout(pressTimer);
        if (!pan && Math.abs(dy) > 10 && Math.abs(dy) >= Math.abs(dx)) {
          canceled = true;
          return;
        }
        if (!pan && Math.abs(dx) > 9 && Math.abs(dx) > Math.abs(dy) * 1.2) {
          pan = true;
          navigable = false;
          face.setPointerCapture(e.pointerId);
          face.style.transition = 'none';
        }
        if (pan)
          face.style.transform = `translateX(${Math.max(-actionsBox.offsetWidth, Math.min(0, start + dx))}px)`;
      };
      face.onpointerup = (e) => {
        clearTimeout(pressTimer);
        if (pan) {
          const on = start === 0 ? e.clientX - sx < -30 : e.clientX - sx < 30;
          face.style.transition = '';
          face.style.transform = on ? `translateX(-${actionsBox.offsetWidth}px)` : '';
          openRow = on ? w : null;
          expose(w, on);
        }
        sx = null;
      };
      face.onpointercancel = () => {
        clearTimeout(pressTimer);
        sx = null;
        face.style.transition = '';
        if (pan) {
          resetRow();
          face.style.transform = '';
        }
      };
      face.onclick = () => {
        if (!navigable) {
          navigable = true;
          return;
        }
        if (openRow === w) {
          resetRow();
          return;
        }
        routes(id);
      };
      face.oncontextmenu = (e) => {
        e.preventDefault();
        clearTimeout(pressTimer);
        navigable = false;
        menu(id);
      };
      actionsBox.onclick = (e) => {
        const a = e.target.closest('[data-action]');
        if (!a) return;
        const p = UI.device(id);
        resetRow();
        if (p) UI.run(actions(p).find((v) => v.key === a.dataset.action).run);
      };
    });
  }
  function leaveSearch() {
    job.version++;
    for (const id of job.ids) UI.call('cancelSearch', { searchId: id }).catch(() => {});
    job.ids.clear();
    job.results.clear();
    job.query = '';
    job.busy = false;
  }
  function prune() {
    for (const id of job.results.keys()) if (!UI.canRead(id)) job.results.delete(id);
  }
  function deviceHits(query) {
    const q = query.trim().toLocaleLowerCase();
    return UI.state.peers
      .filter((p) => [p.name, p.alias].some((n) => n?.toLocaleLowerCase().includes(q)))
      .sort((a, b) => UI.name(a.id).localeCompare(UI.name(b.id), 'zh-CN'));
  }
  function results(r) {
    if (r.mode !== 'files') {
      const hits = deviceHits(r.query || '');
      return hits.length
        ? '<div class="group">' + hits.map(row).join('') + '</div>'
        : blank('search', '没有匹配的设备', '可输入设备原名或本机备注。');
    }
    if (!job.query) return blank('search', '按名称查找资源', '搜索本机和可访问设备的开放区，包括子目录。');
    const groups = [...job.results]
      .filter(([id]) => UI.canRead(id))
      .sort(([a], [b]) => (a === 'local' ? -1 : b === 'local' ? 1 : UI.name(a).localeCompare(UI.name(b))));
    let body = groups
      .map(([id, v]) => {
        if (!v.items?.length && !v.error && !v.truncated) return '';
        return `<h2>${h(UI.name(id))}${v.items?.length ? ' · ' + v.items.length + ' 项' : ''}</h2><div class="group">${(v.items || []).map((x) => `<button class="result" data-found="${h(x.id)}" data-owner="${h(id)}">${icon(x.kind, 22)}<span><b class="result-name">${h(x.name)}</b><small>${h(x.id.includes('/') ? '开放区 / ' + x.id.slice(0, x.id.lastIndexOf('/')).split('/').join(' / ') : '开放区根目录')}</small></span></button>`).join('')}${v.error ? '<p class="blank">' + h(v.error) + '</p>' : ''}${v.truncated ? '<p class="blank">仅显示部分结果，可缩小关键词范围。</p>' : ''}</div>`;
      })
      .join('');
    if (job.busy) body += '<p class="blank" role="status">正在搜索开放区…</p>';
    return body || blank('search', '没有匹配的资源', '试试文件名中的其他字词。');
  }
  function updateResults(r) {
    const box = document.querySelector('[data-results]');
    if (!box || r.page !== 'search') return;
    box.innerHTML = results(r);
    bindRows(box);
    box.onclick = (e) => {
      const el = e.target.closest('[data-found]');
      if (!el) return;
      const id = el.dataset.found,
        peer = el.dataset.owner;
      if (UI.canRead(peer))
        UI.go({
          page: 'resources',
          peer,
          path: id.includes('/') ? id.slice(0, id.lastIndexOf('/')) : '',
          select: id,
        });
    };
  }
  async function findFiles(r) {
    leaveSearch();
    const q = (r.query || '').trim();
    if (!q) {
      updateResults(r);
      return;
    }
    job.query = q;
    job.busy = true;
    const generation = job.version,
      peers = ['local', ...UI.state.peers.filter((p) => UI.canRead(p.id)).map((p) => p.id)];
    updateResults(r);
    async function worker() {
      while (peers.length && generation === job.version) {
        const id = peers.shift();
        if (!UI.canRead(id)) continue;
        const requestId = 'mobile-' + generation + '-' + id;
        job.ids.add(requestId);
        try {
          const v = await UI.call('search', { peer: id, query: q, searchId: requestId });
          if (generation === job.version && UI.canRead(id)) job.results.set(id, v);
        } catch (e) {
          if (generation === job.version && UI.canRead(id))
            job.results.set(id, { error: e.message || String(e) });
        } finally {
          job.ids.delete(requestId);
        }
        if (generation === job.version) updateResults(r);
      }
    }
    await Promise.all(Array.from({ length: Math.min(3, peers.length) }, worker));
    if (generation === job.version) {
      job.busy = false;
      updateResults(r);
    }
  }
  function search(r) {
    return `<div class="search-head"><button class="icon-btn" data-back aria-label="返回">${icon('back', 22)}</button><form class="search-input" data-search-form>${icon('search', 17)}<input type="search" enterkeyhint="search" aria-label="搜索设备或文件" placeholder="搜索设备或文件" value="${h(r.query || '')}"></form>${r.mode === 'files' ? '<button class="search-run" data-run>搜索</button>' : ''}</div><div class="segments"><button data-mode="devices" class="${r.mode === 'files' ? '' : 'on'}">设备</button><button data-mode="files" class="${r.mode === 'files' ? 'on' : ''}">文件</button></div><div class="search-body" data-results></div>`;
  }
  function bind(r) {
    openRow = null;
    clearTimeout(pressTimer);
    const main = document.getElementById('main');
    if (r.page === 'search') {
      const input = main.querySelector('input');
      input.oninput = () => {
        r.query = input.value;
        leaveSearch();
        updateResults(r);
      };
      const submit = () => {
        input.blur();
        if (r.mode === 'files') UI.run(() => findFiles(r));
      };
      main.querySelector('form').onsubmit = (e) => {
        e.preventDefault();
        submit();
      };
      if (main.querySelector('[data-run]')) main.querySelector('[data-run]').onclick = submit;
      main.querySelectorAll('[data-mode]').forEach(
        (b) =>
          (b.onclick = () => {
            leaveSearch();
            r.mode = b.dataset.mode;
            UI.render();
            if (r.mode === 'files' && r.query?.trim()) UI.run(() => findFiles(r));
          }),
      );
      updateResults(r);
      if (!r.entered) {
        r.entered = true;
        input.focus();
      }
      return;
    }
    if (r.page === 'info') {
      main.querySelectorAll('[data-manage]').forEach(
        (b) =>
          (b.onclick = () => {
            const p = UI.device(r.peer);
            if (p) UI.run(actions(p).find((x) => x.key === b.dataset.manage).run);
          }),
      );
      return;
    }
    main.querySelector('[data-local]').onclick = () => routes('local');
    main.querySelector('[data-search]').onclick = () => UI.go({ page: 'search', query: '', mode: 'devices' });
    main
      .querySelectorAll('[data-network]')
      .forEach((b) => (b.onclick = () => UI.go({ page: 'settings', panel: 'network' })));
    bindRows(main);
  }
  return {
    render: (r) => (r.page === 'search' ? search(r) : r.page === 'info' ? info(r) : home()),
    bind,
    menu,
    leaveSearch,
    prune,
    updateResults,
  };
})();

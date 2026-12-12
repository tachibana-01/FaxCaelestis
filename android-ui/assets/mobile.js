(function () {
  'use strict';
  const main = document.getElementById('main'),
    nav = document.getElementById('tabs'),
    overlay = document.getElementById('overlay');
  const roots = [
    ['devices', '设备', 'desktop'],
    ['transfers', '传输', 'transfer'],
    ['access', '访问权限', 'shield'],
    ['settings', '设置', 'settings'],
  ];
  const model = new URLSearchParams(location.search).get('model') || 'Android';
  const state = {
    local: { name: model },
    peers: [],
    interfaces: [],
    tasks: [],
    policy: { mode: 'free', hasPassword: false },
    settings: { destination: '' },
    ready: false,
    error: '',
  };
  const history = [{ page: 'devices' }];
  let toastTimer,
    refreshing,
    snapshotKey = '',
    tasksKey = '',
    foreground = true;
  const route = () => history[history.length - 1];
  const esc = (value) =>
    String(value ?? '').replace(
      /[&<>"']/g,
      (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c],
    );
  const aliases = {
    phone: 'phone',
    chevron: 'right',
    plus: 'add',
    close: 'x',
    ban: 'lock',
    rename: 'edit',
    search: 'search',
    checklist: 'list',
    clipboard: 'clip',
    filter: 'sort',
    arrowLeft: 'back',
    device: 'desktop',
    unpin: 'pin',
    save: 'download',
  };
  function icon(key, size = 20) {
    if (key === 'phone')
      return `<svg class="ico" width="${Number(size)}" height="${Number(size)}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><rect x="6" y="2" width="12" height="20" rx="2.8"/><path d="M10 5h4m-3 14h2"/></svg>`;
    return FxIcon(aliases[key] || key, size);
  }
  function toast(value) {
    const el = document.getElementById('toast');
    el.textContent = value;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => (el.textContent = ''), 3000);
  }
  const run = (fn) =>
    Promise.resolve()
      .then(fn)
      .catch((e) => toast(e.message || String(e)));
  function closeSheet() {
    overlay.replaceChildren();
  }
  function dialog(title, body) {
    overlay.innerHTML =
      '<div class="shade"><section class="sheet-box" role="dialog" aria-modal="true"><div class="handle"></div><h2>' +
      esc(title) +
      '</h2>' +
      body +
      '</section></div>';
    overlay.firstChild.onclick = (e) => {
      if (e.target === overlay.firstChild) closeSheet();
    };
    return overlay.querySelector('.sheet-box');
  }
  function sheet(title, choices) {
    dialog(
      title,
      choices
        .map(
          (a, i) =>
            `<button class="sheet-choice ${a.danger ? 'danger' : ''}" data-choice="${i}" ${a.disabled ? 'disabled' : ''}>${a.icon ? icon(a.icon) : ''}${esc(a.label)}</button>`,
        )
        .join('') + '<button class="sheet-end" data-dismiss>取消</button>',
    );
    overlay.querySelector('[data-dismiss]').onclick = closeSheet;
    overlay.querySelectorAll('[data-choice]').forEach(
      (btn) =>
        (btn.onclick = () => {
          const a = choices[Number(btn.dataset.choice)];
          closeSheet();
          if (a.run) run(a.run);
        }),
    );
  }
  function prompt(title, value, callback, opts = {}) {
    const field =
      opts.type === 'password'
        ? '<input type="password" autocomplete="off">'
        : opts.multiline || title.includes('临时文字')
          ? '<textarea rows="5"></textarea>'
          : '<input type="text" autocomplete="off">';
    dialog(
      title,
      (opts.message ? '<p>' + esc(opts.message) + '</p>' : '') +
        `<form>${field}<div class="sheet-buttons"><button type="button" class="sheet-end">取消</button><button class="sheet-end sheet-submit" type="submit">确定</button></div></form>`,
    );
    const input = overlay.querySelector('input,textarea');
    input.value = value || '';
    input.setAttribute('aria-label', opts.label || title);
    overlay.querySelector('[type=button]').onclick = closeSheet;
    overlay.querySelector('form').onsubmit = (e) => {
      e.preventDefault();
      const v = input.value;
      closeSheet();
      run(() => callback(v));
    };
    input.focus();
  }
  function confirm(title, message, callback) {
    dialog(
      title,
      `<p>${esc(message)}</p><div class="sheet-buttons"><button class="sheet-end">取消</button><button class="sheet-end sheet-submit">确认</button></div>`,
    );
    const [no, yes] = overlay.querySelectorAll('button');
    no.onclick = closeSheet;
    yes.onclick = () => {
      closeSheet();
      run(callback);
    };
  }
  const device = (id) => (id === 'local' ? state.local : state.peers.find((p) => p.id === id));
  const name = (id) => (id === 'local' ? '本机开放区' : device(id)?.alias || device(id)?.name || id);
  const canRead = (id) => id === 'local' || Boolean(device(id)?.online && device(id)?.outbound === 'allowed');
  const call = (op, args = {}) => window.FaxNative.call(op, args);
  function header(title, back = true, action = '') {
    return (
      '<header class="page-head">' +
      (back ? '<button class="icon-btn" data-back aria-label="返回">' + icon('back') + '</button>' : '') +
      '<h1>' +
      esc(title) +
      '</h1>' +
      action +
      '</header>'
    );
  }
  function go(next, reset = false) {
    if (route().page === 'search' && next.page !== 'search') MobileDevices.leaveSearch();
    route().scroll = main.scrollTop;
    if (reset) history.splice(0, history.length, { page: next.page });
    else history.push(next);
    closeSheet();
    render();
    main.scrollTop = next.scroll || 0;
    if (reset && (next.page === 'transfers' || next.page === 'settings')) refresh(true);
  }
  function back() {
    if (overlay.firstChild) {
      closeSheet();
      return true;
    }
    const r = route();
    if (r.page === 'resources' && MobileRA.back(r)) return true;
    if (['transfers', 'access', 'settings'].includes(r.page) && MobileSecondary.back?.(r)) return true;
    if (history.length > 1) {
      if (r.page === 'search') MobileDevices.leaveSearch();
      history.pop();
      render();
      main.scrollTop = route().scroll || 0;
      return true;
    }
    if (r.page !== 'devices') {
      go({ page: 'devices' }, true);
      return true;
    }
    return false;
  }
  function render() {
    const r = route(),
      isRoot = roots.some(([p]) => p === r.page) && !r.panel && !r.taskId;
    if (r.page !== 'resources') MobileRA.leave();
    if (r.page === 'resources') {
      main.innerHTML = MobileRA.render(r);
      MobileRA.afterRender(r);
    } else if (['transfers', 'access', 'settings'].includes(r.page)) {
      main.innerHTML = MobileSecondary.render(r);
      MobileSecondary.afterRender(r);
    } else {
      main.innerHTML = MobileDevices.render(r);
      MobileDevices.bind(r);
    }
    main.querySelectorAll('[data-back]').forEach((b) => (b.onclick = back));
    MobileComposer.update(r);
    MobilePull.update(r);
    nav.hidden = !isRoot;
    nav.innerHTML = roots
      .map(
        ([p, label, glyph]) =>
          `<button data-tab="${p}" class="${r.page === p ? 'active' : ''}" aria-current="${r.page === p ? 'page' : 'false'}"><i>${icon(glyph, 21)}</i><span>${label}</span></button>`,
      )
      .join('');
  }
  nav.onclick = (e) => {
    const t = e.target.closest('[data-tab]');
    if (t && t.dataset.tab !== route().page) go({ page: t.dataset.tab }, true);
  };
  async function refresh(fresh = false) {
    if (fresh && refreshing) await refreshing;
    if (refreshing) return refreshing;
    refreshing = (async () => {
      try {
        const page = route().page;
        const [snapshot, tasks, location] = await Promise.all([
          call('snapshot'),
          page === 'transfers' ? call('tasks') : null,
          page === 'settings' ? call('receiveLocation') : null,
        ]);
        const key = JSON.stringify(snapshot);
        let changed = key !== snapshotKey || !!state.error;
        if (changed) applySnapshot(snapshot, key);
        if (page === 'transfers') {
          const next = JSON.stringify(tasks || []);
          if (next !== tasksKey) {
            tasksKey = next;
            state.tasks = tasks || [];
            if (route().page === page) changed = true;
          }
        }
        if (page === 'settings') {
          const name = location?.name || location?.path || '应用接收目录';
          if (name !== state.settings.destination && route().page === page) changed = true;
          state.settings.destination = name;
        }
        if (!changed) {
          if (route().page === 'resources') MobileRA.poll();
          return;
        }
        if (route().page === 'search') MobileDevices.updateResults(route());
        else render();
      } catch (e) {
        const msg = e.message || String(e);
        if (state.error !== msg) {
          state.error = msg;
          state.ready = false;
          state.peers = state.peers.map((p) => ({...p, online:false, outbound:''}));
          MobileDevices.prune();
          render();
        }
      }
    })().finally(() => (refreshing = null));
    return refreshing;
  }
  function applySnapshot(snapshot, key = JSON.stringify(snapshot)) {
    snapshotKey = key;
    state.error = '';
    state.ready = true;
    state.local = snapshot.local;
    state.peers = (snapshot.peers || []).map((p) => ({
      ...p,
      type: { android: 'Android', windows: 'Windows', linux: 'Linux', darwin: 'macOS', ios: 'iOS' }[p.platform] || '设备',
      outbound: p.outbound === 'whitelist-only' ? 'whitelist' : p.outbound,
    }));
    state.interfaces = snapshot.interfaces || [];
    state.policy = {
      mode: snapshot.policy.whiteOnly ? 'white' : snapshot.policy.password ? 'password' : 'free',
      hasPassword: snapshot.policy.password,
    };
    MobileDevices.prune();
  }
  async function refreshPage(r) {
    if (r.page === 'devices') {
      const snapshot = await call('refreshDevices');
      if (r !== route()) return;
      applySnapshot(snapshot);
      render();
      return;
    }
    if (r.peer !== 'local' && !canRead(r.peer)) {
      const snapshot = await call('snapshot');
      if (r !== route()) return;
      applySnapshot(snapshot);
      render();
    }
    if (canRead(r.peer)) await MobileRA.pull();
  }
  async function mutate(op, args, message) {
    await call(op, args);
    await refresh(true);
    if (message) toast(message);
  }
  function unlock(id) {
    prompt(
      '输入对端访问密码',
      '',
      async (password) => {
        await mutate('password', { peer: id, password }, '已获得访问');
        MobileRA.refresh?.();
      },
      { type: 'password', message: name(id) + ' 要求验证后才能浏览资源。' },
    );
  }
  async function setList(id, list, notify = true) {
    const p = device(id);
    if (!p) return;
    return mutate(
      'setList',
      { ids: [id], list, expectedList: p.list || '' },
      notify ? '已更新本机对该设备的访问规则' : '',
    );
  }
  function forget(id, notify = true) {
    return mutate('forget', { ids: [id] }, notify ? '设备记录已清除' : '');
  }
  async function receive(peer, items, custom = false) {
    if (!canRead(peer)) throw Error('设备离线或访问资格已变化');
    let target;
    if (custom) {
      target = await call('pickDestination', { persist: false });
      if (!target) return;
    }
    const send = async (conflict) => {
      const result = await call('fetch', {
        peer,
        items: items.map((r) => ({
          id: r.id,
          name: r.name,
          kind: r.kind || r.type,
          size: Number(r.size) || 0,
        })),
        conflict,
        ...(target ? { destination: target.uri || target.path || target } : {}),
      });
      if (result.conflicts?.length) {
        const choices = [
          { label: '保留两份', icon: 'copy', run: () => send('keep') },
          { label: '跳过同名项', icon: 'right', run: () => send('skip') },
        ];
        if (result.conflicts.every((c) => c.replaceable))
          choices.push({ label: '替换同名文件', danger: true, run: () => send('replace') });
        sheet('接收位置已有 ' + result.conflicts.length + ' 个同名项目', choices);
        return;
      }
      await refresh();
      toast(result.ids?.length ? '已加入 ' + result.ids.length + ' 项传输' : '已跳过同名项');
    };
    await send('ask');
  }
  window.UI = {
    esc,
    icon,
    toast,
    run,
    go,
    back,
    render,
    sheet,
    dialog,
    prompt,
    confirm,
    state,
    device,
    name,
    canRead,
    unlock,
    header,
    setList,
    forget,
    receive,
    call,
    refresh,
    mutate,
    route,
    openDeviceMenu: (id) => MobileDevices.menu(id),
  };
  window.FaxApp = { back, refresh };
  document.addEventListener('visibilitychange', () => {
    foreground = !document.hidden;
    if (foreground) refresh();
  });
  async function tick() {
    if (foreground) await refresh();
    setTimeout(
      tick,
      route().page === 'transfers' && state.tasks.some((t) => ['running', 'queued'].includes(t.status))
        ? 1000
        : 4000,
    );
  }
  MobilePull.install(main, refreshPage);
  render();
  tick();
})();

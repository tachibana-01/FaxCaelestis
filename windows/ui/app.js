'use strict';
(() => {
  const $ = (s) => document.querySelector(s);
  const esc = (value) =>
    String(value ?? '').replace(
      /[&<>"']/g,
      (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c],
    );
  const icon = window.FxIcon;
  const peers = LiveRA.peers;
  const params = new URLSearchParams(location.search);
  const childKind = params.get('window'),
    child = childKind === 'peer' || childKind === 'tool';
  const windowPeer = childKind === 'peer' ? params.get('peer') || 'local' : null;
  const scope = params.get('session') || crypto.randomUUID();
  const layouts = { work: '双栏工作台', strip: '横向设备条', rail: '纵向设备条' };
  let layout = child ? 'work' : Object.hasOwn(layouts, params.get('layout')) ? params.get('layout') : 'rail';
  let page =
    childKind === 'tool' && ['access', 'settings', 'transfers', 'search'].includes(params.get('peer'))
      ? params.get('peer')
      : 'work';
  let openResources = new Set();
  const settings = LiveRA.settings, policy = LiveRA.policy;
  let toastTimer = 0;
  const call = LiveRA.call;
  function fault(error) { toast(error?.message || String(error)); }
  function run(promise) { return Promise.resolve(promise).catch(fault); }
  let polling, queued, ready = false, signature = '', timer;
  const name = (id) => {
    const p = peers.find((x) => x.id === id);
    return p ? p.alias || p.name : id;
  };
  function nameHint(id) {
    const p = peers.find((other) => other.id === id);
    if (!p) return '';
    const label = (p.alias || p.name).toLowerCase();
    const matches = peers.filter((other) => other.id !== id &&
      (other.online || other.pinOrder || other.alias || other.pass || other.list !== 'none') &&
      (other.alias || other.name).toLowerCase() === label);
    if (!matches.length) return '';
    return matches.some((other) => other.name === p.name) || p.name === name(id) ? p.id : p.name;
  }
  function deviceLabel(id) {
    const hint = nameHint(id);
    return hint ? name(id) + ' · ' + hint : name(id);
  }
  const canRead = (id) => peers.some(p => p.id === id && p.online && (!p.outbound || p.outbound === 'allowed'));
  let menuAnchor = null;
  function closeMenu(restoreFocus = false) {
    const menu = $('#menu');
    menu.hidden = true;
    menu.replaceChildren();
    if (menuAnchor?.hasAttribute('aria-haspopup')) menuAnchor.setAttribute('aria-expanded', 'false');
    if (restoreFocus && menuAnchor?.isConnected) menuAnchor.focus({ preventScroll: true });
    menuAnchor = null;
  }
  function menu(anchor, actions, coords) {
    const el = $('#menu');
    closeMenu();
    menuAnchor = anchor;
    if (anchor?.hasAttribute('aria-haspopup')) anchor.setAttribute('aria-expanded', 'true');
    el.hidden = false;
    for (const a of actions.filter(Boolean)) {
      if (a.separator) {
        const divider = document.createElement('hr');
        divider.setAttribute('role', 'separator');
        el.append(divider);
        continue;
      }
      const b = document.createElement('button');
      const checkable = typeof a.checked === 'boolean';
      b.type = 'button';
      b.setAttribute('role', checkable ? 'menuitemcheckbox' : 'menuitem');
      if (checkable) b.setAttribute('aria-checked', String(a.checked));
      b.innerHTML = icon(a.icon || 'right', 15) + esc(a.label);
      b.onclick = () => {
        closeMenu(true);
        run(a.run());
      };
      el.append(b);
    }
    const rect = anchor?.getBoundingClientRect();
    const x = coords?.x ?? rect.left,
      y = coords?.y ?? rect.bottom + 4;
    el.style.left = Math.max(4, Math.min(x, innerWidth - el.offsetWidth - 6)) + 'px';
    el.style.top = Math.max(4, Math.min(y, innerHeight - el.offsetHeight - 6)) + 'px';
    el.querySelector('button')?.focus();
  }
  function dialog(title, html, actions = []) {
    closeMenu();
    const d = $('#dialog');
    if (d.open) d.close();
    $('#dialog-title').textContent = title;
    $('#dialog-body').innerHTML = html;
    const foot = $('#dialog-actions');
    foot.replaceChildren();
    for (const a of actions) {
      const b = document.createElement('button');
      b.className = 'btn' + (a.primary ? ' primary' : '') + (a.danger ? ' danger' : '');
      b.textContent = a.label;
      b.onclick = () => {
        if (!a.keep) d.close();
        run(a.run?.());
      };
      foot.append(b);
    }
    d.showModal();
    const input = d.querySelector('input:not([type=checkbox]):not([type=radio]),textarea');
    if (input) {
      input.focus();
      input.select?.();
    }
  }
  const closeDialog = () => {
    if ($('#dialog').open) $('#dialog').close();
  };
  function toast(s) {
    const t = $('#toast');
    t.textContent = s;
    t.classList.add('show');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => t.classList.remove('show'), 2800);
  }
  const bridge = window.chrome?.webview;
  bridge?.addEventListener('message', (e) => {
    if (e.data?.type === 'openPeers' && Array.isArray(e.data.peers) && !child) {
      openResources = new Set(e.data.peers);
      DeviceBar.updateOpen();
      return;
    }
    if (e.data?.type === 'layout' && !child && Object.hasOwn(layouts, e.data.mode)) {
      if (layout !== e.data.mode) {
        layout = e.data.mode;
        page = 'work';
        render();
      }
      return;
    }
  });
  function pick(type, cb) {
    return run(call(type === 'pickRoot' ? 'pickFolder' : type).then(value => cb(value)));
  }
  const navigation = [
    ['work', 'panel', '文件工作台'],
    ['access', 'shield', '访问权限'],
    ['transfers', 'transfer', '传输记录'],
    ['settings', 'settings', '设置'],
  ];
  function openPeer(id) {
    if (!['local', 'access', 'settings', 'transfers', ...peers.map((p) => p.id)].includes(id)) return;
    return run(call('openWindow', {peer:id}));
  }
  function setLayout(mode) {
    if (child || !Object.hasOwn(layouts, mode)) return;
    closeMenu();
    closeDialog();
    layout = mode;
    page = 'work';
    render();
    run(call('layout', {mode}));
  }
  function chooseLayout() {
    const options = [
      ['work', 'panel', '本机与对端并排，适合连续选择和批量获取。'],
      ['strip', 'desktop', '主窗口横向排列设备，双击设备打开独立文件窗口。'],
      ['rail', 'list', '窄窗纵向列出设备，适合放在桌面一侧。'],
    ];
    dialog(
      '窗口模式',
      '<div class="layout-choices">' +
        options
          .map(
            ([key, ico, note]) =>
              '<button data-layout-choice="' +
              key +
              '" class="layout-choice">' +
              icon(ico, 23) +
              '<span><b>' +
              layouts[key] +
              '</b><small>' +
              note +
              '</small></span>' +
              (key === layout ? icon('check', 15) : '') +
              '</button>',
          )
          .join('') +
        '</div>',
      [{ label: '关闭' }],
    );
    $('#dialog-body')
      .querySelectorAll('[data-layout-choice]')
      .forEach((b) => (b.onclick = () => setLayout(b.dataset.layoutChoice)));
  }
  function go(next, peer) {
    closeMenu();
    if ((child || layout !== 'work') && ['access', 'settings', 'transfers'].includes(next) && next !== page) {
      openPeer(next);
      return;
    }
    if (next === 'local' || next === 'remote') {
      if (child || layout !== 'work') {
        openPeer(next === 'local' ? 'local' : peer || peers[0]?.id);
        return;
      }
      if (peer) Commander.selectPeer(peer);
      page = 'work';
      render();
      Commander.focus(next);
      return;
    }
    if (!navigation.some(([id]) => id === next)) return;
    page = next;
    render();
    refresh(true); schedule();
  }
  function syncCounts() {
    const badge = $('#task-count');
    if (!badge) return;
    const n = window.Transfers?.activeCount() || 0;
    badge.textContent = n;
    badge.hidden = !n;
  }
  function chrome() {
    document.body.dataset.layout = layout;
    document.body.dataset.window = childKind || 'main';
    document.body.dataset.peer = params.get('peer') || '';
    const brand =
      '<div class="brand"><span class="brand-mark">' +
      icon('brand', 23) +
      '</span><span>FaxCaelestis</span></div>';
    const list = child ? [] : navigation;
    $('#commanderbar').innerHTML =
      brand +
      '<nav class="command-nav" aria-label="主导航">' +
      list
        .map(
          ([id, i, label]) =>
            '<button data-page="' +
            id +
            '" class="' +
            (page === id ? 'active' : '') +
            '"' +
            (page === id ? ' aria-current="page"' : '') +
            '>' +
            icon(i, 16) +
            '<span>' +
            label +
            '</span>' +
            (id === 'transfers' ? '<small id="task-count" hidden></small>' : '') +
            '</button>',
        )
        .join('') +
      '</nav>' +
      (!child
        ? '<button id="layout-picker" class="layout-picker" title="比较窗口模式">' +
          icon('grid', 15) +
          ' 窗口模式</button>'
        : '');
    $('#commanderbar')
      .querySelectorAll('[data-page]')
      .forEach((b) => (b.onclick = () => go(b.dataset.page)));
    const picker = $('#layout-picker');
    if (picker) picker.onclick = chooseLayout;
    $('#keybar').hidden = child || page === 'work';
    syncCounts();
  }
  function render() {
    MediaPreviews.unbind();
    chrome();
    const content = $('#content');
    for (const event of ['click', 'dblclick', 'contextmenu', 'dragstart', 'dragover', 'dragleave', 'drop'])
      content['on' + event] = null;
    if (!child && layout !== 'work') {
      const rail = layout === 'rail' && content.querySelector('.db-rail');
      if (rail) { DeviceBar.updateRail(rail); return; }
      const prior = content.querySelector('.db-roster');
      const returnFocus = prior?.contains(document.activeElement) || (!prior && document.activeElement === document.body);
      const top = prior?.scrollTop || 0, left = prior?.scrollLeft || 0;
      content.className = 'devicebar-content';
      content.innerHTML = DeviceBar.render(layout);
      DeviceBar.bind(layout);
      const roster = content.querySelector('.db-roster');
      roster.scrollTop = top;
      roster.scrollLeft = left;
      if (returnFocus) content.querySelector('[aria-selected=true]')?.focus({ preventScroll: true });
      document.title = 'FaxCaelestis · ' + layouts[layout];
      return;
    }
    content.className = page === 'work' ? 'dual-content' : 'single-content';
    if (page === 'search') {
      FileSearch.mount(content);
      document.title = '文件搜索 · FaxCaelestis';
      return;
    }
    const module = {
      work: window.Commander,
      access: window.Permissions,
      transfers: window.Transfers,
      settings: window.Preferences,
    }[page];
    content.innerHTML = module.render();
    module.bind();
    const label = windowPeer
      ? windowPeer === 'local'
        ? '本机开放区'
        : deviceLabel(windowPeer)
      : navigation.find(([id]) => id === page)[2];
    const title = 'FaxCaelestis · ' + label;
    if (document.title !== title) {
      document.title = title;
      if (windowPeer) bridge?.postMessage({ type: 'windowTitle', title: label });
    }
  }
  function paste() {
    Temporary.pasteCurrent();
  }
  async function saveSettings(change) {
    await call('saveSettings', change);
    await refresh(true);
  }
  function setCloseBehavior(toTray) { return run(saveSettings({background:toTray})); }
  window.FX = {
    child,
    sessionId: scope,
    windowPeer,
    peers,
    localDevice: LiveRA.local,
    call, run, fault, refresh, saveSettings,
    settings,
    policy,
    esc,
    icon,
    dialog,
    closeDialog,
    menu,
    closeMenu,
    toast,
    go,
    render,
    syncCounts,
    name,
    nameHint,
    deviceLabel,
    isResourceOpen: (id) => openResources.has(id),
    canRead,
    paste,
    openPeer,
    setLayout,
    chooseLayout,
    sharedChanged: () => refresh(true),
    get local() {
      return Commander.focused() === 'local';
    },
    deviceId: () => Commander.currentPeer(),
    pickFolder: (cb) => pick('pickFolder', cb),
    pickFiles: (cb) => pick('pickFiles', cb),
    pickRoot: (cb) => pick('pickRoot', cb),
    setCloseBehavior,
  };
  document.addEventListener('pointerdown', (e) => {
    if (!$('#menu').contains(e.target)) closeMenu();
  });
  $('#dialog-x').onclick = closeDialog;
  $('#keybar [data-command="work"]').onclick = () => go('work');
  document.addEventListener('keydown', (e) => {
    if ($('#dialog').open) return;
    if (!$('#menu').hidden) {
      if (e.key === 'Escape') {
        e.preventDefault();
        closeMenu(true);
      } else if (e.key === 'Tab') {
        closeMenu(true);
      } else if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) {
        const items = Array.from($('#menu').querySelectorAll('button'));
        const i = items.indexOf(document.activeElement);
        const target = e.key === 'Home' ? 0 : e.key === 'End' ? items.length - 1 :
          (i + (e.key === 'ArrowUp' ? -1 : 1) + items.length) % items.length;
        e.preventDefault();
        items[target]?.focus();
      }
      return;
    }
    if (!child && layout !== 'work') return;
    const code = e.key.toLowerCase();
    if (!child && e.altKey && !e.ctrlKey && /^[1-4]$/.test(code)) {
      e.preventDefault();
      go(navigation[Number(code) - 1][0]);
      return;
    }
    if (page === 'work') {
      Commander.key(e);
      return;
    }
  });
  document.addEventListener('paste', (e) => {
    if (
      layout !== 'work' ||
      !['work', 'transfers'].includes(page) ||
      $('#dialog').open ||
      e.defaultPrevented ||
      e.target.closest('input,textarea,select,[contenteditable=true]')
    )
      return;
    Temporary.pasteEvent(e, page === 'work' && FX.local);
  });
  function browsing() { return page === 'work' && (child || layout === 'work'); }
  function tracksTransfers() { return page === 'transfers' || (layout === 'work' && !child); }
  async function refresh(force = false, files = false) {
    if (polling) {
      if (force) queued = {files: files || queued?.files};
      return polling;
    }
    polling = (async () => {
      try {
        const [snapshot, prefs, taskChanged] = await Promise.all([
          call('snapshot'), (!ready || force) ? call('settings') : settings,
          tracksTransfers() ? Transfers.refresh() : false,
        ]);
        LiveRA.snapshot(snapshot);
        // An unrelated peer joining or leaving must not tear down a resource
        // window's file list or a password field while the user is typing.
        const stamp = JSON.stringify(windowPeer ? [
          windowPeer === 'local' ? LiveRA.local.name : peers.find(p => p.id === windowPeer),
          deviceLabel(windowPeer), prefs.destination,
        ] : [snapshot,prefs]);
        const changed = stamp !== signature;
        signature = stamp;
        Object.assign(settings,prefs);
        const first = !ready; ready = true;
        if (first || changed) render();
        else if (taskChanged) { if (page === 'transfers') Transfers.paint(); syncCounts(); }
        if (first && bridge && (page === 'search' || windowPeer)) run(call('locationReady'));
        if (browsing() && !first) Commander.refreshDirectories(files);
      } catch (e) {
        if (page === 'search') FileSearch.clear();
        if (ready) { ready = false; LiveRA.snapshot({peers:[]}); LiveRA.drop('local'); }
        $('#content').className = 'single-content';
        const message = '无法连接 FaxCaelestis 服务。' + (e.message || '');
        $('#content').innerHTML = '<p class="pane-empty">' + esc(message) + '</p>';
      } finally {
        polling = null;
        if (queued) {
          const next = queued;
          queued = null;
          queueMicrotask(() => refresh(true, next.files));
        }
      }
    })();
    return polling;
  }
  function schedule() {
    clearTimeout(timer);
    if (document.hidden) return;
    timer = setTimeout(async () => {
      if (!document.hidden) await refresh();
      schedule();
    }, page === 'transfers' ? 900 : browsing() ? 3500 : 2800);
  }
  window.addEventListener('faxdirectory', () => { if (ready && browsing()) render(); });
  window.addEventListener('faxchanged', ({detail}) => {
    if (document.hidden) return;
    const op = detail?.op;
    if (['register','remove','temp'].includes(op)) {
      if (browsing() && (!windowPeer || windowPeer === 'local')) LiveRA.reload('local', '', true);
      return;
    }
    if (['fetch','pause','resume','discard','historyClear'].includes(op) && !tracksTransfers()) return;
    refresh(true);
  });
  window.addEventListener('focus', () => refresh(true, true));
  document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(true, true); schedule(); });
  $('#content').innerHTML = '<p class="pane-empty">正在启动 FaxCaelestis…</p>';
  refresh(true); schedule();
})();

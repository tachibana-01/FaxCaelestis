'use strict';

// Each endpoint owns its browser state. Resource IDs are scoped to the endpoint,
// including when a copied selection outlives a change of the right-hand device.
window.Commander = (() => {
  const h = (value) => FX.esc(value);
  const icon = (name, size = 16) => FX.icon(name, size);
  const local = 'local',
    remote = 'remote';
  const fresh = (id) => ({
    path: [],
    scope: 'all',
    query: '',
    ...ResourceView.read(id),
    selection: new Set(),
    anchor: null,
    cursor: null,
    scroll: 0,
    back: [],
    forward: [],
  });
  const home = fresh(local),
    remotes = new Map();
  let active = local,
    peerId = '';
  let dragging = null,
    restoring = null;
  let preparedDrag = null;
  let initialPeerFocus = true;
  let locateVersion = 0;
  const dragType = 'application/x-fax-resources';
  const dragKey = 'fax.active-drag';
  window.addEventListener('faxdragstatus', event => FX.toast(event.detail));
  const checksKey = 'fax.ui.item-checks';
  let showItemChecks = true;
  try {
    showItemChecks = localStorage.getItem(checksKey) !== 'off';
  } catch { /* The preference can still be changed for this window. */ }

  function applyItemChecks(visible) {
    showItemChecks = visible;
    for (const pane of document.querySelectorAll('.filepane')) {
      pane.classList.toggle('hide-item-checks', !visible);
    }
    if (document.querySelector('[data-command="options"][aria-expanded="true"]')) {
      document.querySelector('#menu [role="menuitemcheckbox"]')?.setAttribute('aria-checked', String(visible));
    }
  }
  window.addEventListener('storage', (event) => {
    if (event.key === checksKey || event.key === null) applyItemChecks(event.newValue !== 'off');
  });

  // Each WebView owns navigation and selection. A dedicated device window
  // remains locked to its original endpoint even while the device is offline.
  function fixedSide() {
    const id = window.FX?.windowPeer;
    if (!id) return null;
    if (id === local) {
      active = local;
      return local;
    }
    active = remote;
    peerId = id;
    return remote;
  }
  const focused = () => fixedSide() || active;
  const currentPeer = () => (fixedSide() === local ? local : peerId);
  const peer = () => FX.peers.find((p) => p.id === peerId);
  const choices = () =>
    FX.peers.filter((p) => p.online || p.pinOrder || p.alias || p.pass || p.list === 'white' || p.list === 'black');
  const state = (side) => {
    if (side === local) return home;
    if (!remotes.has(peerId)) remotes.set(peerId, fresh(peerId));
    return remotes.get(peerId);
  };
  const endpoint = side => side === local ? local : peerId;
  function data(side) {
    return LiveRA.directory(endpoint(side));
  }
  function currentDirectory(side) {
    return LiveRA.directory(endpoint(side), state(side).path.at(-1)?.id || '');
  }
  function refreshDirectories(force = false) {
    for (const side of [local, remote]) {
      if (!node(side) || !accessible(side)) continue;
      const peer = endpoint(side);
      const path = state(side).path.at(-1)?.id || '';
      const dir = LiveRA.directory(peer,path);
      // Automatic refreshes can share a pending read. Explicit F5 still supersedes it.
      if (force || !dir.checked || Date.now() - dir.checked > (side === local ? 6000 : 12000)) LiveRA.reload(peer,path);
      if (force && path) LiveRA.reload(peer);
    }
  }
  const accessible = (side) => side === local || (peer() && FX.canRead(peerId));
  const node = (side) => document.getElementById('pane-' + side);
  const byteLabel = (n) => {
    if (n < 1024) return n + ' B';
    for (const [scale, suffix] of [
      [2 ** 30, 'GB'],
      [2 ** 20, 'MB'],
      [1024, 'KB'],
    ])
      if (n >= scale) return (n / scale).toFixed(n / scale >= 100 ? 0 : 1) + ' ' + suffix;
  };
  const mediaExtensions = {
    image: new Set('jpg jpeg jpe png bmp gif tiff tif webp avif heic heif jxl ico'.split(' ')),
    video: new Set('mp4 m4v mov mkv webm avi wmv asf mpg mpeg m2v mts m2ts 3gp 3g2 flv ogv'.split(' ')),
  };
  const documentKinds = { pdf: 'pdf', json: 'code', js: 'code', go: 'code', ts: 'code', py: 'code', zip: 'zip', md: 'text', txt: 'text' };
  function kind(item) {
    if (item.type !== 'file') return item.type;
    const ext = item.name.split('.').pop().toLowerCase();
    if (mediaExtensions.image.has(ext)) return 'image';
    if (mediaExtensions.video.has(ext)) return 'video';
    return Object.hasOwn(documentKinds, ext) ? documentKinds[ext] : 'file';
  }
  function rows(side, ordered = true) {
    if (!accessible(side)) return { files: [], clips: [], all: [] };
    const s = state(side),
      source = data(side);
    const children = s.path.length ? s.path.at(-1).children : source.files;
    const query = s.query.trim().toLocaleLowerCase();
    const match = (item) => !query || item.name.toLocaleLowerCase().includes(query);
    const files = s.scope === 'clips' ? [] : children.filter(match);
    const clips = s.path.length || s.scope === 'files' ? [] : source.clips.filter(match);
    if (ordered) {
      ResourceView.order(files, s);
      ResourceView.order(clips, s);
    }
    return { files, clips, all: [...files, ...clips] };
  }
  function selected(side) {
    const ids = state(side).selection;
    return rows(side).all.filter((item) => ids.has(item.id));
  }
  function action(command, glyph, label, disabled = false) {
    return (
      '<button type="button" class="pane-action iconbtn ' +
      (command === 'up' ? 'up' : '') +
      '" data-command="' +
      command +
      '" title="' +
      h(label) +
      '" aria-label="' +
      h(label) +
      '"' +
      (disabled ? ' disabled' : '') +
      '>' +
      icon(glyph) +
      '</button>'
    );
  }
  function heading(side) {
    const own = side === local;
    const online = own || peer()?.online;
    const options = choices()
      .map(
        (p) =>
          '<option value="' +
          h(p.id) +
          '"' +
          (p.id === peerId ? ' selected' : '') +
          '>' +
          h(FX.name(p.id)) +
          '</option>',
      )
      .join('');
    const source = own
      ? '<h2>' + h(FX.localDevice.name) + '</h2>'
      : fixedSide() === remote
        ? '<h2>' + h(FX.deviceLabel(peerId)) + '</h2>'
        : '<label class="peer-select"><select aria-label="选择外部设备"' +
          (options ? '' : ' disabled') +
          '>' +
          (options || '<option>暂无设备</option>') +
          '</select></label>';
    return (
      '<header class="pane-heading"><span class="endpoint-icon">' +
      icon(own ? 'desktop' : 'link', 20) +
      '</span>' +
      '<div class="endpoint-text"><small>' +
      (own ? '本机开放区' : '外部开放区') +
      '</small>' +
      source +
      '</div>' +
      '<span class="endpoint-state' +
      (online ? '' : ' offline') +
      '"><i class="dot' +
      (online ? '' : ' off') +
      '"></i>' +
      (online ? 'Online' : 'Offline') +
      '</span>' +
      (fixedSide() === remote ? action('transfers', 'transfer', '查看传输') : '') +
      (own
        ? action('access', 'shield', '管理本机访问权限')
        : action('peer-actions', 'more', '设备选项', !peer())) +
      '</header>'
    );
  }
  function address(side) {
    const s = state(side),
      path = accessible(side) ? s.path : [];
    const crumb = (label, i) => '<button type="button" data-depth="' + i + '">' + h(label) + '</button>';
    return (
      '<div class="pane-path">' +
      action('back', 'back', '后退 (Alt+←)', !accessible(side) || !s.back.length) +
      action('forward', 'right', '前进 (Alt+→)', !accessible(side) || !s.forward.length) +
      action('up', 'up', '上一级 (Alt+↑)', !path.length) +
      '<div class="pane-address crumb-path address" aria-label="资源位置">' +
      crumb('开放区', 0) +
      path.map((item, i) => '<span aria-hidden="true">/</span>' + crumb(item.name, i + 1)).join('') +
      '</div></div>'
    );
  }
  function toolbar(side) {
    const s = state(side),
      nested = s.path.length > 0;
    const tabs = nested
      ? [['all', '目录内容']]
      : [
          ['all', '全部'],
          ['files', '文件'],
          ['clips', '临时'],
        ];
    function displayTool(cmd, glyph, label, value) {
      return (
        '<button type="button" class="display-tool" data-command="' +
        cmd +
        '" aria-haspopup="menu" aria-label="' +
        label +
        '" title="' +
        h(label + ' · ' + value) +
        '">' +
        icon(glyph, 15) +
        '<span>' +
        label +
        '</span></button>'
      );
    }
    return (
      '<div class="pane-tools"><div class="pane-tabs" role="group" aria-label="资源范围">' +
      tabs
        .map(
          ([key, label]) =>
            '<button type="button" data-scope="' +
            key +
            '" class="' +
            (key === s.scope ? 'active' : '') +
            '" aria-pressed="' +
            (key === s.scope) +
            '">' +
            label +
            '</button>',
        )
        .join('') +
      '</div>' +
      '<label class="pane-search">' +
      icon('search', 14) +
      '<input type="search" aria-label="筛选当前目录" placeholder="筛选当前目录" title="筛选当前目录 (Ctrl+F / F3)" value="' +
      h(s.query) +
      '"></label>' +
      displayTool('sort', 'sort', '排序', ResourceView.sorts[s.sort] + (s.descending ? ' ↓' : ' ↑')) +
      displayTool('view', 'grid', '查看', ResourceView.views[s.view]) +
      (fixedSide() ? ResourcePanes.tools() : '') +
      (side === local ? action('add', 'add', '添加资源') : action('receive', 'download', '获取所选资源')) +
      '<button type="button" class="pane-action iconbtn" data-command="options" aria-label="资源选项" title="资源选项" aria-haspopup="menu" aria-expanded="false">' +
      icon('more', 16) + '</button>' +
      '</div>'
    );
  }
  function itemRow(side, item) {
    const s = state(side),
      chosen = s.selection.has(item.id),
      k = kind(item);
    const glyph =
      { pdf: 'file', folder: 'folder', zip: 'zip', image: 'image', video: 'video', text: 'text', code: 'code' }[k] || 'file';
    const bytes = ResourceView.size(item);
    const size = bytes === null ? '—' : byteLabel(bytes);
    const type = ResourceView.type(item);
    const preview = '';
    const thumbnailKey = !item.invalid && (k === 'image' || (k === 'video' && side === local))
      ? JSON.stringify([endpoint(side), item.id, item.date || '', item.size]) : '';
    function dateCell(key) {
      const value = ResourceView.formatDate(item[key]);
      return (
        '<td class="col-' +
        key +
        '" title="' +
        h(value === '—' ? '时间未知' : value) +
        '">' +
        h(value) +
        '</td>'
      );
    }
    return (
      '<tr role="row" class="commander-row' +
      (chosen ? ' selected' : '') +
      (item.id === s.cursor ? ' cursor' : '') +
      (item.invalid ? ' invalid' : '') +
      (preview || thumbnailKey ? ' preview-item' : '') +
      '" aria-selected="' +
      chosen +
      '" data-id="' +
      h(item.id) +
      '" id="row-' +
      side +
      '-' +
      h(item.id) +
      '" draggable="' +
      (!item.invalid && (side === remote || Boolean(window.FaxNative))) +
      '">' +
      '<td class="col-check"><input tabindex="-1" type="checkbox" aria-label="选择 ' +
      h(item.name) +
      '"' +
      (chosen ? ' checked' : '') +
      '></td><td class="col-name"><div class="row-name"><span class="kind ' +
      h(k) +
      (preview ? ' has-thumbnail' : '') +
      (thumbnailKey ? '" data-thumbnail-key="' + h(thumbnailKey) : '') +
      '">' +
      (preview
        ? '<img src="' + h(preview) + '" alt="" loading="lazy" decoding="async" draggable="false">'
        : icon(glyph, 15)) +
      '</span><span class="name" title="' +
      h(item.name) +
      '">' +
      h(item.name) +
      '</span>' +
      (item.invalid ? '<small class="invalid-label warntext">已失效</small>' : '') +
      (s.view === 'tiles'
        ? '<small class="tile-meta">' + h(type + (bytes === null ? '' : ' · ' + size)) + '</small>'
        : '') +
      '</div></td><td class="col-type">' +
      h(type) +
      '</td><td class="col-size">' +
      size +
      '</td>' +
      dateCell('created') +
      dateCell('date') +
      '</tr>'
    );
  }
  function group(title, items, side) {
    if (!items.length) return '';
    return (
      '<tr class="group-row"><th scope="rowgroup" colspan="6"><span>' +
      title +
      '</span><small>' +
      items.length +
      '</small></th></tr>' +
      items.map((item) => itemRow(side, item)).join('')
    );
  }
  function body(side) {
    const s = state(side),
      result = rows(side);
    const dir = currentDirectory(side);
    if (dir.status === 'error') return '<div class="pane-empty"><p>' + h(dir.error) +
      '</p><button class="btn" data-command="refresh">重试</button></div>';
    if (dir.status === 'loading') return '<p class="pane-empty" role="status">正在读取目录…</p>';
    const sortHeader = (type, label) =>
      '<th scope="col" class="col-' +
      type +
      '" aria-sort="' +
      (s.sort === type ? (s.descending ? 'descending' : 'ascending') : 'none') +
      '"><button type="button" data-sort="' +
      type +
      '">' +
      label +
      (s.sort === type ? (s.descending ? ' ↓' : ' ↑') : '') +
      '</button></th>';
    return (
      '<table class="commander-table view-' +
      s.view +
      ' sort-' +
      s.sort +
      '" role="grid" tabindex="0" aria-multiselectable="true" aria-label="' +
      (side === local ? '本机' : '外部') +
      '资源列表"><thead><tr><th class="col-check"><input data-select-all type="checkbox" aria-label="全选本栏资源"></th>' +
      sortHeader('name', '名称') +
      sortHeader('type', '类型') +
      sortHeader('size', '大小') +
      sortHeader('created', '创建时间') +
      sortHeader('date', '修改时间') +
      '</tr></thead><tbody>' +
      group(s.path.length ? '目录内容' : '文件与文件夹', result.files, side) +
      group('临时资源', result.clips, side) +
      '</tbody></table>' +
      (!result.all.length
        ? '<p class="pane-empty">' +
          (s.query
              ? '没有匹配的资源'
              : s.scope === 'clips'
                ? '暂无临时内容'
                : '此处没有资源') +
          '</p>'
        : '')
    );
  }
  function countLabel(side, all) {
    const ids = state(side).selection;
    if (!ids.size) return all.length + ' 项';
    const totals = ResourceInspector.summarize(all.filter(item => ids.has(item.id)));
    const size = totals.knownFiles
      ? ' · ' + (totals.files === totals.knownFiles && !totals.folders ? '' : '已知文件 ') + byteLabel(totals.bytes)
      : totals.files ? ' · 文件大小未知' : '';
    return all.length + ' 项 · 已选 ' + totals.count + ' 项' + size;
  }
  function foot(side) {
    if (!accessible(side)) return peer()?.online ? '当前没有资源访问权限' : '设备不可达';
    const all = rows(side, false).all;
    return (
      '<span class="pane-count">' +
      countLabel(side, all) +
      '</span>' +
      (side === local || fixedSide() === remote
        ? '<button class="receive-location" data-command="destination" title="更改接收位置 · ' +
          h(FX.settings.destination) +
          '">接收位置 · ' +
          h(FX.settings.destination) +
          '</button>'
        : '<span class="pane-volume">' + byteLabel(all.reduce((n, r) => n + (ResourceView.size(r) || 0), 0)) + '</span>')
    );
  }
  function paneAdapter(side) {
    return {
      side, peerId: side === local ? local : peerId, byteLabel, kind,
      get rootName() { return side === local ? '本机开放区' : FX.deviceLabel(peerId); },
      get accessible() { return Boolean(accessible(side)); },
      get rootItems() { return this.accessible ? data(side).files : []; },
      get path() { return this.accessible ? state(side).path : []; },
      get items() { return rows(side, false).all; },
      get selected() {
        const ids = state(side).selection;
        return ids.size ? this.items.filter(item => ids.has(item.id)) : [];
      },
      get cursor() { return this.accessible ? state(side).cursor : null; },
      get currentCount() {
        if (!this.accessible) return 0;
        return this.path.length ? this.path.at(-1).children.length : this.rootItems.length + data(side).clips.length;
      },
      navigate: (path) => navigate(side, path),
    };
  }
  function pane(side) {
    const ok = accessible(side);
    const bodyHTML = ok
      ? body(side)
      : peer()
        ? Preferences.remoteGate(peer())
        : '<p class="pane-empty">暂无可发现的设备</p>';
    const center = '<div class="pane-scroll">' + bodyHTML + '</div>';
    return (
      '<section id="pane-' +
      side +
      '" class="filepane ' +
      side +
      (showItemChecks ? '' : ' hide-item-checks') +
      (active === side ? ' active is-active' : '') +
      '" tabindex="-1" data-active="' +
      (active === side) +
      '" aria-label="' +
      (side === local ? '本机开放区' : '外部开放区') +
      '">' +
      heading(side) +
      address(side) +
      (ok ? toolbar(side) : '') +
      (fixedSide() ? ResourcePanes.layout(side, center, paneAdapter(side)) : center) +
      '<footer class="pane-foot">' +
      foot(side) +
      '</footer></section>'
    );
  }
  function rememberFocus() {
    const el = document.activeElement;
    const side =
      el?.closest('.filepane')?.id === 'pane-local' ? local : el?.closest('#pane-remote') ? remote : null;
    if (!side) return null;
    if (el.matches('.pane-search input'))
      return { side, target: '.pane-search input', start: el.selectionStart, end: el.selectionEnd };
    if (el.matches('.peer-select select')) return { side, target: '.peer-select select' };
    if (el.matches('table,section,tr')) return { side, target: '.commander-table' };
    const attr = el.getAttributeNames().find(name => name.startsWith('data-rp-') ||
      ['data-command', 'data-scope', 'data-sort', 'data-depth'].includes(name));
    if (attr) return {side, target: '[' + attr + '="' + CSS.escape(el.getAttribute(attr)) + '"]'};
    return null;
  }
  function restoreFocus(snapshot) {
    if (!snapshot || document.querySelector('dialog[open]')) return;
    const pane = node(snapshot.side);
    const candidate = pane?.querySelector(snapshot.target);
    const el = candidate?.getClientRects().length && !candidate.disabled
      ? candidate : pane?.querySelector('.commander-table');
    if (!el) return;
    el.focus({ preventScroll: true });
    if (Number.isInteger(snapshot.start)) el.setSelectionRange?.(snapshot.start, snapshot.end);
  }
  function render() {
    restoring = rememberFocus();
    const only = fixedSide();
    if (only) {
      refreshView(only);
      return '<div class="dual-panes single-pane">' + pane(only) + '</div>';
    }
    const visible = choices();
    if (!visible.some((p) => p.id === peerId)) peerId = visible[0]?.id || '';
    refreshView(local);
    refreshView(remote);
    return '<div class="dual-panes">' + pane(local) + pane(remote) + '</div>';
  }
  function resolveFolders(side, ids) {
    let children = data(side).files;
    const path = [];
    for (const id of ids) {
      const current = children.find((r) => r.id === id && r.type === 'folder' && !r.invalid);
      if (!current) break;
      path.push(current);
      children = current.children;
    }
    return path;
  }
  function retainVisibleSelection(side) {
    const s = state(side);
    const ids = new Set(rows(side, false).all.map((r) => r.id));
    for (const id of s.selection) if (!ids.has(id)) s.selection.delete(id);
    if (!ids.has(s.cursor)) s.cursor = s.selection.values().next().value ?? null;
    if (!ids.has(s.anchor)) s.anchor = s.cursor;
  }
  function refreshView(side) {
    if (!accessible(side)) return;
    const s = state(side);
    const path = resolveFolders(side, s.path.map(item => item.id));
    const moved = s.path.length !== path.length;
    if (moved) {
      s.query = '';
      s.scope = 'all';
      s.scroll = 0;
      clear(side);
      FX.toast('原目录已不可用，已返回可访问的位置');
    }
    s.path = path;
    retainVisibleSelection(side);
    return moved;
  }
  function repaint(side, target) {
    const old = node(side);
    if (!old) return;
    const saved = target ? { side, target } : rememberFocus();
    old.outerHTML = pane(side);
    bindPane(side);
    if (accessible(side)) paintSelection(side);
    restoreFocus(saved);
  }
  function activate(side) {
    side = fixedSide() || side;
    if (side !== local && side !== remote) return;
    const changed = side !== active;
    active = side;
    for (const name of [local, remote]) {
      const p = node(name);
      if (p) {
        p.classList.toggle('active', name === side);
        p.classList.toggle('is-active', name === side);
        p.dataset.active = String(name === side);
      }
    }
    if (changed) document.dispatchEvent(new CustomEvent('commander-focus', { detail: side }));
  }
  function focus(side) {
    side = fixedSide() || side;
    activate(side);
    const p = node(side);
    (p?.querySelector('.commander-table, [data-pref-password] input') || p)?.focus({ preventScroll: true });
  }
  function selectPeer(id) {
    if (fixedSide()) return;
    if (!choices().some((p) => p.id === id)) return;
    const changed = id !== peerId;
    peerId = id;
    activate(remote);
    if (changed) repaint(remote, '.peer-select select');
  }
  function clear(side) {
    const s = state(side);
    s.selection.clear();
    s.anchor = null;
    s.cursor = null;
  }
  function paintSelection(side) {
    const p = node(side);
    if (!p) return;
    const s = state(side);
    const visible = p.querySelectorAll('.commander-row');
    visible.forEach((row) => {
      const on = s.selection.has(row.dataset.id);
      row.classList.toggle('selected', on);
      row.classList.toggle('cursor', row.dataset.id === s.cursor);
      row.setAttribute('aria-selected', String(on));
      row.querySelector('input').checked = on;
    });
    const all = p.querySelector('[data-select-all]');
    if (all) {
      const total = visible.length;
      all.checked = total > 0 && s.selection.size === total;
      all.indeterminate = s.selection.size > 0 && s.selection.size < total;
    }
    const grid = p.querySelector('.commander-table');
    if (grid) {
      if (s.cursor) grid.setAttribute('aria-activedescendant', 'row-' + side + '-' + s.cursor);
      else grid.removeAttribute('aria-activedescendant');
    }
    const count = p.querySelector('.pane-count');
    if (count) count.textContent = countLabel(side, rows(side, false).all);
    if (fixedSide()) ResourcePanes.update(p, paneAdapter(side));
  }
  function choose(side, item, toggle, range, moveOnly = false) {
    if (!item) return;
    const s = state(side);
    if (!moveOnly) {
      const ids = range && s.anchor ? rows(side).all.map((r) => r.id) : null;
      if (ids && ids.includes(s.anchor)) {
        const a = ids.indexOf(s.anchor),
          b = ids.indexOf(item.id);
        if (!toggle) s.selection.clear();
        ids.slice(Math.min(a, b), Math.max(a, b) + 1).forEach((id) => s.selection.add(id));
      } else {
        if (!toggle) s.selection.clear();
        if (toggle && s.selection.has(item.id)) s.selection.delete(item.id);
        else s.selection.add(item.id);
        s.anchor = item.id;
      }
    }
    s.cursor = item.id;
    paintSelection(side);
  }
  // A history entry keeps IDs, never an old resource object which could outlive its registration.
  function rememberLocation(side, stack) {
    const s = state(side);
    const focus = rememberFocus();
    stack.push({
      ids: s.path.map(item => item.id), query: s.query, scope: s.scope,
      selection: [...s.selection], cursor: s.cursor, anchor: s.anchor,
      scroll: node(side)?.querySelector('.pane-scroll')?.scrollTop ?? s.scroll,
      focus: focus?.side === side ? focus : null,
    });
    if (stack.length > 64) stack.shift();
  }
  function navigate(side, target) {
    ++locateVersion;
    if (!accessible(side)) return;
    const s = state(side);
    const path = resolveFolders(side, target.map(item => item.id));
    if (path.length !== target.length) FX.toast('原目录已不可用，已返回可访问的位置');
    const isAncestor = path.every((folder, i) => folder.id === s.path[i]?.id);
    if (isAncestor && path.length === s.path.length) return;
    const departed = isAncestor ? s.path[path.length] : null;
    rememberLocation(side, s.back);
    s.forward.length = 0;
    s.path = path;
    s.scope = 'all';
    s.query = '';
    s.scroll = 0;
    clear(side);
    if (departed) {
      s.selection.add(departed.id);
      s.anchor = s.cursor = departed.id;
      retainVisibleSelection(side);
    }
    repaint(side, '.commander-table');
    if (s.cursor) document.getElementById('row-' + side + '-' + s.cursor)?.scrollIntoView({ block: 'nearest' });
  }
  function historyMove(side, forward) {
    ++locateVersion;
    if (!accessible(side)) return;
    const s = state(side);
    const saved = (forward ? s.forward : s.back).pop();
    if (!saved) return;
    rememberLocation(side, forward ? s.back : s.forward);
    const from = s.path;
    s.path = resolveFolders(side, saved.ids);
    const complete = s.path.length === saved.ids.length;
    s.scope = complete ? saved.scope : 'all';
    s.query = complete ? saved.query : '';
    s.selection = new Set(complete ? saved.selection : []);
    s.cursor = complete ? saved.cursor : null;
    s.anchor = complete ? saved.anchor : null;
    s.scroll = complete ? saved.scroll : 0;
    retainVisibleSelection(side);
    // A tree jump may have left the parent with no prior list focus.
    const departed = complete && !s.cursor && s.path.every((item, i) => item.id === from[i]?.id)
      ? from[s.path.length] : null;
    if (departed && rows(side, false).all.some(item => item.id === departed.id)) {
      s.selection.add(departed.id);
      s.anchor = s.cursor = departed.id;
    }
    repaint(side, '.commander-table');
    if (departed && s.cursor) document.getElementById('row-' + side + '-' + s.cursor)?.scrollIntoView({block:'nearest'});
    if (complete) restoreFocus(saved.focus);
    else FX.toast('原目录已不可用，已返回可访问的位置');
  }
  function enterDepth(side, depth) {
    const path = state(side).path;
    if (depth >= 0 && depth < path.length) navigate(side, path.slice(0, depth));
  }
  async function locateResult(id) {
    const side = fixedSide(), owner = FX.windowPeer;
    const version = ++locateVersion;
    if (!side || typeof id !== 'string') return;
    const names = id.split('/');
    if (names.some(name => !name || name === '.' || name === '..' || /[\\\x00-\x1f]/.test(name))) return;
    const folders = [];
    let parent = '';
    for (const [index, name] of names.entries()) {
      if (!accessible(side)) { FX.toast('设备已离线或当前没有访问权限'); return; }
      const last = index === names.length - 1;
      const dir = LiveRA.directory(owner, parent);
      // Reuse loaded breadcrumbs, but confirm the target in its current directory.
      if (dir.pending) await dir.pending;
      else if (last || dir.status !== 'ready') await LiveRA.reload(owner, parent);
      if (version !== locateVersion) return;
      if (!accessible(side)) { FX.toast('设备已离线或当前没有访问权限'); return; }
      if (dir.status !== 'ready') { FX.toast(dir.error || '此目录当前不可用'); return; }
      const item = dir.rows.find(row => row.name === name);
      if (!item || (!last && (item.type !== 'folder' || item.invalid))) {
        FX.toast('资源已移动、移除或不再开放');
        return;
      }
      if (!last) { folders.push(item); parent = item.id; }
    }
    const s = state(side);
    if ((s.path.at(-1)?.id || '') !== parent || s.query || s.scope !== 'all') {
      rememberLocation(side, s.back);
      s.forward.length = 0;
    }
    s.path = folders;
    s.scope = 'all';
    s.query = '';
    s.selection = new Set([id]);
    s.cursor = s.anchor = id;
    repaint(side, '.commander-table');
    document.getElementById('row-' + side + '-' + id)?.scrollIntoView({block:'nearest'});
    s.scroll = node(side)?.querySelector('.pane-scroll')?.scrollTop || 0;
  }
  window.addEventListener('faxlocate', e => FX.run(locateResult(e.detail.path)));
  function open(side, item) {
    if (!item || !accessible(side)) return;
    activate(side);
    if (item.invalid) {
      FX.toast('这个位置当前不可用');
      return;
    }
    if (item.type === 'folder') {
      navigate(side, [...state(side).path, item]);
      return;
    }
    if (item.temp) {
      Temporary.preview(item);
      return;
    }
    const id = peerId;
    const size = ResourceView.size(item);
    const actions = [{ label: '关闭' }];
    if (side === remote)
      actions.push({ label: '获取到本机', primary: true, run: () => FX.run(Transfers.acquire(id, [item])) });
    FX.dialog(
      item.name,
      '<p>' +
        h(side === local ? '本机开放区' : FX.name(id)) +
        ' · ' +
        h(ResourceView.type(item)) +
        (size === null ? '' : ' · ' + byteLabel(size)) +
        '</p>',
      actions,
    );
  }
  function selectAll(side) {
    const s = state(side),
      list = rows(side).all;
    s.selection = new Set(list.map((r) => r.id));
    s.anchor = list[0]?.id || null;
    s.cursor = s.cursor || s.anchor;
    paintSelection(side);
  }
  async function addEntries(paths) {
    if (!paths?.length) return;
    await FX.call('register', {paths});
    await showRegistered('files');
    FX.toast('已登记本机资源');
  }
  function addMenu(el) {
    activate(local);
    FX.menu(el, [
      { label: '添加文件…', icon: 'file', run: () => FX.pickFiles((names) => addEntries(names)) },
      {
        label: '添加文件夹…',
        icon: 'folder',
        run: () =>
          FX.pickRoot((name) => {
            if (name) return addEntries([name]);
          }),
      },
      {
        label: '添加临时文字',
        icon: 'text',
        run: () => Temporary.add('text'),
      },
      {
        label: '添加临时图片',
        icon: 'image',
        run: () => Temporary.add('image'),
      },
    ]);
  }
  // Registration always affects the root, including drops inside a subfolder.
  // Only leave a filtered view after success. Back restores the previous view.
  function showRegistered(scope) {
    activate(local);
    if (home.path.length || home.query || (home.scope !== 'all' && home.scope !== scope)) {
      ++locateVersion;
      rememberLocation(local, home.back);
      home.forward.length = 0;
      home.path = [];
      home.query = '';
      if (home.scope !== 'all') home.scope = scope;
      home.scroll = 0;
      clear(local);
      repaint(local);
    }
    return LiveRA.reload(local);
  }
  function removeLocal() {
    if (active !== local) {
      FX.toast('外部资源仅供读取');
      return;
    }
    if (home.path.length) {
      FX.toast('请返回本机开放区根目录移除登记');
      return;
    }
    const items = selected(local);
    if (!items.length) {
      FX.toast('请先选择本机登记');
      return;
    }
    return FX.run(FX.call('remove',{ids:items.map(r=>r.id)}).then(async () => {
      clear(local);
      await LiveRA.reload(local);
      FX.toast('已移出 ' + items.length + ' 项，原文件保留');
    }));
  }
  function copy() {
    const picked = selected(active);
    if (!picked.length) return FX.toast('请先选择要复制的资源');
    if (picked.some(r => r.invalid)) return FX.toast('选区中有不可用的资源，请重新选择');
    Temporary.copyResources(active === local ? 'local' : peerId, picked.map(r => r.id));
  }
  function acquireSnapshot(snapshot, custom = false) {
    if (!snapshot || !FX.canRead(snapshot.peer)) { FX.toast('来源设备当前不可访问'); return; }
    FX.run(LiveRA.resolveItems(snapshot.peer, snapshot.ids).then(picked => {
      if (!picked.length) return FX.toast('所选资源已不可用');
      return Transfers.acquire(snapshot.peer, picked, custom);
    }));
  }
  function receive(custom = false) {
    if (fixedSide() === local) {
      FX.toast('请在外部设备窗口选择要获取的资源');
      return;
    }
    const picked = selected(remote).filter((r) => !r.invalid);
    if (picked.length) {
      FX.run(Transfers.acquire(peerId, picked, custom));
      return;
    }
    FX.toast('请先选择可获取的对端资源');
  }
  function peerActions(el) {
    const id = peerId;
    if (!id) return;
    FX.menu(el, [
      { label: '本机备注', icon: 'edit', run: () => Permissions.rename(id) },
      { label: '管理对本机的访问权', icon: 'shield', run: () => Permissions.manage(id) },
    ]);
  }
  function command(cmd, el) {
    fixedSide();
    const side = active,
      s = state(side);
    if (cmd === 'back' || cmd === 'forward') return historyMove(side, cmd === 'forward');
    if (cmd === 'filter') {
      const input = node(side)?.querySelector('.pane-search input');
      input?.focus();
      input?.select();
      return;
    }
    if (cmd === 'refresh') {
      if (!accessible(side)) {
        FX.toast('当前设备不可访问');
        return;
      }
      const peer = endpoint(side);
      const path = s.path.at(-1)?.id || '';
      FX.run(LiveRA.reload(peer, path, true).then(() => {
        if (currentDirectory(side).status === 'ready') FX.toast('已刷新当前目录');
      }));
      return;
    }
    if (fixedSide() === remote && cmd === 'add') {
      FX.toast('可在本机开放区窗口添加资源');
      return;
    }
    if (cmd === 'add') {
      const anchor = el || node(local)?.querySelector('[data-command="add"]');
      if (anchor) addMenu(anchor);
      return;
    }
    if (cmd === 'receive' || cmd === 'receive-as') {
      receive(cmd === 'receive-as');
      return;
    }
    if (cmd === 'copy') {
      copy();
      return;
    }
    if (cmd === 'paste') {
      Temporary.pasteCurrent();
      return;
    }
    if (cmd === 'options') {
      FX.menu(el, [{
        label: '显示项目复选框', icon: 'check', checked: showItemChecks,
        run() {
          applyItemChecks(!showItemChecks);
          try { localStorage.setItem(checksKey, showItemChecks ? 'on' : 'off'); } catch { /* Session only. */ }
          node(side)?.querySelector('.commander-table')?.focus({ preventScroll: true });
        },
      }]);
      return;
    }
    if (cmd === 'view' || cmd === 'sort') {
      const values = cmd === 'view' ? ResourceView.views : ResourceView.sorts;
      const entries = Object.entries(values).map(([key, label]) => ({
        label,
        icon: s[cmd] === key ? 'check' : cmd === 'view' && key === 'icons' ? 'grid' : 'list',
        run: () => updateDisplay(side, cmd, key),
      }));
      if (cmd === 'sort') {
        entries.push({ separator: true });
        for (const [descending, label] of [
          [false, '升序'],
          [true, '降序'],
        ]) {
          entries.push({
            label,
            icon: s.descending === descending ? 'check' : 'sort',
            run: () => updateDisplay(side, 'descending', descending),
          });
        }
      }
      FX.menu(el, entries);
      return;
    }
    if (cmd === 'access') {
      FX.go('access');
      return;
    }
    if (cmd === 'transfers') {
      FX.go('transfers');
      return;
    }
    if (cmd === 'peer-actions') {
      if (el) peerActions(el);
      return;
    }
    if (cmd === 'destination') {
      FX.pickFolder((folder) => {
        if (folder) {
          return FX.saveSettings({destination:folder}).then(() => FX.toast('已更改默认接收位置'));
        }
      });
      return;
    }
    if (cmd === 'remove') {
      removeLocal();
      return;
    }
    if (cmd === 'up') {
      enterDepth(side, s.path.length - 1);
      return;
    }
    if (cmd === 'rename') {
      if (side === remote && peerId) Permissions.rename(peerId);
      else FX.toast('可在设备栏为外部设备设置本机备注');
      return;
    }
    if (cmd === 'preview') {
      const items = selected(side);
      const item = items.find((r) => r.id === s.cursor) || items[0];
      if (item) open(side, item);
      else FX.toast('请先选择要查看的资源');
    }
  }
  function contextMenu(side, item, el, event) {
    activate(side);
    const s = state(side);
    if (!s.selection.has(item.id)) choose(side, item, false, false);
    const picks = selected(side),
      single = picks.length === 1,
      valid = picks.some((r) => !r.invalid);
    const options = [];
    if (single)
      options.push({
        label: item.type === 'folder' ? '打开文件夹' : item.temp ? '预览' : '资源信息',
        icon: 'info',
        run: () => open(side, item),
      });
    if (valid) options.push({ label: '复制', icon: 'copy', run: copy });
    if (side === remote && valid)
      options.push(
        { label: '获取到默认位置', icon: 'download', run: () => receive() },
        { label: '获取到…', icon: 'folder', run: () => receive(true) },
      );
    if (side === local && !s.path.length) {
      options.push({ label: '移出开放区', icon: 'trash', run: removeLocal });
    }
    if (!options.length) {
      options.push({label: '选择信息', icon: 'info', run: () =>
        FX.dialog('选择信息', '<p>' + h(countLabel(side, rows(side, false).all)) + '</p>', [{label: '关闭'}])});
    }
    const rect = el.getBoundingClientRect();
    FX.menu(node(side).querySelector('.commander-table'), options,
      event ? { x: event.clientX, y: event.clientY } : { x: rect.left + 12, y: rect.bottom });
  }
  function activeDrag(token) {
    if (!token) return null;
    let entry;
    try {
      entry = JSON.parse(localStorage.getItem(dragKey));
    } catch {
      entry = dragging;
    }
    return entry?.token === token && entry.session === FX.sessionId && Date.now() <= entry.expires
      ? entry
      : null;
  }
  function releaseDrag(token) {
    try {
      if (JSON.parse(localStorage.getItem(dragKey))?.token === token) localStorage.removeItem(dragKey);
    } catch {
      /* storage is optional for same-window dragging */
    }
    if (dragging?.token === token) dragging = null;
  }
  function dragNative(snapshot, token, visual) {
    FX.run(FX.call('dragResources', { ...snapshot, token, ...visual }).then(result => {
      if (result?.token) preparedDrag = { ...snapshot, token: result.token, until: Date.now() + 110000 };
      else if (preparedDrag?.token === token) preparedDrag = null;
      if (result?.ready) FX.toast('资源已就绪，请再拖一次');
    }));
  }
  function rememberDrag(snapshot, native) {
    dragging = {...snapshot, native, token: crypto.randomUUID(), session: FX.sessionId, expires: Date.now() + 120000};
    try {
      localStorage.setItem(dragKey, JSON.stringify(dragging));
    } catch {}
    return dragging.token;
  }
  function verticalNeighbor(side, current, step) {
    const cards = node(side).querySelectorAll('tr[data-id]');
    const origin = cards[current].getBoundingClientRect();
    let adjacentTop,
      nearest = current,
      distance = Infinity;
    for (let i = current + step; i >= 0 && i < cards.length; i += step) {
      const rect = cards[i].getBoundingClientRect();
      if (rect.top === origin.top) continue;
      if (adjacentTop !== undefined && rect.top !== adjacentTop) break;
      adjacentTop = rect.top;
      const offset = Math.abs(rect.left - origin.left);
      if (offset < distance) {
        nearest = i;
        distance = offset;
      }
    }
    return nearest;
  }
  function key(e) {
    if (e.defaultPrevented || document.querySelector('dialog[open]') || e.target.closest?.('[role=menu]')) return false;
    const owner = e.target.closest?.('.filepane'),
      field = e.target.closest?.('button,a');
    const k = e.key.toLowerCase(),
      ctrl = e.ctrlKey || e.metaKey;
    const side = focused(),
      s = state(side);
    if (k === 'f5' && !e.altKey) command('refresh');
    else if (k === 'f3' || (ctrl && k === 'f' && !e.altKey)) command('filter');
    else if (e.altKey && !ctrl && ['arrowleft', 'arrowright', 'arrowup'].includes(k)) {
      if (k === 'arrowup') enterDepth(side, s.path.length - 1);
      else historyMove(side, k === 'arrowright');
    } else if (e.target.closest?.('input,textarea,select,[contenteditable=true],.rp-side,.rp-divider,[data-rp-tools]'))
      return false;
    else if (k === 'tab' && owner && !field && !fixedSide()) focus(side === local ? remote : local);
    else if (k === 'f7') command('add');
    else if (!owner || field || !accessible(side) || e.altKey) return false;
    else if (k === 'backspace') historyMove(side, false);
    else if (ctrl && k === 'c') copy();
    else if (e.shiftKey && k === 'f10') {
      const visible = rows(side).all;
      const item = visible.find(r => r.id === s.cursor && s.selection.has(r.id))
        || visible.find(r => s.selection.has(r.id)) || visible.find(r => r.id === s.cursor);
      const el = item && document.getElementById('row-' + side + '-' + item.id);
      if (el) {
        el.scrollIntoView({block: 'nearest'});
        contextMenu(side, item, el);
      }
    } else if (ctrl && k === 'a') {
      selectAll(side);
    } else if (k === 'escape') {
      clear(side);
      paintSelection(side);
    } else if (k === 'delete' && side === local) {
      removeLocal();
    } else if (k === 'enter') {
      command('preview');
    } else if (k === ' ') {
      choose(
        side,
        rows(side).all.find((r) => r.id === s.cursor),
        true,
        false,
      );
    } else if (
      ['arrowup', 'arrowdown', 'home', 'end'].includes(k) ||
      (['icons', 'tiles'].includes(s.view) && ['arrowleft', 'arrowright'].includes(k))
    ) {
      const list = rows(side).all,
        current = list.findIndex((r) => r.id === s.cursor);
      const step = k === 'arrowup' || k === 'arrowleft' ? -1 : 1;
      let index = Math.max(0, Math.min(list.length - 1, current + step));
      if (k === 'end') index = list.length - 1;
      else if (k === 'home' || current < 0) index = 0;
      else if (['icons', 'tiles'].includes(s.view) && (k === 'arrowup' || k === 'arrowdown'))
        index = verticalNeighbor(side, current, step);
      const item = list[index];
      choose(side, item, ctrl, e.shiftKey, ctrl && !e.shiftKey);
      if (item) document.getElementById('row-' + side + '-' + item.id)?.scrollIntoView({ block: 'nearest' });
    } else return false;
    e.preventDefault();
    return true;
  }
  function updateDisplay(side, setting, value) {
    const s = state(side);
    if (setting === 'sort' && s.sort !== value) s.descending = false;
    s[setting] = value;
    ResourceView.save(side === local ? local : peerId, s);
    s.scroll = 0;
    repaint(side, '.commander-table');
    if (s.cursor)
      document.getElementById('row-' + side + '-' + s.cursor)?.scrollIntoView({ block: 'nearest' });
  }
  function bindPane(side) {
    const p = node(side);
    if (!p) return;
    const s = state(side),
      scroller = p.querySelector('.pane-scroll');
    if (fixedSide()) ResourcePanes.bind(p, paneAdapter(side));
    ResourceMarquee.bind(scroller, s, () => paintSelection(side));
    MediaPreviews.bind(scroller);
    scroller.scrollTop = s.scroll;
    scroller.onscroll = () => {
      if (scroller.isConnected) s.scroll = scroller.scrollTop;
    };
    p.onpointerdown = () => { ++locateVersion; activate(side); };
    p.onfocusin = () => activate(side);
    p.onchange = (e) => {
      if (e.target.matches('.peer-select select')) selectPeer(e.target.value);
    };
    p.oninput = (e) => {
      if (!e.target.matches('.pane-search input')) return;
      s.query = e.target.value;
      s.scroll = 0;
      retainVisibleSelection(side);
      scroller.innerHTML = body(side);
      MediaPreviews.bind(scroller);
      scroller.scrollTop = 0;
      const volume = p.querySelector('.pane-volume');
      if (volume) volume.textContent = byteLabel(rows(side, false).all.reduce((n, r) => n + (ResourceView.size(r) || 0), 0));
      paintSelection(side);
    };
    const itemFor = (el) => el && rows(side, false).all.find((r) => r.id === el.dataset.id);
    p.onclick = (e) => {
      if (e.target.hasAttribute('data-select-all')) {
        if (e.target.checked) selectAll(side);
        else {
          clear(side);
          paintSelection(side);
        }
        return;
      }
      const control = e.target.closest('[data-command],[data-depth],[data-scope],[data-sort]');
      if (control) {
        activate(side);
        if (control.dataset.command) command(control.dataset.command, control);
        else if (control.dataset.depth !== undefined) enterDepth(side, Number(control.dataset.depth));
        else if (control.dataset.scope) {
          s.scope = control.dataset.scope;
          s.scroll = 0;
          retainVisibleSelection(side);
          repaint(side, '.commander-table');
        } else if (control.dataset.sort) {
          const sort = control.dataset.sort;
          if (s.sort === sort) updateDisplay(side, 'descending', !s.descending);
          else updateDisplay(side, 'sort', sort);
        }
        return;
      }
      const row = e.target.closest('.commander-row');
      if (row) {
        activate(side);
        choose(
          side,
          itemFor(row),
          e.ctrlKey || e.metaKey || e.target.matches('input[type=checkbox]'),
          e.shiftKey,
        );
        p.querySelector('table').focus({ preventScroll: true });
      }
    };
    p.ondblclick = (e) => {
      const r = itemFor(e.target.closest('.commander-row'));
      if (r) open(side, r);
    };
    p.oncontextmenu = (e) => {
      const el = e.target.closest('.commander-row'),
        r = itemFor(el);
      if (r) {
        e.preventDefault();
        contextMenu(side, r, el, e);
      }
    };
    p.ondragstart = (e) => {
      const row = e.target.closest('.commander-row');
      const r = itemFor(row);
      if (!r || r.invalid || !accessible(side)) {
        e.preventDefault();
        return;
      }
      if (!s.selection.has(r.id)) choose(side, r, false, false);
      const snapshot = {peer: endpoint(side), ids: selected(side).filter(item => !item.invalid).map(item => item.id)};
      const ready = preparedDrag?.peer === snapshot.peer && Date.now() < preparedDrag.until &&
        preparedDrag.ids.length === snapshot.ids.length && preparedDrag.ids.every((id, i) => id === snapshot.ids[i]);
      if (window.FaxNative) {
        e.preventDefault();
        // Reuse the thumbnail already displayed on the grabbed row. Drag feedback must never fetch content.
        const thumbnail = row.querySelector('.kind.has-thumbnail img')?.currentSrc || '';
        const visual = {
          visualName: r.name,
          visualDirectory: r.type === 'folder',
          visualThumbnail: thumbnail.length <= 400 * 1024 && /^data:image\/(?:png|jpeg);base64,/i.test(thumbnail) ? thumbnail : '',
        };
        if (side === local) dragNative(snapshot, ready ? preparedDrag.token : null, visual);
        else {
          const token = rememberDrag(snapshot, true);
          document.body.classList.add('dragging-remote-copy');
          FX.run(FX.call('dragResources', {...snapshot, token, ...visual})
            .finally(() => {
              document.body.classList.remove('dragging-remote-copy');
              setTimeout(() => releaseDrag(token), 500);
            }));
        }
        return;
      }
      if (side !== remote) {
        e.preventDefault();
        return;
      }
      e.dataTransfer.setData(dragType, rememberDrag(snapshot, false));
      e.dataTransfer.effectAllowed = 'copy';
    };
    p.ondragend = () => {
      if (dragging && !dragging.native) {
        const token = dragging.token;
        setTimeout(() => releaseDrag(token), 500);
      }
      node(local)?.classList.remove('drop-active');
    };
    if (side === remote) {
      if (peer()) Preferences.bindGate(peer());
    } else {
      p.ondragover = (e) => {
        if (e.dataTransfer.types.includes(dragType) || e.dataTransfer.types.includes('Files')) {
          e.preventDefault();
          e.dataTransfer.dropEffect = 'copy';
          p.classList.add('drop-active');
        }
      };
      p.ondragleave = (e) => {
        if (!p.contains(e.relatedTarget)) p.classList.remove('drop-active');
      };
      p.ondrop = (e) => {
        e.preventDefault();
        p.classList.remove('drop-active');
        if (e.dataTransfer.types.includes(dragType)) {
          const token = e.dataTransfer.getData(dragType);
          const snapshot = activeDrag(token);
          if (snapshot) {
            releaseDrag(token);
            acquireSnapshot(snapshot);
          } else FX.toast('拖动的资源已不可用');
          return;
        }
        const files = Array.from(e.dataTransfer.files);
        if (files.length && window.FaxNative?.registerDropped) {
          FX.run(window.FaxNative.registerDropped(files).then(async (result) => {
            if (result?.nativeDrag) {
              if (result.nativeDrag.peer !== local) acquireSnapshot(result.nativeDrag);
              return;
            }
            await showRegistered('files');
            FX.toast('已登记拖入的资源');
          }).catch(() => FX.toast('未能登记拖入的项目，请通过添加菜单选择原件')));
        } else FX.toast('请通过添加菜单选择要开放的原件');
      };
    }
  }
  function bind() {
    bindPane(local);
    bindPane(remote);
    for (const side of [local, remote]) if (node(side) && accessible(side)) paintSelection(side);
    if (restoring) restoreFocus(restoring);
    else if (fixedSide() && initialPeerFocus) focus(fixedSide());
    initialPeerFocus = false;
    restoring = null;
  }
  return {
    render,
    bind,
    key,
    focus,
    focused,
    selectPeer,
    currentPeer,
    copy,
    pasteReference: acquireSnapshot,
    command,
    showRegistered,
    refreshDirectories,
  };
})();

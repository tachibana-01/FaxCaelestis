'use strict';

// Only independent RA windows create this workspace. Each window stays with one peer.
window.ResourcePanes = (() => {
  const widths = { nav: 178, inspector: 242 };
  const storageKey = (id) => 'fax.ra.panes.v1.' + id;
  const modes = { details: '详细信息', preview: '预览' };
  const perPeer = new Map();
  const bindings = new WeakMap();
  let sizeObserver;
  const names = new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' });
  const root = '[]';
  const keyOf = (path) => JSON.stringify(path.map((item) => item.id));
  const h = (text) => FX.esc(text);
  const icon = (name, size = 15) => FX.icon(name, size);

  function preferences(id) {
    if (perPeer.has(id)) return perPeer.get(id);
    let stored;
    try { stored = JSON.parse(localStorage.getItem(storageKey(id))); } catch {}
    const width = (key) => Number.isFinite(stored?.[key]) ? stored[key] : widths[key];
    const prefs = {
      navOpen: stored?.navOpen === true,
      mode: Object.hasOwn(modes, stored?.mode) ? stored.mode : null,
      nav: width('nav'), inspector: width('inspector'),
      pins: Array.isArray(stored?.pins) ? stored.pins.filter((ids) =>
        Array.isArray(ids) && ids.length && ids.every(id => typeof id === 'string')) : [],
      priority: stored?.priority === 'nav' ? 'nav' : 'inspector',
      expanded: new Set([root]),
    };
    perPeer.set(id, prefs);
    return prefs;
  }
  function save(id, prefs) {
    const { expanded, ...stored } = prefs;
    try { localStorage.setItem(storageKey(id), JSON.stringify(stored)); } catch {}
  }
  function tools() {
    return '<button type="button" class="display-tool rp-tools" data-rp-tools aria-haspopup="menu" aria-expanded="false" aria-label="窗格" title="窗格 · 导航、详细信息和预览">' +
      icon('panel') + '<span>窗格</span></button>';
  }
  const closeButton = (side, label) => '<button type="button" class="rp-tool" data-rp-close="' + side +
    '" aria-label="关闭' + label + '" title="关闭' + label + '">' + icon('x', 14) + '</button>';
  function separator(side, label) {
    return '<div class="rp-divider" data-rp-divider="' + side + '" tabindex="0" role="separator" aria-label="调整' +
      label + '宽度" aria-orientation="vertical" title="拖动或按左右方向键调整宽度" hidden></div>';
  }
  const tab = (side, glyph, label) => '<button type="button" data-rp-expand="' + side + '" class="rp-tab" aria-label="展开' +
    label + '" title="展开' + label + '">' + icon(glyph) + '</button>';
  function layout(side, centerHtml, adapter) {
    if (!adapter.accessible) return centerHtml;
    return '<div class="rp-workspace">' +
      '<aside class="rp-side rp-nav" data-rp-side="nav" aria-label="导航窗格" hidden>' +
      tab('nav', 'panel', '导航窗格') +
      '<div class="rp-head"><strong>导航</strong><button type="button" class="rp-tool" data-rp-pin aria-label="固定当前目录" title="固定当前目录">' +
      icon('pin') + '</button>' + closeButton('nav', '导航窗格') + '</div>' +
      '<div class="rp-nav-body"></div></aside>' + separator('nav', '导航窗格') + centerHtml +
      separator('inspector', '右侧窗格') +
      '<aside class="rp-side rp-inspector" data-rp-side="inspector" aria-label="右侧窗格" hidden>' +
      tab('inspector', 'info', '右侧窗格') +
      '<div class="rp-head"><div class="rp-modes" role="group" aria-label="右侧窗格模式">' +
      Object.entries(modes).map(([value, label]) => '<button type="button" data-rp-mode="' + value + '">' + label + '</button>').join('') +
      '</div>' + closeButton('inspector', '右侧窗格') + '</div><div class="rp-inspector-body"></div></aside></div>';
  }
  // Resolve just one recorded route against the current RA. Stored shortcuts contain IDs only.
  function resolve(adapter, ids) {
    if (!adapter.accessible) return null;
    const path = [];
    for (const id of ids) {
      const items = path.length ? path.at(-1).children || [] : adapter.rootItems;
      const item = items.find(entry => entry.id === id && entry.type === 'folder' && !entry.invalid);
      if (!item) return null;
      path.push(item);
    }
    return path;
  }
  function renderTree(binding) {
    const { shell, adapter, prefs } = binding;
    const nav = shell.querySelector('.rp-nav-body');
    const active = keyOf(adapter.path);
    const previous = nav.querySelector('[role=treeitem]:focus')?.dataset.rpGo;
    const scroll = nav.scrollTop;
    if (active !== binding.treePath) {
      for (let n = 0; n < adapter.path.length; n++) prefs.expanded.add(keyOf(adapter.path.slice(0, n)));
    }
    binding.treePath = active;
    const pins = [];
    for (const ids of prefs.pins) {
      const path = resolve(adapter, ids);
      if (!path) continue;
      const key = h(JSON.stringify(ids));
      const label = h(path.at(-1).name);
      const location = h(['开放区', ...path.map(item => item.name)].join(' / '));
      pins.push('<li><button type="button" data-rp-pin-go="' + key + '" title="' + location + '">' +
        icon('pin', 13) + '<span>' + label + '</span></button></li>');
    }
    let tree = '';
    function branch(path, depth) {
      const item = path.at(-1);
      const key = keyOf(path);
      const expanded = prefs.expanded.has(key);
      // Inspect the next level only when the user expands this branch.
      const folders = expanded ? (item ? item.children || [] : adapter.rootItems)
        .filter(entry => entry.type === 'folder' && !entry.invalid).sort((a, b) => names.compare(a.name, b.name)) : [];
      const canExpand = !expanded || folders.length > 0;
      const name = item?.name || '开放区';
      tree += '<div role="treeitem" tabindex="-1" data-rp-go="' + h(key) + '" aria-level="' + (depth + 1) +
        '" aria-label="' + h(name) + '"' + (canExpand ? ' aria-expanded="' + expanded + '"' : '') +
        (key === active ? ' aria-current="location"' : '') + ' style="--depth:' + depth + '" title="' + h(name) +
        '"><span class="rp-fold" ' + (canExpand ? 'data-rp-fold' : '') + '>' +
        (canExpand ? icon(expanded ? 'down' : 'right', 12) : '') + '</span>' + icon(item ? 'folder' : 'home') +
        '<span class="rp-name">' + h(name) + '</span></div>';
      for (const child of folders) branch([...path, child], depth + 1);
    }
    branch([], 0);
    nav.innerHTML = (pins.length ? '<div class="rp-group">固定目录</div><ul class="rp-pins">' + pins.join('') + '</ul>' : '') +
      '<div role="tree" aria-label="开放区目录">' + tree + '</div>';
    const rows = Array.from(nav.querySelectorAll('[role=treeitem]'));
    const current = rows.find(row => row.dataset.rpGo === previous) ||
      rows.find(row => row.dataset.rpGo === active) || rows[0];
    current.tabIndex = 0;
    if (previous) current.focus({ preventScroll: true });
    nav.scrollTop = scroll;
    if (!previous && binding.revealTree) current.scrollIntoView({block:'nearest', inline:'nearest'});
    binding.revealTree = false;
    const pin = shell.querySelector('[data-rp-pin]');
    pin.disabled = !adapter.path.length;
    const pinned = prefs.pins.some(ids => JSON.stringify(ids) === active);
    pin.setAttribute('aria-pressed', String(pinned));
    pin.title = pinned ? '取消固定当前目录' : '固定当前目录';
    pin.setAttribute('aria-label', pin.title);
  }
  function grid(binding) {
    return binding.p.querySelector('.commander-table');
  }
  const mainListFocus = (binding) => grid(binding)?.focus({ preventScroll: true });
  function renderInspector(binding) {
    const {shell, prefs, adapter} = binding;
    const target = shell.querySelector('.rp-inspector-body');
    ResourceInspector.render(target, binding.compactInspector || !prefs.mode ? 'closed' : prefs.mode, adapter);
  }
  function updateShell(binding) {
    const {shell, prefs} = binding;
    shell.dataset.priority = prefs.priority;
    shell.dataset.both = String(prefs.navOpen && Boolean(prefs.mode));
    for (const side of ['nav', 'inspector']) {
      const on = side === 'nav' ? prefs.navOpen : Boolean(prefs.mode);
      shell.querySelector('[data-rp-side="' + side + '"]').hidden = !on;
      const separator = shell.querySelector('[data-rp-divider="' + side + '"]');
      separator.hidden = !on;
      shell.style.setProperty('--rp-' + side + '-width', prefs[side] + 'px');
    }
    shell.querySelectorAll('[data-rp-mode]').forEach(button => {
      button.setAttribute('aria-pressed', String(button.dataset.rpMode === prefs.mode));
    });
    binding.compactNav = Boolean(prefs.navOpen && shell.querySelector('[data-rp-expand="nav"]').offsetWidth);
    if (prefs.navOpen && !binding.compactNav) renderTree(binding);
    binding.compactInspector = Boolean(prefs.mode && shell.querySelector('[data-rp-expand="inspector"]').offsetWidth);
    renderInspector(binding);
    if (binding.tool) binding.tool.classList.toggle('rp-enabled', prefs.navOpen || Boolean(prefs.mode));
  }
  function setOpen(binding, side, mode) {
    const {prefs} = binding;
    if (side === 'nav') prefs.navOpen = !prefs.navOpen;
    else prefs.mode = mode;
    if ((side === 'nav' && prefs.navOpen) || (side === 'inspector' && prefs.mode)) prefs.priority = side;
    binding.revealTree = side === 'nav' && prefs.navOpen;
    updateShell(binding);
    save(binding.adapter.peerId, prefs);
    mainListFocus(binding);
  }
  function changeWidth(binding, el, value, commit) {
    const side = el.dataset.rpDivider;
    const max = Math.floor(binding.shell.clientWidth * (side === 'nav' ? 0.32 : 0.40));
    const min = side === 'nav' ? 128 : 158;
    const width = Math.min(max, Math.max(min, Math.round(value)));
    binding.prefs[side] = width;
    binding.shell.style.setProperty('--rp-' + side + '-width', width + 'px');
    el.setAttribute('aria-valuenow', String(width));
    if (commit) save(binding.adapter.peerId, binding.prefs);
  }
  function bindDivider(binding, el) {
    const side = el.dataset.rpDivider;
    const panel = binding.shell.querySelector('[data-rp-side="' + side + '"]');
    const direction = side === 'nav' ? 1 : -1;
    el.addEventListener('pointerdown', down => {
      if (down.button !== 0) return;
      down.preventDefault();
      const start = panel.getBoundingClientRect().width;
      el.setPointerCapture(down.pointerId);
      const move = event => {
        if (event.pointerId === down.pointerId) changeWidth(binding, el, start + direction * (event.clientX - down.clientX), false);
      };
      const end = event => {
        if (event.pointerId !== down.pointerId) return;
        el.removeEventListener('pointermove', move);
        el.removeEventListener('lostpointercapture', end);
        binding.shell.classList.remove('rp-resizing');
        save(binding.adapter.peerId, binding.prefs);
      };
      binding.shell.classList.add('rp-resizing');
      el.addEventListener('pointermove', move);
      el.addEventListener('lostpointercapture', end);
    });
    el.addEventListener('keydown', event => {
      if (!['ArrowLeft', 'ArrowRight'].includes(event.key) || event.altKey || event.ctrlKey || event.shiftKey) return;
      event.preventDefault();
      event.stopPropagation();
      changeWidth(binding, el, panel.offsetWidth + direction * (event.key === 'ArrowRight' ? 12 : -12), true);
    });
  }
  function toggleBranch(binding, key) {
    const expanded = binding.prefs.expanded;
    if (!expanded.delete(key)) expanded.add(key);
    renderTree(binding);
  }
  function navigate(binding, key) {
    const path = resolve(binding.adapter, JSON.parse(key));
    if (path) binding.adapter.navigate(path);
  }
  function treeKey(binding, event) {
    const row = event.target.closest('[data-rp-go]');
    if (!row || event.altKey || event.ctrlKey || event.shiftKey || event.metaKey) return;
    const key = row.dataset.rpGo;
    const rows = Array.from(binding.shell.querySelectorAll('[data-rp-go]'));
    const index = rows.indexOf(row);
    const expanded = row.getAttribute('aria-expanded');
    let target = row;
    switch (event.key) {
      case 'Enter': case ' ': navigate(binding, key); break;
      case 'ArrowUp': target = rows[Math.max(0, index - 1)]; break;
      case 'ArrowDown': target = rows[Math.min(rows.length - 1, index + 1)]; break;
      case 'Home': target = rows[0]; break;
      case 'End': target = rows.at(-1); break;
      case 'ArrowRight':
        if (expanded === 'false') toggleBranch(binding, key);
        else if (expanded === 'true') target = rows[index + 1];
        break;
      case 'ArrowLeft':
        if (expanded === 'true') toggleBranch(binding, key);
        else {
          const parent = JSON.stringify(JSON.parse(key).slice(0, -1));
          target = rows.find(candidate => candidate.dataset.rpGo === parent);
        }
        break;
      default: return;
    }
    event.preventDefault();
    event.stopPropagation();
    if (target && target !== row) {
      row.tabIndex = -1;
      target.tabIndex = 0;
      target.focus();
    }
  }
  function bind(p, adapter) {
    const shell = p?.querySelector('.rp-workspace');
    if (!bindings.has(p)) sizeObserver?.disconnect();
    if (!shell || !adapter.accessible || bindings.has(p)) return;
    const prefs = preferences(adapter.peerId);
    const tool = p.querySelector('[data-rp-tools]');
    const binding = {p, shell, prefs, tool, adapter, treePath:null, revealTree:true};
    bindings.set(p, binding);
    tool?.addEventListener('click', () => {
      FX.menu(tool, [
        {label:'导航窗格', icon:'check', checked:prefs.navOpen, run:() => setOpen(binding, 'nav')},
        {separator:true},
        ...Object.entries(modes).map(([mode, label]) => ({
          label:label + '窗格', icon:'check', checked:prefs.mode === mode,
          run:() => setOpen(binding, 'inspector', prefs.mode === mode ? null : mode),
        })),
      ]);
    });
    shell.addEventListener('keydown', event => treeKey(binding, event));
    shell.addEventListener('click', event => {
      const control = event.target.closest('[data-rp-close],[data-rp-mode],[data-rp-expand],[data-rp-go],[data-rp-pin-go],[data-rp-pin]');
      if (!control) return;
      const d = control.dataset;
      if (d.rpClose) setOpen(binding, d.rpClose, null);
      else if (d.rpMode) setOpen(binding, 'inspector', d.rpMode);
      else if (d.rpExpand) {
        prefs.priority = d.rpExpand;
        updateShell(binding);
        save(adapter.peerId, prefs);
        if (d.rpExpand === 'nav') shell.querySelector('[role=treeitem][tabindex="0"]')?.focus();
        else mainListFocus(binding);
      } else if (d.rpGo) {
        if (event.target.closest('[data-rp-fold]')) toggleBranch(binding, d.rpGo);
        else navigate(binding, d.rpGo);
      } else if (d.rpPinGo) navigate(binding, d.rpPinGo);
      else if (control.hasAttribute('data-rp-pin') && binding.adapter.path.length) {
        const key = keyOf(binding.adapter.path);
        const index = prefs.pins.findIndex(ids => JSON.stringify(ids) === key);
        if (index === -1) prefs.pins.push(JSON.parse(key));
        else prefs.pins.splice(index, 1);
        renderTree(binding);
        save(binding.adapter.peerId, prefs);
      }
    });
    shell.querySelectorAll('[data-rp-divider]').forEach(el => bindDivider(binding, el));
    updateShell(binding);
    sizeObserver = new ResizeObserver(() => {
      if (!shell.isConnected) return;
      const compactNav = Boolean(prefs.navOpen && shell.querySelector('[data-rp-expand="nav"]').offsetWidth);
      if (compactNav !== binding.compactNav) {
        binding.compactNav = compactNav;
        if (prefs.navOpen && !compactNav) renderTree(binding);
      }
      const compact = Boolean(prefs.mode && shell.querySelector('[data-rp-expand="inspector"]').offsetWidth);
      if (compact !== binding.compactInspector) {
        binding.compactInspector = compact;
        renderInspector(binding);
      }
    });
    sizeObserver.observe(shell);
  }
  function update(p, adapter) {
    const binding = bindings.get(p);
    if (!binding) return;
    binding.adapter = adapter;
    if (!adapter.accessible) return;
    if (binding.prefs.navOpen && !binding.compactNav && binding.treePath !== keyOf(adapter.path)) renderTree(binding);
    if (binding.prefs.mode && !binding.compactInspector) renderInspector(binding);
  }
  return {tools, layout, bind, update};
})();

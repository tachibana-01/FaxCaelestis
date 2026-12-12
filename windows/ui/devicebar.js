// Both launch forms share one transient selection. Device and access state
// belongs to the host; opening a browser window never changes either.
window.DeviceBar = (() => {
  'use strict';
  let selected = 'local';
  let searchMode = 'devices', query = '';

  const local = { id: 'local', name: '本机开放区', online: true, local: true };
  const folded = (s) => (s || '').normalize('NFKC').toLocaleLowerCase();
  function entries(rail) {
    const peers = FX.peers.filter(p => p.online || p.pinOrder || p.alias || p.pass || p.list === 'white' || p.list === 'black');
    const term = rail && searchMode === 'devices' && folded(query.trim());
    if (term) {
      return peers.filter(p => folded(p.name).includes(term) || folded(p.alias).includes(term))
        .sort((a,b) => (a.alias || a.name).localeCompare(b.alias || b.name));
    }
    if (rail) peers.sort((a,b) => (b.pinOrder || 0) - (a.pinOrder || 0) || Number(b.online) - Number(a.online));
    return peers;
  }

  function item(device, rail) {
    const chosen = device.id === selected;
    const id = FX.esc(device.id);
    const name = FX.esc(device.alias || device.name);
    const term = rail && searchMode === 'devices' && folded(query.trim());
    const originalMatch = term && device.alias && !folded(device.alias).includes(term) && folded(device.name).includes(term);
    const hint = device.local ? '' : FX.esc(FX.nameHint(device.id) || (originalMatch ? device.name : ''));
    const status = device.local ? '本机' : device.online ? 'Online' : 'Offline';
    const icon = !device.local && !device.platform ? 'link'
      : ['android','ios'].includes(device.platform) ? 'phone' : 'desktop';
    return (
      '<button type="button" role="option" data-open-peer="' +
      id +
      '" aria-selected="' +
      chosen +
      '" tabindex="' +
      (chosen ? '0' : '-1') +
      '" title="' +
      (hint ? name + ' · ' + hint : name) +
      ' · ' +
      status +
      '">' +
      '<span class="db-icon">' +
      FX.icon(icon, 20) +
      '</span><span class="db-caption"><strong>' +
      name +
      '</strong><small>' +
      (device.local ? '' : '<i class="db-dot' + (device.online ? '' : ' db-off') + '"></i>') +
      (device.local ? FX.esc(FX.localDevice.name) : status) +
      (hint ? '<span class="db-hint">' + hint + '</span>' : '') +
      '</small></span>' +
      (rail && device.pinOrder ? '<span class="db-pin" title="已置顶" aria-label="已置顶">' + FX.icon('pin',13) + '</span>' : '') +
      '<span class="db-open" title="资源窗口已打开"' +
      (FX.isResourceOpen(device.id) ? '' : ' hidden') + ' aria-label="资源窗口已打开">' +
      FX.icon('layers', 14) + '</span></button>'
    );
  }

  function peerItems(peers, rail) {
    if (selected !== 'local' && !peers.some(p => p.id === selected)) selected = 'local';
    if (rail && !peers.length && searchMode === 'devices' && query.trim()) return '<p class="db-empty" role="status">没有匹配的设备</p>';
    return peers.map(p => item(p,rail)).join('');
  }

  function searchForm() {
    return '<form class="db-search" role="search" aria-label="搜索设备或文件">' +
      '<select data-rail-search-mode aria-label="搜索范围"><option value="devices">设备</option><option value="files">文件</option></select>' +
      '<input type="search" data-rail-query maxlength="256" autocomplete="off" spellcheck="false">' +
      '<button type="submit" data-rail-search-submit>' + FX.icon('search',15) + '</button></form>';
  }

  function render(mode) {
    const rail = mode === 'rail';
    const peers = peerItems(entries(rail), rail);
    return (
      '<section class="devicebar db-' +
      (rail ? 'rail' : 'strip') +
      '" aria-label="设备启动器">' +
      '<header class="db-head"><span class="db-brand">' +
      FX.icon('brand', 20) +
      '<b>FaxCaelestis</b></span>' +
      '<span class="db-controls"><select data-layout-picker aria-label="窗口模式"><option value="work">双栏工作台</option>' +
      '<option value="strip"' +
      (!rail ? ' selected' : '') +
      '>横向设备条</option>' +
      '<option value="rail"' +
      (rail ? ' selected' : '') +
      '>纵向设备条</option></select>' +
      '<button type="button" data-devicebar-menu title="更多操作" aria-label="更多操作" aria-haspopup="menu">' +
      FX.icon('more', 17) +
      '</button></span></header>' +
      (rail ? '<div class="db-local" role="listbox" aria-label="本机">' + item(local,true) + '</div>' + searchForm() : '') +
      '<div class="db-roster" role="listbox" aria-label="' + (rail ? '外部设备' : '设备') + '" aria-orientation="' +
      (rail ? 'vertical' : 'horizontal') +
      '">' +
      (rail ? peers : item(local,false) + peers) +
      '</div><footer class="db-foot"><span>双击设备打开文件窗口</span><span><span data-online-count>' +
      FX.peers.filter(d => d.online).length + '</span> 台外部设备在线</span></footer></section>'
    );
  }

  // Keep the input DOM node alive while a snapshot arrives, including during IME composition.
  function updateRail(bar) {
    const roster = bar.querySelector('.db-roster');
    const restoreOption = bar.contains(document.activeElement) && document.activeElement.matches('[data-open-peer]');
    const top = roster.scrollTop;
    roster.innerHTML = peerItems(entries(true),true);
    bar.querySelector('.db-local').innerHTML = item(local,true);
    bar.querySelector('[data-online-count]').textContent = FX.peers.filter(p => p.online).length;
    roster.scrollTop = top;
    if (restoreOption) bar.querySelector('[aria-selected="true"]')?.focus({preventScroll:true});
  }

  function bind(mode) {
    const bar = document.querySelector('.devicebar');
    if (!bar || bar.dataset.bound) return;
    bar.dataset.bound = '1';
    const roster = bar.querySelector('.db-roster');
    const rail = mode === 'rail';

    function select(option, focus) {
      if (!option) return;
      selected = option.dataset.openPeer;
      for (const other of bar.querySelectorAll('[data-open-peer]')) {
        const on = other === option;
        other.setAttribute('aria-selected', String(on));
        other.tabIndex = on ? 0 : -1;
      }
      if (focus) {
        option.focus({ preventScroll: true });
        option.scrollIntoView({ block: 'nearest', inline: 'nearest' });
      }
    }

    bar.addEventListener('click', (e) => select(e.target.closest('[data-open-peer]'), true));
    bar.addEventListener('dblclick', (e) => {
      const option = e.target.closest('[data-open-peer]');
      if (option) FX.openPeer(option.dataset.openPeer);
    });
    bar.addEventListener('contextmenu', (e) => {
      const option = e.target.closest('[data-open-peer]');
      if (!option) return;
      e.preventDefault();
      select(option, true);
      const id = option.dataset.openPeer;
      const device = rail && FX.peers.find(p => p.id === id);
      const pinned = Boolean(device?.pinOrder);
      FX.menu(option, [
        { label: '打开资源窗口', icon: 'folder', run: () => FX.openPeer(id) },
        { label: '设备信息', icon:'info', run:() => Preferences.deviceInfo(id) },
        device && { label: pinned ? '取消置顶' : '置顶', icon:'pin', run:async() => {
          await FX.call('setPinned',{id,pinned:!pinned});
          await FX.refresh(true);
        } },
        id !== 'local' && { label: '本机备注', icon: 'edit', run: () => Permissions.rename(id) },
        ...(mode === 'rail' && id !== 'local' ? Permissions.listMenuItems(id) : []),
      ], { x: e.clientX, y: e.clientY });
    });
    bar.addEventListener('keydown', (e) => {
      const origin = e.target.closest('[data-open-peer]');
      if (!origin) return;
      const keys = mode === 'rail' ? ['ArrowUp', 'ArrowDown'] : ['ArrowLeft', 'ArrowRight'];
      const options = [...bar.querySelectorAll('[data-open-peer]')];
      const index = options.indexOf(origin);
      if (e.key === 'F2' && origin.dataset.openPeer !== 'local') {
        e.preventDefault();
        Permissions.rename(origin.dataset.openPeer);
      } else if (e.key === 'Enter') {
        e.preventDefault();
        if (!e.repeat) FX.openPeer(origin.dataset.openPeer);
      } else if (e.key === 'Home' || e.key === 'End' || keys.includes(e.key)) {
        e.preventDefault();
        const next =
          e.key === 'Home'
            ? 0
            : e.key === 'End'
              ? options.length - 1
              : Math.min(options.length - 1, Math.max(0, index + (e.key === keys[0] ? -1 : 1)));
        select(options[next], true);
      }
    });
    if (rail) {
      const form = bar.querySelector('.db-search');
      const input = form.querySelector('[data-rail-query]');
      const picker = form.querySelector('[data-rail-search-mode]');
      const submit = form.querySelector('[data-rail-search-submit]');
      const updateLabels = () => {
        input.placeholder = searchMode === 'devices' ? '搜索设备' : '搜索文件名';
        input.setAttribute('aria-label',input.placeholder);
        submit.title = searchMode === 'devices' ? '定位匹配的设备' : '搜索文件';
        submit.setAttribute('aria-label',submit.title);
      };
      function clearSearch() {
        input.value = query = '';
        updateRail(bar);
      }
      picker.value = searchMode;
      input.value = query;
      updateLabels();
      picker.onchange = () => {
        searchMode = picker.value;
        updateLabels();
        updateRail(bar);
        input.focus();
      };
      input.oninput = () => {
        query = input.value;
        if (searchMode === 'devices') updateRail(bar);
      };
      input.onkeydown = e => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === 'Escape') {
          e.preventDefault();
          clearSearch();
        } else if (e.key === 'ArrowDown' && searchMode === 'devices') {
          e.preventDefault();
          select(roster.querySelector('[data-open-peer]'),true);
        }
      };
      bar.addEventListener('keydown', e => {
        if (e.key === 'Escape' && query && e.target.closest('[data-open-peer]')) {
          e.preventDefault();
          clearSearch();
          input.focus();
        } else if (e.ctrlKey && !e.altKey && e.key.toLowerCase() === 'f') {
          e.preventDefault();
          input.focus();
          input.select();
        }
      });
      form.onsubmit = e => {
        e.preventDefault();
        if (!query.trim()) { input.focus(); return; }
        if (searchMode === 'files') FX.run(FX.call('openSearch',{query:query.trim()}));
        else select(roster.querySelector('[data-open-peer]'),true);
      };
    }
    if (mode === 'strip') {
      roster.addEventListener(
        'wheel',
        (e) => {
          if (roster.scrollWidth > roster.clientWidth && Math.abs(e.deltaY) > Math.abs(e.deltaX)) {
            e.preventDefault();
            const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? roster.clientWidth : 1;
            roster.scrollLeft += e.deltaY * unit;
          }
        },
        { passive: false },
      );
    }
    bar.querySelector('[data-layout-picker]').onchange = (e) => FX.setLayout(e.target.value);
    const menu = bar.querySelector('[data-devicebar-menu]');
    menu.onclick = () =>
      FX.menu(menu, [
        { label: '连接设备…', icon:'link', run: () => Preferences.connect() },
        { label: '访问权限', icon: 'shield', run: () => FX.go('access') },
        { label: '传输记录', icon: 'transfer', run: () => FX.go('transfers') },
        { label: '设置', icon: 'settings', run: () => FX.go('settings') },
        { separator:true },
        { label:'收至托盘',icon:'down',run:()=>FX.call('hide') },
        { label:'退出 FaxCaelestis',icon:'x',run:()=>FX.call('exit') },
      ]);
  }

  function updateOpen() {
    for (const marker of document.querySelectorAll('.db-open')) {
      marker.hidden = !FX.isResourceOpen(marker.closest('[data-open-peer]').dataset.openPeer);
    }
  }
  return { render, bind, updateRail, updateOpen };
})();

/* Source-side policy is returned by the device that owns this RA. */
window.Permissions = (() => {
  const selected = new Set();
  const modes = {
    free: {
      title: '自由访问',
      code: 'FreePass',
      note: '能连接本机且未被拉黑的设备，均可浏览和获取本机开放的资源。',
    },
    password: {
      title: '密码访问',
      code: 'Password',
      note: '设备首次访问时需要密码。已验证的设备和白名单设备可直接访问。',
    },
    white: {
      title: '仅白名单',
      code: 'Whitelist Only',
      note: '只有白名单设备可以访问。其他设备当前无法通过输入密码取得权限。',
    },
  };
  let filter = 'all';
  let search = '';
  let anchor = null;

  const fx = () => window.FX;
  const esc = (value) => fx().esc(String(value ?? ''));
  const peer = (id) => fx().peers.find((item) => item.id === id);
  const name = (p) => fx().name(p.id) || p.alias || p.name;
  const remembered = (p) => Boolean(p.pinOrder || p.alias || p.pass || p.list === 'white' || p.list === 'black');
  const mode = () => (fx().policy.whiteOnly ? 'white' : fx().policy.password ? 'password' : 'free');
  const modeLabel = () => modes[mode()].title;
  function reason(p) {
    if (!p || p.list === 'black') return 'black';
    if (p.list === 'white') return 'white';
    if (fx().policy.whiteOnly) return 'restricted';
    if (!fx().policy.password) return 'free';
    return p.pass ? 'pass' : 'needed';
  }
  const allowed = (p) => ['white', 'free', 'pass'].includes(reason(p));
  const reasonText = {
    black: '黑名单',
    white: '白名单',
    restricted: '仅限白名单',
    pass: '密码已验证',
    needed: '需要密码',
    free: '自由访问',
  };
  function visible() {
    const q = search.trim().toLocaleLowerCase();
    return fx().peers.filter(
      (p) =>
        (p.online || remembered(p)) &&
        (filter !== 'remembered' || remembered(p)) &&
        (filter !== 'white' || p.list === 'white') &&
        (filter !== 'black' || p.list === 'black') &&
        (!q ||
          [p.name, p.alias, p.id].some((s) =>
            String(s || '')
              .toLocaleLowerCase()
              .includes(q),
          )),
    );
  }
  function decision(p) {
    const key = reason(p);
    return '<span class="pm-tag pm-tag-' + key + '">' + reasonText[key] + '</span>';
  }
  function button(label, action, extra = '') {
    return (
      '<button type="button" class="btn ' + extra + '" data-pm-action="' + action + '">' + label + '</button>'
    );
  }
  function row(p) {
    const id = esc(p.id);
    const active = selected.has(p.id);
    const fallback = p.alias && p.alias !== p.name ? p.name : '';
    return (
      '<tr tabindex="0" data-pm-row="' +
      id +
      '" class="' +
      (active ? 'is-selected' : '') +
      '">' +
      '<td class="pm-check"><input type="checkbox" data-pm-check="' +
      id +
      '" aria-label="选择 ' +
      esc(name(p)) +
      '" ' +
      (active ? 'checked' : '') +
      '></td>' +
      '<td><div class="pm-device"><span class="pm-device-symbol" aria-hidden="true">' +
      fx().icon('desktop', 16) +
      '</span>' +
      '<span><strong>' +
      esc(name(p)) +
      '</strong>' +
      (fallback ? '<small>' + esc(fallback) + '</small>' : '') +
      '</span></div></td>' +
      '<td><span class="pm-presence"><i class="' +
      (p.online ? 'online' : '') +
      '"></i>' +
      (p.online ? 'Online' : 'Offline') +
      '</span></td>' +
      '<td>' +
      decision(p) +
      '</td>' +
      '<td class="pm-end"><button type="button" class="pm-link" data-pm-manage="' +
      id +
      '" aria-label="管理 ' +
      esc(name(p)) +
      '">管理</button></td></tr>'
    );
  }
  function contents() {
    const devices = visible();
    for (const id of selected) if (!devices.some((p) => p.id === id)) selected.delete(id);
    const count = selected.size;
    const list = devices.map(row).join('');
    const selector =
      '<input type="checkbox" data-pm-check-all aria-label="全选当前列表" ' +
      (count && count === devices.length ? 'checked' : '') +
      '>';
    const actions = count
      ? '<div class="pm-bulk"><span>已选 ' +
        count +
        ' 台</span>' +
        button('加白名单', 'batch-white', 'quiet') +
        button('加黑名单', 'batch-black', 'quiet') +
        button('移出名单', 'batch-none', 'quiet') +
        button('清除记录', 'forget', 'quiet') +
        '</div>'
      : '';
    const empty = search || filter !== 'all' ? '没有符合条件的设备' : '目前没有可管理的设备';
    return (
      actions +
      '<table class="pm-table"><thead><tr><th class="pm-check">' +
      selector +
      '</th><th>设备名称</th><th>在线状态</th><th>访问本机的资格</th><th class="pm-end">操作</th></tr></thead>' +
      '<tbody>' +
      list +
      '</tbody></table>' +
      (devices.length ? '' : '<div class="pm-empty">' + empty + '</div>')
    );
  }
  function render() {
    const current = mode();
    const options = Object.entries(modes)
      .map(
        ([key, info]) =>
          '<button type="button" class="pm-option ' +
          (current === key ? 'is-current' : '') +
          '" data-pm-mode="' +
          key +
          '" aria-pressed="' +
          (current === key) +
          '">' +
          '<span><strong>' +
          info.title +
          '</strong><small>' +
          info.code +
          '</small></span><i aria-hidden="true"></i></button>',
      )
      .join('');
    return (
      '<section class="pm-page"><header class="pm-page-head"><h1>访问权限</h1><p>管理其他设备读取本机共享区的资格。</p></header>' +
      '<section class="panel pm-panel"><div class="pm-panel-head"><h2>本机访问模式</h2>' +
      (fx().policy.password ? button('修改密码', 'password', 'quiet') : '') +
      '</div>' +
      '<div class="pm-options" role="group" aria-label="本机访问模式">' +
      options +
      '</div>' +
      '<p class="pm-note">' +
      modes[current].note +
      '</p></section>' +
      '<section class="panel pm-panel pm-records"><div class="pm-panel-head"><h2>设备访问记录</h2>' +
      '<select data-pm-filter aria-label="筛选访问记录">' +
      [
        ['all', '全部设备'],
        ['remembered', '已记住'],
        ['white', '白名单'],
        ['black', '黑名单'],
      ]
        .map(
          ([value, label]) =>
            '<option value="' +
            value +
            '" ' +
            (filter === value ? 'selected' : '') +
            '>' +
            label +
            '</option>',
        )
        .join('') +
      '</select></div>' +
      '<input type="search" class="pm-search" data-pm-search placeholder="搜索设备名称或 ID" aria-label="搜索权限记录" value="' +
      esc(search) +
      '">' +
      '<div class="pm-list" data-pm-list>' +
      contents() +
      '</div></section></section>'
    );
  }
  function refreshTable(focusId) {
    const list = document.querySelector('[data-pm-list]');
    if (!list) return;
    list.innerHTML = contents();
    const check = list.querySelector('[data-pm-check-all]');
    if (check) check.indeterminate = selected.size > 0 && selected.size < visible().length;
    if (focusId)
      [...list.querySelectorAll('[data-pm-row]')]
        .find((r) => r.dataset.pmRow === focusId)
        ?.focus({ preventScroll: true });
  }
  async function save(op,args,message,close=false) {
    await fx().call(op,args);
    if (close) fx().closeDialog();
    await fx().refresh(true);
    fx().toast(message);
  }
  function dialog(title, body, actions) {
    fx().dialog(title, '<div class="pm-dialog">' + body + '</div>', actions);
  }
  const cancelAction = () => ({ label: '取消' });
  function passwordDialog(activate) {
    const changing = Boolean(fx().policy.password);
    const body =
      '<label>访问密码<input id="pm-password" type="password" maxlength="256" autocomplete="new-password" placeholder="输入访问密码"></label>' +
      '<p>' +
      (changing
        ? '更改后，曾通过密码验证的设备需要重新验证。白名单设备照常访问。'
        : '其他设备首次访问时使用此密码。白名单设备可以直接访问。') +
      '</p>' +
      '<p class="pm-error" id="pm-error" role="alert"></p>';
    dialog(changing ? '修改访问密码' : '设置访问密码', body, [
      cancelAction(),
      {
        label: '保存',
        primary: true,
        keep: true,
        run() {
          const field = document.getElementById('pm-password');
          if (!field.value.length) {
            document.getElementById('pm-error').textContent = '请输入密码。';
            field.focus();
            return;
          }
          return save('setPolicy', {password:field.value,...(activate ? {whiteOnly:false} : {})}, '访问密码已更新',true);
        },
      },
    ]);
  }
  function setMode(next) {
    if (!(next in modes) || next === mode()) return;
    if (next === 'password' && !fx().policy.password) {
      passwordDialog(true);
      return;
    }
    if (next === 'free' && fx().policy.password) {
      dialog(
        '清除密码并自由开放？',
        '<p>已保存的密码验证将失效。所有能连接本机且未被拉黑的设备都能读取本机共享区。</p>',
        [
          cancelAction(),
          {
            label: '清除密码并开放',
            primary: true,
            run() {
              return save('setPolicy',{password:'',whiteOnly:false},'已切换到自由访问');
            },
          },
        ],
      );
      return;
    }
    fx().run(save('setPolicy',{whiteOnly:next === 'white'},'访问模式已更新'));
  }
  function rename(id) {
    const p = peer(id);
    if (!p) return;
    dialog(
      '本机设备备注',
      '<label>显示名称<input id="pm-alias" maxlength="80" value="' +
        esc(p.alias) +
        '" placeholder="' +
        esc(p.name) +
        '"></label>' +
        '<p>仅在本机显示。留空可恢复设备名称「' +
        esc(p.name) +
        '」。</p>',
      [
        cancelAction(),
        {
          label: '保存',
          primary: true,
          keep: true,
          run() {
            return save('alias',{id,alias:document.getElementById('pm-alias').value.trim()},'设备备注已更新',true);
          },
        },
      ],
    );
  }
  function listMenuItems(id) {
    const p = peer(id);
    if (!p) return [];
    const expectedList = p.list === 'none' ? '' : p.list;
    function item(list, title, icon) {
      const remove = expectedList === list;
      const label = (remove ? '移出' : '加入') + title;
      return {
        label, icon,
        run: () => save('setList', { ids: [id], list: remove ? '' : list, expectedList },
          '已将「' + name(p) + '」' + label),
      };
    }
    return [{ separator: true }, item('white', '白名单', 'shield'), item('black', '黑名单', 'lock')];
  }
  function manage(id) {
    const p = peer(id);
    if (!p) return;
    const initial = { list: p.list || 'none', alias: p.alias };
    const options = [
      ['none', '按当前访问模式'],
      ['white', '白名单 · 始终允许'],
      ['black', '黑名单 · 拒绝访问'],
    ]
      .map(
        ([key, label]) =>
          '<option value="' +
          key +
          '" ' +
          ((p.list || 'none') === key ? 'selected' : '') +
          '>' +
          label +
          '</option>',
      )
      .join('');
    dialog(
      '管理设备',
      '<div class="pm-summary"><strong>' +
        esc(name(p)) +
        '</strong>' +
        decision(p) +
        '</div>' +
        '<label>访问本机共享区的规则<select id="pm-list">' +
        options +
        '</select></label>' +
        '<label>本机备注<input id="pm-alias" maxlength="80" value="' +
        esc(p.alias) +
        '" placeholder="' +
        esc(p.name) +
        '"></label>' +
        '<p>清空备注可恢复原设备名。此规则只影响它访问本机。</p>' +
        '<p class="pm-error" id="pm-edit-conflict" role="alert"></p>',
      [
        cancelAction(),
        {
          label: '保存',
          primary: true,
          keep: true,
          async run() {
            const list = document.getElementById('pm-list');
            const alias = document.getElementById('pm-alias');
            const changeList = list.value !== initial.list;
            const changeAlias = alias.value.trim() !== initial.alias;
            const listConflict = changeList && p.list !== initial.list && list.value !== p.list;
            const aliasConflict = changeAlias && p.alias !== initial.alias && alias.value.trim() !== p.alias;
            if (listConflict || aliasConflict) {
              if (listConflict) list.value = initial.list = p.list;
              if (aliasConflict) alias.value = initial.alias = p.alias;
              document.getElementById('pm-edit-conflict').textContent =
                '其他窗口刚修改了同一项，已显示最新值。请核对后再保存。';
              (listConflict ? list : alias).focus();
              return;
            }
            if (changeList) await fx().call('setList',{ids:[id], list:list.value === 'none' ? '' : list.value});
            if (changeAlias) await fx().call('alias',{id,alias:alias.value.trim()});
            fx().closeDialog();
            await fx().refresh(true);
            fx().toast('设备规则已保存');
          },
        },
      ],
    );
  }
  function forget() {
    const targets = [...selected].map(peer).filter((p) => p && remembered(p));
    if (!targets.length) {
      fx().toast('所选设备尚无持久记录');
      return;
    }
    const unblock = mode() === 'free' && targets.some((p) => p.list === 'black');
    const title =
      targets.length === 1
        ? '清除「' + name(targets[0]) + '」的记录？'
        : '清除 ' + targets.length + ' 台设备的记录？';
    dialog(
      '清除设备记录',
      '<p>' +
        esc(title) +
        '</p><p>将一并清除置顶、本机备注、黑白名单和密码验证记录。在线设备仍可被发现。</p>' +
        (unblock ? '<p class="pm-warning">本机正在自由访问模式，清除黑名单后，这些设备可再次访问。</p>' : ''),
      [
        cancelAction(),
        {
          label: '清除记录',
          danger: true,
          run() {
            selected.clear();
            anchor = null;
            return save('forget',{ids:targets.map(p=>p.id)},'已清除所选设备的记录');
          },
        },
      ],
    );
  }
  function pick(id, ctrl, shift) {
    const devices = visible().map((p) => p.id);
    if (shift && anchor && devices.includes(anchor) && devices.includes(id)) {
      const a = devices.indexOf(anchor),
        b = devices.indexOf(id);
      if (!ctrl) selected.clear();
      for (const member of devices.slice(Math.min(a, b), Math.max(a, b) + 1)) selected.add(member);
    } else {
      if (!ctrl) selected.clear();
      if (ctrl && selected.has(id)) selected.delete(id);
      else selected.add(id);
      anchor = id;
    }
    refreshTable(id);
  }
  function selectAll() {
    selected.clear();
    for (const p of visible()) selected.add(p.id);
    refreshTable();
  }
  function bind() {
    const page = document.querySelector('.pm-page');
    if (!page) return;
    page.oninput = (e) => {
      if (e.target.matches('[data-pm-search]')) {
        search = e.target.value;
        refreshTable();
      }
    };
    page.onchange = (e) => {
      if (e.target.matches('[data-pm-filter]')) {
        filter = e.target.value;
        selected.clear();
        anchor = null;
        refreshTable();
      }
    };
    page.onclick = (e) => {
      const target = e.target.closest('button, input[type=checkbox], tr[data-pm-row]');
      if (!target) return;
      if (target.dataset.pmMode) {
        setMode(target.dataset.pmMode);
        return;
      }
      if (target.dataset.pmManage) {
        manage(target.dataset.pmManage);
        return;
      }
      if (target.hasAttribute('data-pm-check-all')) {
        if (target.checked) selectAll();
        else {
          selected.clear();
          refreshTable();
        }
        return;
      }
      if (target.dataset.pmCheck) {
        pick(target.dataset.pmCheck, true, e.shiftKey);
        return;
      }
      if (target.dataset.pmRow) {
        pick(target.dataset.pmRow, e.ctrlKey || e.metaKey, e.shiftKey);
        return;
      }
      const action = target.dataset.pmAction;
      if (action === 'password') passwordDialog(false);
      if (action === 'forget') forget();
      if (action?.startsWith('batch-')) {
        const list = action.slice(6);
        fx().run(save('setList',{ids:[...selected],list:list === 'none' ? '' : list},'已更新所选设备的访问规则'));
      }
    };
    page.oncontextmenu = (e) => {
      const r = e.target.closest('[data-pm-row]');
      if (r) {
        e.preventDefault();
        manage(r.dataset.pmRow);
      }
    };
    page.onkeydown = (e) => {
      const r = e.target.closest('[data-pm-row]');
      if (!r || e.target.matches('button')) return;
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'a') {
        e.preventDefault();
        selectAll();
      }
      if (e.key === 'Enter') {
        e.preventDefault();
        manage(r.dataset.pmRow);
      }
      if (e.key === 'Delete' && selected.size) {
        e.preventDefault();
        forget();
      }
      if (e.key === 'F2') {
        e.preventDefault();
        rename(r.dataset.pmRow);
      }
    };
  }
  function reset() {
    selected.clear();
    search = '';
    filter = 'all';
    anchor = null;
  }
  return { render, bind, manage, rename, listMenuItems, allowed, modeLabel, reset };
})();

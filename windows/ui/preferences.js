'use strict';
window.Preferences = (() => {
  const h = x => FX.esc(x);
  function deviceInfo(id) {
    const self = id === 'local';
    const p = self ? FX.localDevice : FX.peers.find(other=>other.id===id);
    if (!p) return;
    FX.dialog(self ? '本机设备信息' : FX.name(id), '<p>设备名称 · '+h(p.name)+'</p><p>身份指纹</p><code class="selectable-id">'+h(p.id)+'</code>'+
      (p.address?'<p>连接地址 · <span class="selectable-id">'+h(p.address)+'</span></p>':''),
      [{label:'关闭'},...(!self ? [{label:'管理访问规则',run:()=>Permissions.manage(id)}] : [])]);
  }
  function connect() {
    FX.dialog('连接设备', '<label>对方连接地址<input id="connect-address" placeholder="192.168.1.20:端口" autocomplete="off"></label>' +
      '<label>对方设备指纹（可选）<input id="connect-pin" spellcheck="false" autocomplete="off"></label>' +
      '<p class="subtle">地址与完整设备指纹可在对方的设置中查看。</p><p id="connect-result" role="status"></p>',[
      {label:'取消'}, {label:'连接',primary:true,keep:true,async run(){
        const address = document.querySelector('#connect-address').value.trim();
        if (!address) { document.querySelector('#connect-address').focus(); return; }
        const button = document.querySelector('#dialog-actions .primary');
        button.disabled = true;
        const status = document.querySelector('#connect-result');
        status.textContent = '正在确认对方身份…';
        try {
          await FX.call('connect',{address,pin:document.querySelector('#connect-pin').value.trim()});
          if (status.isConnected) FX.closeDialog();
          await FX.refresh(true);
          FX.toast('已连接设备');
        } catch(e) { status.textContent = e.message; }
        finally { button.disabled = false; }
      }}
    ]);
  }
  function linkSettings(p) {
    const all = [...new Set([...(p.media || []),...(p.medium && p.medium !== 'auto' ? [p.medium] : [])])];
    return '<div class="setting"><div><strong>' + h(FX.name(p.id)) + '</strong><small>' + h(p.address || '当前离线') +
      '</small></div><select data-route="' + h(p.id) + '" aria-label="通信介质"><option value="auto">自动选择</option>' +
      all.map(n=>'<option value="'+h(n)+'" '+(p.medium===n?'selected':'')+'>'+h(n)+'</option>').join('')+'</select></div>';
  }
  async function explorerMenu(page) {
    const select = page.querySelector('#pref-explorer');
    const note = page.querySelector('#pref-explorer-note');
    let current = 'off';
    function show(state) {
      current = state.mode === 'other' ? 'off' : state.mode;
      const options = [['off', '关闭']];
      if (!state.installed) options.push(['classic','经典菜单']);
      if (state.modern) options.push(['modern','Windows 11 一级菜单（试用）']);
      select.replaceChildren(...options.map(([value,name]) => new Option(name,value)));
      select.value = current;
      select.disabled = false;
      note.textContent = state.mode === 'other' ? '已关联另一份程序。开启后将改用当前副本。' :
        current === 'modern' ? '已关联当前程序。移动程序前请先关闭此入口。' :
        state.modern && !state.installed ? '经典菜单位于「显示更多选项」。一级菜单扩展已随包提供，未签名，仅在启用时需管理员确认安装到整台电脑。' :
        '在文件和文件夹上右键即可登记，移动程序前请先关闭此入口。';
    }
    try { show(await FX.call('explorerStatus')); }
    catch (e) { note.textContent = e.message; return; }
    select.onchange = async () => {
      select.disabled = true;
      note.textContent = '正在更新菜单…';
      try { show(await FX.call('explorerToggle', {mode:select.value})); }
      catch (e) {
        select.value = current;
        select.disabled = false;
        note.textContent = e.message;
      }
    };
  }
  function render() {
    const device = FX.localDevice;
    const addresses = device.addresses?.length ? device.addresses : [device.address || '正在启动监听'];
    return '<section class="pref-page" data-pref-page><header class="pagehead"><h1>设置</h1></header>' +
      '<section class="pref-section"><h2>本机与连接</h2><div class="panel settingsRows"><div class="setting"><div><strong>' + h(device.name) + '</strong><small>设备指纹</small><code class="selectable-id">' + h(device.id) + '</code></div></div>' +
      '<div class="setting"><div><strong>本机连接地址</strong><small class="selectable-id">' + addresses.map(h).join('<br>') +
      '</small></div><button class="btn" data-pref="connect">连接设备…</button></div>' +
      FX.peers.map(linkSettings).join('') + '</div></section>' +
      '<section class="pref-section"><h2>接收</h2><div class="panel settingsRows"><div class="setting"><div><strong>默认接收位置</strong><small>' + h(FX.settings.destination) +
      '</small></div><button class="btn" data-pref="folder">更改位置</button></div></div></section>' +
      '<section class="pref-section"><h2>窗口</h2><div class="panel settingsRows"><div class="setting"><div><strong>关闭主窗口时</strong><small>收至托盘会保留资源窗口和传输任务。</small></div>' +
      '<select id="pref-bg"><option value="tray"' + (FX.settings.background?' selected':'') + '>最小化至托盘</option><option value="exit"' +
      (FX.settings.background?'':' selected') + '>退出 FaxCaelestis</option></select></div></div></section>' +
      '<section class="pref-section"><h2>文件资源管理器</h2><div class="panel settingsRows"><div class="setting">' +
      '<div><strong>右键加入 FaxCaelestis 开放区</strong><small id="pref-explorer-note" role="status"></small></div>' +
      '<select id="pref-explorer" aria-label="资源管理器右键菜单" disabled></select></div></div></section></section>';
  }
  function bind() {
    const page = document.querySelector('[data-pref-page]');
    explorerMenu(page);
    page.querySelector('[data-pref=connect]').onclick = connect;
    page.querySelector('[data-pref=folder]').onclick = () => FX.pickFolder(folder=>folder && FX.saveSettings({destination:folder}));
    page.querySelector('#pref-bg').onchange = e => FX.setCloseBehavior(e.target.value==='tray');
    page.querySelectorAll('[data-route]').forEach(el=>el.onchange=()=>FX.run((async()=>{
      try { await FX.call('medium',{peer:el.dataset.route,medium:el.value}); }
      finally { await FX.refresh(true); if(el.isConnected) FX.render(); }
    })()));
  }
  function remoteGate(p) {
    const password = p.online && p.outbound === 'password';
    const title = !p.online ? '设备已离线' : password ? '需要访问密码' :
      p.outbound === 'whitelist-only' ? '对方仅允许白名单设备访问' : '当前没有访问权限';
    const message = !p.online ? '重新上线后将重新检查此设备。' : password ?
      '请与提供资源的人核对设备指纹，再输入对方的访问密码。' : '请在对方设备上调整访问权限。';
    return '<section class="pref-gate"><div class="gate panel"><span class="kind">'+FX.icon(p.online?'lock':'desktop',24)+
      '</span><h2>'+title+'</h2><p>'+message+'</p>'+(password?
      '<code class="selectable-id">'+h(p.id)+'</code><form data-pref-password><label for="remote-password">访问密码</label><div class="pref-inputrow">' +
      '<input type="password" class="forminput" id="remote-password" autocomplete="off" required><button class="btn primary">验证</button></div><p class="pref-error" role="status"></p></form>':'')+'</div></section>';
  }
  function bindGate(p) {
    const form = document.querySelector('[data-pref-password]');
    if (!form) return;
    form.onsubmit = async e => {
      e.preventDefault();
      const input = form.querySelector('input'), button = form.querySelector('button');
      button.disabled = true;
      try {
        await FX.call('password',{peer:p.id,password:input.value});
        input.value = '';
        await FX.refresh(true);
        FX.toast('密码已验证');
      } catch(err){ form.querySelector('.pref-error').textContent = err.message; }
      finally { button.disabled=false; }
    };
  }
  return {render,bind,remoteGate,bindGate,connect,deviceInfo};
})();

/* Android views for the receiving queue, source-side access rules and device settings. */
window.MobileSecondary = (() => {
  'use strict';
  const modes = {free:'FreePass', password:'Password', white:'Whitelist Only'};
  const modeLabels = {free:'自由访问', password:'密码访问', white:'仅白名单'};
  const taskStates = {queued:'等待中', running:'接收中', paused:'已暂停', interrupted:'已中断', completed:'已完成'};
  const tabs = {active:'进行中', interrupted:'中断', completed:'已完成'};
  const ruleFilters = {all:'全部设备', remembered:'已记住', white:'白名单', black:'黑名单'};
  let taskFilter = 'active', ruleFilter = 'all', selecting = false;
  let powerRead = 0;
  const selected = new Set();
  const samples = new Map();
  const h = value => UI.esc(String(value ?? ''));
  const icon = (key, size=20) => UI.icon(key,size);
  const tasks = () => UI.state.tasks || [];
  const task = id => tasks().find(t => t.id === id);
  const busy = t => t.status === 'queued' || t.status === 'running';
  const taskGroup = t => t.exportError ? 'interrupted' : t.status==='completed' && !t.exportPending ? 'completed' : t.status==='interrupted' ? 'interrupted' : 'active';
  const failures={access:'访问受限',offline:'连接中断',missing:'来源失效',folder:'目录缺失',conflict:'同名冲突',storage:'写入受限',busy:'来源忙'};
  const button = (key, label, glyph, extra='', disabled=false) =>
    `<button type="button" class="sec-button ${extra}" data-sec-action="${key}" ${disabled?'disabled':''}>${glyph?icon(glyph,17):''}<span>${h(label)}</span></button>`;
  const tile = (glyph,color) => `<span class="sec-tile sec-tile-${color}">${icon(glyph,22)}</span>`;
  function rowAction(action, title, value, glyph='', tone='') {
    return `<button type="button" class="sec-pref ${tone}" data-sec-action="${action}">${glyph?icon(glyph):''}<span>${h(title)}</span><small>${h(value)}</small>${icon('chevron',16)}</button>`;
  }
  function heading(title, note='') {
    return `<div class="sec-heading"><h2>${h(title)}</h2>${note?`<span>${h(note)}</span>`:''}</div>`;
  }
  function empty(glyph, label) {
    return `<div class="sec-empty">${icon(glyph,28)}<p>${h(label)}</p></div>`;
  }
  function attribute(label, value) {
    return `<div class="sec-attribute"><span>${h(label)}</span><strong>${h(value)}</strong></div>`;
  }
  function bytes(size) {
    if (!Number.isFinite(size) || size < 0) return '大小未知';
    const units = ['B','KiB','MiB','GiB','TiB'];
    let i = 0;
    while (size >= 1024 && i < units.length-1) { size /= 1024; i++; }
    return `${Number(size.toFixed(i===0?0:size<10?2:1))} ${units[i]}`;
  }
  function observeProgress() {
    const now = performance.now();
    const running = tasks().filter(t => t.status === 'running');
    const ids = new Set(running.map(t=>t.id));
    for (const id of samples.keys()) if (!ids.has(id)) samples.delete(id);
    for (const t of running) {
      const prev = samples.get(t.id);
      if (!prev || now-prev.time > 12000 || prev.bytes>t.done) {
        samples.set(t.id,{time:now,bytes:t.done,rate:null});
      } else if (now-prev.time >= 900) {
        samples.set(t.id,{time:now,bytes:t.done,rate:(t.done-prev.bytes)*1000/(now-prev.time)});
      }
    }
  }
  function mark(t) {
    if(t.kind==='folder') return tile('folder','amber');
    const ext=(t.name.split('.').pop()||'').toLowerCase();
    if(t.kind==='image'||/^(png|jpeg|jpg|gif|webp|heic|avif)$/.test(ext)) return tile('image','violet');
    if(/^(mp4|mov|mkv|webm)$/.test(ext)) return tile('video','violet');
    if(/^(zip|rar|7z|tar|gz)$/.test(ext)) return tile('zip','amber');
    if(t.kind==='text'||/^(txt|md|js|ts|py|go|json)$/.test(ext)) return tile('text','teal');
    return tile('file',ext==='pdf'?'red':'blue');
  }
  function rate(t) {
    const value=samples.get(t.id)?.rate;
    return Number.isFinite(value)?bytes(value)+'/s':'';
  }
  function amount(t) {
    if (t.status==='completed' || !(t.total>0)) return bytes(t.done);
    return bytes(t.done)+' / '+bytes(t.total);
  }
  function completedStatus(t) {
    if(t.exportError) return '目标保存失败';
    if(t.exportPending) return '正在保存';
    return '已完成';
  }
  function taskRow(t) {
    const pct=t.total>0?Math.max(0,Math.min(99,Math.floor(100*t.done/t.total))):null;
    const complete=t.status==='completed', action=t.exportError?(t.canRetryExport?'retry-save':'change-save'):complete?'open-result':'task-toggle';
    const label=t.exportError?(t.canRetryExport?'重试保存':'重新选择位置'):complete?'打开结果':busy(t)?'暂停':'继续';
    const detail=[UI.name(t.peer) || t.peer, amount(t), rate(t)].filter(Boolean).join(' · ');
    const state=complete?completedStatus(t):t.status==='running'&&pct!==null?pct+'%':failures[t.reason]||taskStates[t.status]||t.status;
    const progress=!complete&&pct!==null?`<span class="sec-progress" role="progressbar" aria-label="传输进度" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${pct}"><i style="width:${pct}%"></i></span>`:'';
    return `<div class="sec-job" data-job="${h(t.id)}"><button type="button" class="sec-job-body" data-sec-action="detail">${mark(t)}<span class="sec-stack"><strong>${h(t.name)}</strong><small>${h(detail)}</small>${progress}</span></button><span class="sec-percent">${h(state)}</span><button class="sec-job-key" type="button" data-sec-action="${action}" aria-label="${label} ${h(t.name)}">${icon(t.exportError?'refresh':complete?'folder':busy(t)?'pause':'play',18)}</button></div>`;
  }
  function taskActions(t) {
    const open=button('open-result',t.kind==='folder'?'打开文件夹':'打开文件','folder');
    if(t.exportError) return (t.canRetryExport?button('retry-save','重试保存','refresh'):'')+
      button('change-save','另存到…','download')+open+button('keep-local','仅保留在应用内','check');
    if(t.status==='completed') return open+(t.exportPending?'':button('export-result','另存到…','download'));
    const label=busy(t)?'暂停':t.reason==='conflict'?'保留两份并继续':t.reason==='folder'?'重建目录并继续':
      UI.device(t.peer)?.outbound==='password'?'验证并继续':t.kind==='folder'?'重新获取文件夹':'继续获取';
    return button('task-toggle',label,busy(t)?'pause':'play')+
      (t.reason==='missing' && UI.device(t.peer)?button('view-source','查看来源','folder'):'')+
      button('discard','清理未完成内容','trash','sec-danger');
  }
  function detail(t) {
    const header=UI.header('任务详情',true);
    if(!t) return header+`<div class="sec-body" data-secondary="task">${empty('transfer','任务记录已清除')}</div>`;
    const values=[['状态',t.status==='completed'?completedStatus(t):taskStates[t.status]||t.status],['来源设备',UI.name(t.peer)||t.peer],['本机接收位置',t.destinationLabel||t.destination],['已接收',amount(t)]];
    if(t.exportUri) values.push(['另外保存至','所选文件夹']);
    if(t.exportError) values.push(['保存失败',t.exportError+'。已接收的副本仍在应用内，重新保存无需下载。']);
    if(t.kind==='folder' && !busy(t) && t.status!=='completed')values.push(['恢复方式','按来源当前内容重新获取整个文件夹。']);
    if(rate(t)) values.push(['当前速度',rate(t)]);
    if(t.error) values.push(['提示',t.error]);
    const stamp=new Date(t.updated);
    if(!Number.isNaN(+stamp)) values.push(['最近更新',stamp.toLocaleString()]);
    return header+`<div class="sec-body" data-secondary="task" data-job="${h(t.id)}"><div class="sec-detail-name">${mark(t)}<h2>${h(t.name)}</h2></div><div class="sec-card">${values.map(([k,v])=>attribute(k,v)).join('')}</div><div class="sec-actions sec-batch-actions">${taskActions(t)}</div></div>`;
  }
  function transfers(route) {
    observeProgress();
    if(route.taskId) return detail(task(route.taskId));
    const items=tasks().filter(t=>taskGroup(t)===taskFilter);
    const bar=`<div class="sec-segments" aria-label="传输筛选">${Object.entries(tabs).map(([key,label])=>`<button type="button" data-task-filter="${key}" aria-pressed="${taskFilter===key}">${label}<span>${tasks().filter(t=>taskGroup(t)===key).length}</span></button>`).join('')}</div>`;
    const emptyLabel={active:'暂无进行中的任务',interrupted:'暂无中断的任务',completed:'暂无已完成的传输'}[taskFilter];
    const clear=taskFilter==='completed' && items.length?`<div class="sec-actions">${button('clear-completed','清除已完成记录','trash','',items.some(t=>t.exportPending))}</div>`:'';
    return UI.header('传输',false)+`<div class="sec-body" data-secondary="transfers">${bar}${heading(tabs[taskFilter]+'任务',items.length+' 项')}<div class="sec-card">${items.length?items.map(taskRow).join(''):empty('transfer',emptyLabel)}</div>${clear}</div>`;
  }

  const remembered = p => Boolean(p.pinOrder || p.alias || p.pass || p.list==='white' || p.list==='black');
  function rulePeers() {
    return UI.state.peers.filter(p => (p.online||remembered(p)) && (ruleFilter==='all'||(ruleFilter==='remembered'?remembered(p):p.list===ruleFilter)));
  }
  function accessTag(p) {
    if(p.list==='black') return ['黑名单','red'];
    if(p.list==='white') return ['白名单','green'];
    if(UI.state.policy.mode==='white') return ['仅限白名单','gray'];
    if(UI.state.policy.mode==='password') return p.pass?['密码已验证','green']:['需密码','amber'];
    return ['自由访问','gray'];
  }
  function ruleRow(p) {
    const [label,tone]=accessTag(p), isAndroid=String(p.type).toLowerCase()==='android';
    const meta=[p.type,p.alias&&p.alias!==p.name?p.name:'',p.online?'在线':'离线'].filter(Boolean).join(' · ');
    const checked=selected.has(p.id);
    const check=selecting?`<span class="sec-check ${checked?'is-on':''}">${checked?icon('check',12):''}</span>`:'';
    return `<button type="button" class="sec-rule" data-rule="${h(p.id)}" ${selecting?`aria-pressed="${checked}"`:''}>${check}${tile(isAndroid?'phone':'desktop',isAndroid?'violet':'blue')}<span class="sec-stack"><strong>${h(UI.name(p.id)||p.name)}</strong><small>${h(meta)}</small></span><span class="sec-tag sec-tag-${tone}">${label}</span>${selecting?'':icon('chevron',15)}</button>`;
  }
  function access() {
    const policy=UI.state.policy, rows=rulePeers();
    const visible=new Set(rows.map(p=>p.id));
    for(const id of selected) if(!visible.has(id)) selected.delete(id);
    const tools=selecting ?
      `<div class="sec-selection"><span>已选 ${selected.size} 台</span>${button('all',selected.size===rows.length?'清空选择':'全选','')}${button('end-batch','完成','')}</div><div class="sec-actions sec-batch-actions">${button('batch-white','加入白名单','shield','',!selected.size)}${button('batch-black','加入黑名单','lock','',!selected.size)}${button('batch-neutral','移出名单','x','',!selected.size)}${button('batch-forget','清除记录','trash','sec-danger',!selected.size)}</div>` :
      `<div class="sec-actions">${button('batch','批量管理','list','',!rows.length)}${button('forget-records','清除已记住设备','trash','',!UI.state.peers.some(remembered))}</div>`;
    return UI.header('访问权限',false)+`<div class="sec-body" data-secondary="access">${heading('谁可以访问本机开放区')}<div class="sec-card">${rowAction('access-mode','访问模式',modes[policy.mode])}${rowAction('password','访问密码',policy.hasPassword?'已设置':'未设置')}</div><div class="sec-heading sec-rule-heading"><h2>设备访问规则</h2><span>${rows.length} 台</span><button type="button" data-sec-action="rule-filter">${ruleFilters[ruleFilter]} ${icon('chevron',12)}</button></div><div class="sec-card">${rows.length?rows.map(ruleRow).join(''):empty('shield','暂无符合条件的设备')}</div>${tools}</div>`;
  }
  function settings(route) {
    const s=UI.state.settings||{}, local=UI.state.local||{};
    if(route.panel==='network') {
      const addresses=local.addresses?.length?local.addresses:(local.address?[local.address]:[]);
      const peers=UI.state.peers.filter(p=>p.online || p.medium&&p.medium!=='auto');
      const peerRow=p=>`<button type="button" class="sec-pref" data-medium="${h(p.id)}"><span>${h(UI.name(p.id)||p.name)}</span><small>${h(!p.medium||p.medium==='auto'?'自动选择':p.medium)}</small>${icon('chevron',16)}</button>`;
      return UI.header('设备连接',true)+`<div class="sec-body" data-secondary="network">${heading('本机连接信息')}<div class="sec-card">${attribute('设备名称',local.name||'读取中')}${attribute('设备指纹',local.id||'读取中')}${attribute('连接地址',addresses.join('\n')||'暂无可用地址')}${rowAction('connect','手动连接设备','','plus')}</div>${heading('设备通信介质')}<div class="sec-card">${peers.length?peers.map(peerRow).join(''):empty('desktop','暂无可选择通信介质的设备')}</div></div>`;
    }
    return UI.header('设置',false)+`<div class="sec-body" data-secondary="settings">${heading('文件接收')}<div class="sec-card">${rowAction('destination','默认接收位置',s.destinationLabel||s.destination||'选择接收文件夹','folder')}</div>${heading('设备与运行')}<div class="sec-card">${rowAction('network','设备连接','地址与通信介质','desktop')}${rowAction('battery-exemption','忽略电池优化','正在读取…','wifi')}<p class="sec-note">忽略电池优化可保证熄屏时FaxCaelestis不会因系统调度意外离线</p></div>${heading('关于')}<div class="sec-card"><button type="button" class="sec-about" data-sec-action="about" aria-label="关于 FaxCaelestis" aria-haspopup="dialog">${brand('Android')}${icon('chevron',16)}</button></div></div>`;
  }
  async function refreshPower() {
    const label=document.querySelector('[data-sec-action="battery-exemption"] small');
    if(!label) return;
    const read=++powerRead;
    try {
      const exempt=await UI.call('isBatteryExempt');
      if(read===powerRead) label.textContent=exempt?'已开启':'未开启';
    } catch {
      if(read===powerRead) label.textContent='状态暂不可用';
    }
  }
  function brand(subtitle) {
    return `<img alt="" src="logo.svg"><span class="sec-stack"><strong>FaxCaelestis</strong><small>${h(subtitle)}</small></span>`;
  }
  async function about() {
    const route=UI.route();
    const info=await UI.call('appInfo');
    if(UI.route()!==route) return;
    const version=info.versionName ? '版本 '+info.versionName : '版本信息不可用';
    const build=info.versionCode!=null ? '（'+info.versionCode+'）' : '';
    const repo=info.repositoryUrl ? rowAction('repository','GitHub 仓库','','link') : '';
    const box=UI.dialog('关于 FaxCaelestis',`
      <div class="sec-about sec-about-brand">${brand('Android · '+version+build)}</div>
      <div class="sec-card sec-about-links">${repo}
        <details class="sec-licenses"><summary class="sec-pref">${icon('file')}<span>开源许可证</span><small>${h(info.license)}</small>${icon('chevron',16)}</summary><div class="sec-licenses-body"></div></details>
      </div>
      <button type="button" class="sheet-end" data-dismiss>关闭</button>`);
    box.setAttribute('aria-label','关于 FaxCaelestis');
    box.querySelector('[data-dismiss]').onclick=UI.back;
    const repository=box.querySelector('[data-sec-action="repository"]');
    if(repository) repository.onclick=()=>UI.run(()=>UI.call('openRepository'));
    const licenses=box.querySelector('.sec-licenses'), body=licenses.querySelector('.sec-licenses-body');
    licenses.ontoggle=async()=>{
      if(!licenses.open||body.hasChildNodes()) return;
      body.textContent='正在读取许可文本…';
      try {
        const notices=await UI.call('licenses');
        body.innerHTML=notices.map(notice=>`<h3>${h(notice.name)}</h3><pre>${h(notice.text)}</pre>`).join('');
      } catch(e) {
        body.replaceChildren();
        licenses.open=false;
        UI.toast(e.message||String(e));
      }
    };
  }
  async function command(op, args, options={}) {
    let result;
    try {
      result=await UI.call(op,args);
    } catch(e) {
      UI.toast(e.message||String(e));
      if(options.refresh!==false) {try {await UI.refresh();} catch(_) {}}
      return;
    }
    if(options.cancellable && !result) return;
    if(options.success) options.success(result);
    if(options.refresh!==false) {
      try {await UI.refresh(true);} catch(e) {UI.toast(e.message||String(e)); return;}
    }
    if(options.message) UI.toast(options.message);
  }
  function password(activate) {
    const policy=UI.state.policy;
    UI.prompt(policy.hasPassword?'修改访问密码':'设置访问密码','',value=>{
      if(typeof value!=='string'||!value.length) {UI.toast('请输入访问密码');return;}
      return command('setPolicy',{password:value,...(activate?{whiteOnly:false}:{})},{message:'访问密码已更新'});
    },{type:'password',label:'访问密码',message:policy.hasPassword?'修改密码后，已通过密码验证的设备需要重新验证。':'对方设备首次访问时需要输入此密码。'});
  }
  function changeMode(mode) {
    const policy=UI.state.policy;
    if(mode===policy.mode) return;
    if(mode==='password' && !policy.hasPassword) {password(true);return;}
    if(mode==='free' && policy.hasPassword) {
      UI.confirm('清除密码并自由开放？','已保存的密码验证将失效，黑名单以外的设备均可访问本机开放区。',()=>command('setPolicy',{password:'',whiteOnly:false}));
      return;
    }
    return command('setPolicy',{whiteOnly:mode==='white'},{message:'已切换至'+modeLabels[mode]});
  }
  function endSelection() {selecting=false;selected.clear();UI.render();}
  function forget(ids) {
    const rows=UI.state.peers.filter(p=>ids.includes(p.id)&&remembered(p));
    if(!rows.length) {UI.toast('所选设备没有已保存的记录');return;}
    const unblock=UI.state.policy.mode==='free' && rows.some(p=>p.list==='black');
    UI.confirm(`清除 ${rows.length} 台设备的记录？`,'将清除这些设备的置顶、备注、名单及密码验证。'+(unblock?'被移出黑名单的设备将恢复自由访问。':''),()=>command('forget',{ids:rows.map(p=>p.id)},{success:endSelection,message:'设备记录已清除'}));
  }
  function ruleActions(p) {
    const expectedList=['white','black'].includes(p.list)?p.list:'';
    const entries=[['white','白名单','shield'],['black','黑名单','lock']].map(([key,label,glyph])=>({
      label:(expectedList===key?'移出':'加入')+label, icon:glyph, run:()=>command('setList',{ids:[p.id],list:expectedList===key?'':key,expectedList})
    }));
    if(remembered(p)) entries.push({label:'清除设备记录',icon:'trash',danger:true,run:()=>forget([p.id])});
    UI.sheet(UI.name(p.id),entries);
  }
  function media(p) {
    if(!p) return;
    const list=[...new Set(['auto',...(p.media||[]),p.medium].filter(Boolean))];
    UI.sheet('通信介质 · '+UI.name(p.id),list.map(key=>({label:key==='auto'?'自动选择':key,icon:(p.medium||'auto')===key?'check':'transfer',run:()=>command('medium',{peer:p.id,medium:key})})));
  }
  async function resumeTask(t) {
    if(t.reason==='offline') await UI.call('refreshDevices');
    if(!UI.canRead(t.peer) || t.reason==='access')await UI.refresh(true);
    const resume=()=>command('resume',{id:t.id,keepBoth:t.reason==='conflict',createFolder:t.reason==='folder'});
    const peer=UI.device(t.peer);
    if(peer?.online && peer.outbound==='password'){
      UI.prompt('验证后继续获取','',async password=>{
        await UI.call('password',{peer:t.peer,password});
        return resume();
      },{type:'password',message:UI.name(t.peer)+' · 请核对设备指纹 '+t.peer.slice(0,8)+'…'+t.peer.slice(-8)});
      return;
    }
    if(t.reason==='access' && peer?.online && !UI.canRead(t.peer)) UI.toast('请在来源设备上恢复本机访问权限');
    return resume();
  }
  function handleAction(action,id) {
    const t=task(id);
    switch(action) {
      case 'detail': if(t) UI.go({page:'transfers',taskId:id});break;
      case 'task-toggle':
        if(!t)break;
        if(busy(t))return command('pause',{id});
        if(!UI.route().taskId && ['folder','conflict','missing','access','storage'].includes(t.reason))return UI.go({page:'transfers',taskId:id});
        return UI.run(()=>resumeTask(t));
      case 'view-source': if(t) UI.go({page:'resources',peer:t.peer,path:''});break;
      case 'retry-save': case 'change-save': case 'keep-local':
        if(t?.exportError) return command('recoverExport',{id,mode:{'retry-save':'retry','change-save':'change','keep-local':'local'}[action]},
          {cancellable:true,message:action==='keep-local'?'已保留在应用接收目录':'已提交保存任务'});
        break;
      case 'open-result': if(t) return command('openReceived',{id},{refresh:false});break;
      case 'export-result': if(t) return command('exportReceived',{id},{cancellable:true,message:'已另存到所选位置'});break;
      case 'discard':
        if(t) UI.confirm('清理未完成内容？','将移除任务「'+t.name+'」及其未完成的接收内容。',()=>command('discard',{id},{success:()=>UI.back()}));
        break;
      case 'clear-completed': UI.confirm('清除已完成记录？','已经保存的文件仍可在接收位置找到。',()=>command('historyClear',{}));break;
      case 'access-mode': UI.sheet('访问模式',Object.keys(modes).map(key=>({label:modeLabels[key]+' · '+modes[key],icon:key===UI.state.policy.mode?'check':'shield',run:()=>changeMode(key)})));break;
      case 'password': password(false);break;
      case 'rule-filter':
        UI.sheet('筛选设备',Object.entries(ruleFilters).map(([key,label])=>({label,icon:ruleFilter===key?'check':'list',run:()=>{ruleFilter=key;selected.clear();UI.render();}})));
        break;
      case 'batch': selecting=true;selected.clear();UI.render();break;
      case 'forget-records': ruleFilter='remembered';selecting=true;selected.clear();UI.render();UI.toast('选择要清除记录的设备');break;
      case 'end-batch': endSelection();break;
      case 'all': { const rows=rulePeers(),all=rows.every(p=>selected.has(p.id));selected.clear();if(!all) rows.forEach(p=>selected.add(p.id));UI.render();break; }
      case 'batch-forget': forget([...selected]);break;
      case 'batch-white': case 'batch-black': case 'batch-neutral':
        return command('setList',{ids:[...selected],list:{'batch-white':'white','batch-black':'black','batch-neutral':''}[action]},{success:endSelection,message:'已更新所选设备的访问规则'});
      case 'destination': {
        const choices=[{label:'选择接收文件夹…',icon:'folder',run:()=>command('pickDestination',{persist:true})}];
        choices.push({label:'使用应用接收目录',icon:'refresh',run:()=>command('resetDestination',{})});
        choices.push({label:'浏览已接收文件',icon:'download',run:()=>command('openDownloads',{},{refresh:false})});
        UI.sheet('默认接收位置',choices);
        break;
      }
      case 'network': UI.go({page:'settings',panel:'network'});break;
      case 'battery-exemption': return UI.run(()=>UI.call('openBatteryExemptionSettings'));
      case 'connect':
        UI.prompt('手动连接设备','',value=>{const address=String(value||'').trim();if(address)return command('connect',{address},{message:'设备已连接'});},{label:'对方设备的连接地址',message:'在对方的设置中查看 IP 地址和端口。'});
        break;
      case 'about': return UI.run(about);
    }
  }
  function afterRender(route) {
    const root=document.querySelector('[data-secondary]');
    if(!root) return;
    if(root.dataset.secondary==='settings') refreshPower();
    root.onclick=e=>{
      const el=e.target.closest('button');
      if(!el||el.disabled) return;
      if(el.dataset.taskFilter) {taskFilter=el.dataset.taskFilter;UI.render();return;}
      if(el.dataset.medium) {media(UI.device(el.dataset.medium));return;}
      if(el.dataset.rule) {
        const id=el.dataset.rule;
        if(selecting) {if(selected.has(id))selected.delete(id);else selected.add(id);UI.render();}
        else {const peer=UI.device(id);if(peer) ruleActions(peer);}
        return;
      }
      if(el.dataset.secAction) handleAction(el.dataset.secAction,el.closest('[data-job]')?.dataset.job);
    };
  }
  function back(route) {
    if(route.page==='access' && selecting){endSelection();return true;}
    return false;
  }
  return {render:route=>route.page==='access'?access():route.page==='settings'?settings(route):transfers(route),afterRender,refreshPower,back};
})();

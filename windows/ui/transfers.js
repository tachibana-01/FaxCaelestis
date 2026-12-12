'use strict';
window.Transfers = (() => {
  let tasks=[],signature='',tab='all';
  const statuses={queued:'等待中',running:'正在获取',paused:'已暂停',interrupted:'已中断',completed:'已完成'};
  const failures={access:'访问受限',offline:'连接中断',missing:'来源失效',folder:'目录缺失',conflict:'同名冲突',storage:'写入受限',busy:'来源忙'};
  const state=t=>failures[t.reason]||statuses[t.status]||t.status;
  const peer=t=>FX.peers.find(p=>p.id===t.peer);
  const busy = t => t.status==='running' || t.status==='queued';
  const h=x=>FX.esc(x);
  const bytes=n=> !Number.isFinite(n)||n<0 ? '—' : n<1024?n+' B':n<1048576?(n/1024).toFixed(1)+' KiB':n<1073741824?(n/1048576).toFixed(1)+' MiB':(n/1073741824).toFixed(2)+' GiB';
  async function refresh() {
    const next=await LiveRA.call('tasks') || [], key=JSON.stringify(next);
    if (key===signature) return false;
    signature=key; tasks=next;
    return true;
  }
  async function acquire(peer, rows, custom=false) {
    if (!rows?.length) return;
    const destination=custom ? await FX.call('pickFolder') : FX.settings.destination;
    if (!destination) { if(!custom) FX.toast('请在设置中选择默认接收位置'); return; }
    const items=rows.map(r=>({id:r.id,name:r.name,kind:r.type,size:Number.isFinite(r.size)?r.size:0}));
    const send=async conflict=>{
      const result=await FX.call('fetch',{peer,destination,items,conflict});
      const clashes=result.conflicts || [];
      if(clashes.length){
        const actions=[{label:'取消'},{label:'跳过同名项',run:()=>send('skip')}];
        if(clashes.every(c=>c.replaceable)) actions.push({label:'替换同名文件',danger:true,run:()=>send('replace')});
        actions.push({label:'保留两份',primary:true,run:()=>send('keep')});
        FX.dialog('接收位置已有同名项目','<p>以下项目在所选接收位置有同名对象。</p><ul>'+
          clashes.slice(0,8).map(c=>'<li>'+h(c.name)+'</li>').join('')+'</ul><p>共 '+clashes.length+' 项冲突</p>',actions);
        return;
      }
      const count=(result.ids || []).length, skipped=(result.skipped || []).length;
      FX.toast(count?'已加入 '+count+' 项获取任务'+(skipped?'，跳过 '+skipped+' 项':''):'已跳过同名项');
      // The host broadcasts task changes to all task views, including the sender.
    };
    await send('ask');
  }
  function mark(t) {
    if (t.kind === 'folder') return '<span class="tx-mark tx-folder">' + FX.icon('folder', 21) + '</span>';
    const ext = t.name.includes('.') ? t.name.split('.').pop().toUpperCase() : '';
    const tag = /^[A-Z0-9]{1,5}$/.test(ext)
      ? ext
      : t.kind === 'image'
        ? 'IMG'
        : t.kind === 'text'
          ? 'TXT'
          : 'FILE';
    const kind = /^(ZIP|7Z|RAR|TAR|GZ)$/.test(tag)
      ? 'archive'
      : /^(JPG|JPEG|PNG|WEBP|IMG)$/.test(tag)
        ? 'image'
        : /^(TXT|MD|JS|TS|JSON|CS|GO)$/.test(tag)
          ? 'text'
          : 'file';
    return '<span class="tx-mark tx-' + kind + '">' + tag + '</span>';
  }

  function counts() {
    const done=tasks.filter(t=>t.status==='completed').length;
    return {all:tasks.length,active:tasks.length-done,done};
  }
  function filters() {
    const totals=counts();
    return [['all','全部'],['active','未完成'],['done','历史']].map(([k,label])=>
      '<button class="tx-tab '+(k===tab?'selected':'')+'" aria-pressed="'+(k===tab)+'" data-tab="'+k+'">'+label+'<span>'+totals[k]+'</span></button>').join('');
  }
  function progress(t) {
    const done=t.status==='completed';
    const pct=t.total>0 ? Math.min(99,Math.floor(t.done*100/t.total)) : null;
    return '<div class="tx-state-line"><span class="tx-state">'+h(state(t))+'</span>'+
      (done?'<time>'+h(new Date(t.updated).toLocaleTimeString('zh-CN',{hour:'2-digit',minute:'2-digit'}))+'</time>':
       pct===null?'':'<span class="tx-percent">'+pct+'%</span>')+'</div>'+
      (done?'':'<progress max="100" '+(pct===null?'':'value="'+pct+'"')+' aria-label="接收进度"></progress>');
  }
  function byteCount(t) {
    if(t.kind==='folder' && !t.total) return '文件夹';
    return bytes(t.done)+(t.status!=='completed' && t.total>0?' / '+bytes(t.total):'');
  }
  function row(t) {
    const cmd=t.status==='completed'?'reveal':busy(t)?'pause':t.status==='interrupted'?'recover':'resume';
    const recover=['conflict','folder','access','missing','storage'].includes(t.reason)?'处理':'重试';
    return '<article class="tx-row is-'+h(t.status)+'" data-task="'+h(t.id)+'" data-reason="'+h(t.reason||'')+'"><div class="tx-resource">'+mark(t)+
      '<div><strong title="'+h(t.name)+'">'+h(t.name)+'</strong><span class="tx-bytes">'+byteCount(t)+'</span></div></div>'+
      '<div class="tx-location"><span>'+h(FX.name(t.peer))+'</span><small title="'+h(t.destination)+'">'+h(t.destination)+'</small></div>'+
      '<div class="tx-progress">'+progress(t)+'</div><div class="tx-actions"><button class="tx-action" data-tx="'+cmd+'">'+
      ({pause:'暂停',resume:'继续',recover,reveal:'定位'}[cmd])+'</button><button class="tx-more" aria-label="传输详情" title="传输详情" data-tx="info">'+
      FX.icon('more',16)+'</button></div></article>';
  }
  function visible() {
    return tasks.filter(t=>tab==='all'||(tab==='done'?t.status==='completed':t.status!=='completed'))
      .sort((a,b)=>Number(a.status==='completed')-Number(b.status==='completed'));
  }
  function list() {
    const entries=visible();
    if(!entries.length) return '<div class="tx-empty"><div class="tx-empty-icon">'+FX.icon('download',29)+
      '</div><h2>'+(tab==='active'?'没有待完成的传输':tab==='done'?'暂无传输历史':'还没有传输')+'</h2><p>浏览外部设备，选择资源后即可获取到本机。</p></div>';
    return '<div class="tx-columns"><span>名称</span><span>来源 / 接收位置</span><span>状态</span><span></span></div>'+entries.map(row).join('');
  }
  function render() {
    return '<section class="tx-desk" data-transfer-desk><header class="tx-heading"><h1>传输</h1><button class="btn primary" data-tx="paste">'+
      FX.icon('clip',16)+' 粘贴获取 <kbd>Ctrl+V</kbd></button></header><div class="tx-card panel"><div class="tx-toolbar"><div class="tx-tabs">'+filters()+
      '</div><button class="tx-clear" data-tx="historyClear" '+(tasks.some(t=>t.status==='completed')?'':'disabled')+'>清除历史</button></div>'+
      '<div class="tx-list">'+list()+'</div></div><div class="tx-default"><span class="tx-dest-icon">'+FX.icon('folder',19)+
      '</span><div><strong>默认接收位置</strong><span class="tx-default-path">'+h(FX.settings.destination)+'</span></div>'+
      '<button class="btn quiet" data-tx="destination">更改位置</button></div></section>';
  }
  function paint() {
    const desk=document.querySelector('[data-transfer-desk]');
    if(!desk) return;
    // A change on a different tab may leave every visible row intact.
    const totals=counts();
    for(const button of desk.querySelectorAll('[data-tab]')) {
      const count=button.querySelector('span'), value=String(totals[button.dataset.tab]);
      if(count.textContent!==value) count.textContent=value;
    }
    desk.querySelector('[data-tx=historyClear]').disabled=!totals.done;
    const rows=[...desk.querySelectorAll('[data-task]')], entries=visible();
    if(rows.length===entries.length && rows.every((el,i)=>el.dataset.task===entries[i].id && el.classList.contains('is-'+entries[i].status) &&
      el.dataset.reason===(entries[i].reason||'') && el.querySelector('.tx-location small').title===entries[i].destination)) {
      rows.forEach((el,i)=>{if(busy(entries[i])) {
        el.querySelector('.tx-progress').innerHTML=progress(entries[i]);
        el.querySelector('.tx-bytes').textContent=byteCount(entries[i]);
      }});
      return;
    }
    const focused=document.activeElement;
    const task=focused.closest('[data-task]')?.dataset.task, cmd=focused.dataset.tx;
    desk.querySelector('.tx-list').innerHTML=list();
    if(task && cmd) desk.querySelector('[data-task="'+CSS.escape(task)+'"] [data-tx="'+CSS.escape(cmd)+'"]')?.focus({preventScroll:true});
  }
  async function retry(t,options={}) {
    const resume=()=>FX.call('resume',{id:t.id,...options});
    if(t.reason==='offline') await FX.call('refreshDevices');
    if(t.reason==='access' || !FX.canRead(t.peer)) await FX.refresh(true);
    const p=peer(t);
    if(p?.online && p.outbound==='password') {
      const verify=async()=>{
        const input=document.querySelector('#tx-password');
        if(!input.value || input.disabled) return;
        input.disabled=true;
        try {
          await FX.call('password',{peer:t.peer,password:input.value});
        } catch(e) {
          input.disabled=false;
          input.select();
          throw e;
        }
        if(input.isConnected) FX.closeDialog();
        await resume();
      };
      FX.dialog('验证后继续获取','<p>'+h(FX.name(t.peer))+' 请求访问密码，请核对来源设备。</p><code class="selectable-id">'+h(t.peer)+
        '</code><label>访问密码<input class="forminput" type="password" id="tx-password" autocomplete="off" required></label>',
        [{label:'取消'},{label:'验证并继续',primary:true,keep:true,run:verify}]);
      document.querySelector('#tx-password').onkeydown=e=>{if(e.key==='Enter' && !e.isComposing){e.preventDefault();FX.run(verify());}};
      return;
    }
    return resume();
  }
  async function action(cmd,t) {
    if (cmd==='paste') return Temporary.pasteCurrent();
    if (cmd==='destination') return FX.pickFolder(folder=>folder && FX.saveSettings({destination:folder}));
    if (cmd==='recover' && !['conflict','folder','access','missing','storage'].includes(t.reason)) return retry(t);
    if (cmd==='recover' && t.reason==='access' && peer(t)?.outbound==='password') return retry(t);
    if (cmd==='info' || cmd==='recover') {
      const actions=[{label:'关闭'}];
      if(t.status!=='completed') actions.push({label:'清理未完成内容',danger:true,run:()=>FX.dialog('清理这一项的断点？','<p>'+h(t.name)+' 的未完成内容将被移除。已接收的其他文件会保留。</p>',
        [{label:'取消'},{label:'清理',danger:true,run:()=>action('discard',t)}])});
      if(t.status==='interrupted') {
        if(t.reason==='missing' && peer(t)) actions.push({label:'查看来源',run:()=>FX.openPeer(t.peer)});
        if(t.reason==='conflict') actions.push({label:'保留两份并继续',primary:true,run:()=>retry(t,{keepBoth:true})});
        else if(t.reason==='folder') actions.push({label:'重建目录并继续',primary:true,run:()=>retry(t,{createFolder:true})});
        else actions.push({label:peer(t)?.outbound==='password'?'验证并继续':'重试',primary:true,run:()=>retry(t)});
      }
      FX.dialog(t.name,'<p>'+h(state(t))+' · '+h(bytes(t.done))+'</p><p>来源设备 · '+h(FX.name(t.peer))+
        '</p><p class="selectable-id">'+h(t.path)+'</p><p>接收位置 · '+h(t.destination)+'</p>'+(t.error?'<p role="status">'+h(t.error)+'</p>':'')+
        (t.kind==='folder' && !busy(t) && t.status!=='completed'?'<p>继续时将按当前来源重新获取整个文件夹。</p>':''),actions);
      return;
    }
    await FX.call(cmd,t?{id:t.id}:{});
  }
  function bind(){
    const desk=document.querySelector('[data-transfer-desk]');
    desk.onclick=e=>{
      const b=e.target.closest('button');
      if(!b) return;
      if(b.dataset.tab){tab=b.dataset.tab; FX.render(); return;}
      if(b.dataset.tx) FX.run(action(b.dataset.tx,tasks.find(t=>t.id===b.closest('[data-task]')?.dataset.task)));
    };
  }
  return {refresh,acquire,render,bind,paint,activeCount:()=>tasks.filter(busy).length};
})();

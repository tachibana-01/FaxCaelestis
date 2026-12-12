'use strict';

window.MobileRA = (() => {
  const local = 'local';
  const kinds = { folder:'文件夹', file:'文件', text:'文本', code:'代码', image:'图片', video:'视频', zip:'压缩包' };
  let view, currentRoute;
  let selected = new Set(), choosing = false;
  let clipboard;
  const sorts = new Map();

  const e = value => UI.esc(String(value ?? ''));
  const icon = (key,size = 20) => UI.icon(key,size);
  const all = peer => view && peer === view.peer ? view.rows : [];
  const find = (peer,id) => all(peer).find(item => item.id === id);
  const parent = id => id.slice(0,Math.max(0,id.lastIndexOf('/')));
  const children = (peer,path) => all(peer).filter(item => parent(item.id) === path);
  const readable = peer => peer === local || UI.canRead(peer);
  const imageData = s => typeof s === 'string' && /^data:image\/(png|jpeg|webp);base64,/i.test(s);
  const prefsKey = 'fax.resource.view.v1';
  let grid = false, observer;
  try { grid = localStorage.getItem(prefsKey) === 'grid'; } catch {}
  const mounted = v => view === v && !!document.querySelector('.ra-page');
  function report(error) { UI.toast(error?.message || String(error)); }
  function act(fn) { return () => Promise.resolve().then(fn).catch(report); }
  function matches(item) { return !!item && (!view.query || item.name.toLocaleLowerCase().includes(view.query.trim().toLocaleLowerCase())); }
  function leave() {
    if(!view)return;
    observer?.disconnect();observer=null;
    view.targets=null;view.pumpThumbs=null;
    view=currentRoute=null;
    selected.clear();choosing=false;
  }
  function renew(route) {
    if (view && view.peer===route.peer && view.path===(route.path||'') && view.detail===(route.detail||'') && currentRoute===route) return;
    leave();
    view = {peer:route.peer,path:route.path||'',detail:route.detail||'',rows:[],signature:'',status:'initial',
      checked:0,preview:null,previewRequested:false,thumbs:new Map(),queue:new Set(),loadingThumbs:0,inFlight:new Set(),query:'',filtering:false};
    currentRoute=route; selected=new Set(route.select ? [route.select] : []);choosing=!!route.select;
  }
  function normalizeRows(peer,path,rows) {
    if (!Array.isArray(rows)) throw Error('设备返回了无效的目录。');
    return rows.map(item=>{
      if (!item || typeof item.name!=='string' || !item.name || item.name==='.' || item.name==='..' ||
          /[\\/\x00-\x1f]/.test(item.name) || item.id!==(path ? path+'/' : '')+item.name) throw Error('设备返回了无效的资源位置。');
      return {id:item.id,name:item.name,kind:kinds[item.kind]?item.kind:'file',temporary:!!item.temporary,
        invalid:item.available===false,size:item.kind==='folder'?null:item.size,modified:item.modified,created:item.created};
    });
  }
  function load(v,force=false) {
    if(!readable(v.peer) || !mounted(v)) return;
    if(v.pending){if(force)v.reloadAgain=true;return v.pending;}
    if(!force && v.status!=='initial' && Date.now()-v.checked<15000)return;
    v.pending=(async()=>{
      do {
        v.reloadAgain=false;
        await readDirectory(v);
      } while(v.reloadAgain && mounted(v) && readable(v.peer));
    })().finally(()=>{v.pending=null;});
    return v.pending;
  }
  async function readDirectory(v) {
    let changed=false;
    try {
      const rows=normalizeRows(v.peer,v.path,await UI.call('list',{peer:v.peer,path:v.path}));
      if(!mounted(v) || !readable(v.peer))return;
      const signature=JSON.stringify(rows);
      changed=signature!==v.signature || v.status!=='ready';
      if(changed){
        v.rows=rows;v.signature=signature;v.thumbs.clear();
        v.preview=null;v.previewRequested=false;
        const retained=new Set(rows.filter(matches).map(r=>r.id));
        for(const id of selected)if(!retained.has(id))selected.delete(id);
        if(currentRoute.select && !rows.some(r=>r.id===currentRoute.select) && !v.selectMissing){
          v.selectMissing=true;choosing=false;UI.toast('资源已移出开放区或位置已变化');
        }
      }
      v.status='ready'; v.error='';
    } catch(error) {
      if(!mounted(v))return;
      v.rows=[];v.signature='';v.thumbs.clear();v.preview=null;v.previewRequested=false;
      selected.clear();choosing=false;
      const message=error.message || String(error);
      changed=v.status!=='error' || v.error!==message;
      v.status='error';v.error=message;
    } finally {
      v.checked=Date.now();
      if(changed && mounted(v)) UI.render();
    }
  }
  async function loadPreview(v) {
    const item=find(v.peer,v.detail);
    if (!item || item.invalid || v.previewRequested || !['text','code','image','video'].includes(item.kind))return;
    v.previewRequested=true;
    let result;
    try {result=await UI.call('preview',{peer:v.peer,path:item.id});}
    catch(error) {result={kind:'error',text:error.message || String(error)};}
    if(!mounted(v) || !readable(v.peer) || find(v.peer,v.detail)!==item)return;
    v.preview=result || {kind:'unsupported'};
    UI.render();
  }
  function bytes(size) {
    if (typeof size !== 'number' || !Number.isFinite(size) || size < 0) return '';
    if (size < 1024) return size + ' B';
    const unit = size < 1048576 ? [1024,'KB'] : size < 1073741824 ? [1048576,'MB'] : [1073741824,'GB'];
    return Number((size / unit[0]).toFixed(1)) + ' ' + unit[1];
  }
  function dateLabel(raw) {
    if (!raw) return '';
    const d = new Date(raw);
    if (!Number.isFinite(d.getTime())) return typeof raw === 'string' ? raw : '';
    const pad = n => String(n).padStart(2,'0');
    return pad(d.getMonth()+1) + '-' + pad(d.getDate()) + ' ' + pad(d.getHours()) + ':' + pad(d.getMinutes());
  }
  function fileTag(item) {
    const extension = item.name.includes('.') ? item.name.split('.').pop().toUpperCase() : '';
    if (['DOC','DOCX'].includes(extension)) return 'W';
    if (['XLS','XLSX'].includes(extension)) return 'X';
    if (['PPT','PPTX'].includes(extension)) return 'P';
    if (['PDF','ZIP','MD','TXT'].includes(extension)) return extension;
    return '';
  }
  function fileIcon(item,big = false) {
    const tag = item.kind === 'folder' ? '' : fileTag(item);
    const cls = 'ra-symbol' + (big ? ' ra-symbol-big' : '') + ' ra-' + (kinds[item.kind] ? item.kind : 'file');
    const thumbnail=view?.thumbs.get(item.id);
    if (imageData(thumbnail)) return '<span class="' + cls + '"><img alt="" src="' + e(thumbnail) + '"></span>';
    if (tag) return '<span aria-hidden="true" class="' + cls + '"><i class="ra-paper ra-paper-' + tag.toLowerCase() + '"><b>' + tag + '</b></i></span>';
    if (item.kind === 'folder') return '<span class="' + cls + '" aria-hidden="true"><i class="ra-directory"></i></span>';
    return '<span aria-hidden="true" class="' + cls + '">' + icon(kinds[item.kind] ? item.kind : 'file',big ? 38 : 23) + '</span>';
  }
  function sizeInfo(peer,item) {
    if (item.invalid) return '已失效';
    if (item.kind === 'folder') return '文件夹';
    return bytes(item.size) || kinds[item.kind] || '文件';
  }
  function pathParts(route) {
    const parts = route.path ? route.path.split('/') : [];
    let path = '';
    return [{id:'',label:'开放区'},...parts.map(part => {
      path = path ? path + '/' + part : part;
      return {id:path,label:part};
    })];
  }
  function crumbs(route) {
    const parts = pathParts(route);
    return '<nav class="ra-crumbs" aria-label="资源位置">' + parts.map((part,i) =>
      (i ? '<span aria-hidden="true">/</span>' : '') + (i===parts.length-1 ? '<strong aria-current="location">' + e(part.label) + '</strong>'
      : '<button data-ra-path="' + e(part.id) + '">' + e(part.label) + '</button>')).join('') + '</nav>';
  }
  function btn(action,text,glyph,cls='',disabled=false) {
    return '<button type="button" class="ra-action ' + cls + '" data-ra-action="' + action + '" aria-label="' + e(text) + '"'+ (disabled?' disabled':'')+'>' +
      (glyph ? icon(glyph,17) : '') + '<span>' + e(text) + '</span></button>';
  }
  function sorted(items,peer) {
    const prefs = sorts.get(peer) || {key:'name',desc:false};
    const val = r => prefs.key === 'kind' ? kinds[r.kind] : r[prefs.key] ?? null;
    return items.slice().sort((a,b) => {
      if ((a.kind==='folder') !== (b.kind==='folder')) return a.kind==='folder' ? -1 : 1;
      const x = val(a), y = val(b);
      if ((x == null) !== (y == null)) return x == null ? 1 : -1;
      const cmp = typeof x === 'number' && typeof y === 'number' ? x-y : String(x ?? '').localeCompare(String(y ?? ''),'zh-CN',{numeric:true});
      return (prefs.desc ? -cmp : cmp) || a.name.localeCompare(b.name,'zh-CN',{numeric:true});
    });
  }
  function row(peer,item) {
    const on = selected.has(item.id);
    const note = [sizeInfo(peer,item),dateLabel(item.modified)].filter(Boolean).join(' · ');
    const check = choosing ? '<span class="ra-check' + (on ? ' on' : '') + '" aria-hidden="true">' + (on ? icon('check',13) : '') + '</span>' : '';
    return '<div class="ra-line' + (on ? ' ra-selected' : '') + (item.invalid ? ' ra-invalid' : '') + '" data-ra-id="' + e(item.id) + '">' +
      '<button class="ra-entry" data-ra-item' + (choosing ? ' aria-pressed="' + on + '"' : '') + '>' + check + fileIcon(item) +
      '<span class="ra-label"><strong>' + e(item.name) + '</strong><small>' + e(note) + '</small></span></button>' +
      (!choosing ? '<button class="ra-more" data-ra-more aria-label="' + e(item.name) + '的操作">' + icon('more',19) + '</button>' : '') + '</div>';
  }
  function group(title,items,peer) {
    if (!items.length) return '';
    return '<section class="ra-section"><h2>' + e(title) + '<span>' + items.length + '</span></h2><div class="ra-card">' +
      sorted(items,peer).map(item => row(peer,item)).join('') + '</div></section>';
  }
  function empty(title,detail='') {
    return '<div class="ra-empty">' + icon('folder',32) + '<h2>' + e(title) + '</h2>' +
      (detail ? '<p>' + e(detail) + '</p>' : '') + '</div>';
  }
  function gate(route) {
    const d = UI.device(route.peer);
    if (!d || !d.online) return empty('设备已离线','设备上线后可继续浏览。');
    if (d.outbound === 'password') return '<div class="ra-empty">' + icon('lock',32) + '<h2>需要访问密码</h2>' +
      '<p>验证后即可浏览这台设备的开放区。</p>' + btn('unlock','验证访问密码','lock','ra-primary') + '</div>';
    return empty(d.outbound==='whitelist' ? '仅限白名单设备' : '当前没有访问权限','访问资格由对方设备管理。');
  }
  function preview(route,item) {
    const lines = [['类型',item.temporary ? '临时' + (kinds[item.kind] || '资源') : kinds[item.kind] || '文件'],
      ['设备',route.peer===local ? '本机开放区' : UI.name(route.peer)],['位置',['开放区',...parent(item.id).split('/').filter(Boolean)].join(' / ')],
      ['大小',item.kind==='folder' ? '' : bytes(item.size)],['创建时间',dateLabel(item.created)],['修改时间',dateLabel(item.modified)],['状态',item.invalid ? '已失效' : '可用']];
    let content='';
    const p=view.preview;
    if(!item.invalid && ['code','text','image','video'].includes(item.kind)){
      if(!p) content='<p class="ra-preview-note">正在载入预览…</p>';
      else if(p.kind==='image' && imageData(p.data)) content='<img class="ra-image-preview" alt="'+e(item.name)+'" src="'+e(p.data)+'">';
      else if(p.kind==='text') content='<pre class="ra-text-preview">'+e(p.text || '')+'</pre>'+(p.truncated?'<p class="ra-preview-note">仅显示开头部分</p>':'');
      else content='<p class="ra-preview-note">'+e(p.kind==='error' ? p.text : '此格式暂无内容预览')+'</p>';
    }
    return '<div class="ra-detail"><div class="ra-titlecard">' + fileIcon(item,true) + '<h2>' + e(item.name) + '</h2></div>' +
      (content ? '<section class="ra-section"><h2>内容预览</h2><div class="ra-card">' + content + '</div></section>' : '') +
      '<section class="ra-section"><h2>资源信息</h2><dl class="ra-card ra-attrs">' + lines.filter(line=>line[1]).map(([k,v])=>'<div><dt>'+e(k)+'</dt><dd>'+e(v)+'</dd></div>').join('') + '</dl></section>' +
      (!item.invalid ? '<div class="ra-detail-actions">'+(route.peer!==local ? btn('receive','获取到本机','download','ra-primary')+btn('copy','复制资源','copy') : '')+
        (canCopyContent(item) ? btn('content',item.kind==='image'?'复制图片':'复制文字','copy') : '')+'</div>' : '')+'</div>';
  }
  const canCopyContent = item => item.temporary && ['text','image'].includes(item.kind) && !item.invalid;
  function browserBody(peer,path) {
    const list=children(peer,path).filter(matches), home=peer===local;
    const none=selected.size===0;
    const commands=choosing ? '<div class="ra-selected-actions">'+(!home ? btn('receive','获取','download','ra-primary',none)+btn('copy','复制','copy','',none)+btn('other','其他位置…','folder','',none) :
      (!path ? btn('remove','移出开放区','trash','ra-danger',none) : ''))+btn('info','详情','info','',selected.size!==1)+'</div>' : '';
    if(view.status==='initial')return empty('正在读取目录…');
    if(view.status==='error')return empty('无法读取目录',view.error)+'<div class="ra-detail-actions">'+btn('refresh','重试','refresh')+'</div>';
    return (home && !path && clipboard && !choosing ? '<div class="ra-paste">'+btn('paste','粘贴获取（'+clipboard.ids.length+' 项）','copy')+'</div>' : '')+
      commands+group(path?'目录内容':'文件与文件夹',list.filter(r=>!r.temporary),peer)+group('临时资源',list.filter(r=>r.temporary),peer)+
      (!list.length ? empty(view.query ? '没有匹配的资源' : '这里还没有资源',home && !path && !view.query ? '使用右上角的“添加”开始。' : '') : '');
  }
  function render(route) {
    const peer = route.peer || local, path = route.path || '', home = peer===local;
    renew(route);
    const active=document.activeElement;
    if(active?.matches('[data-ra-query]')) view.restoreFilter=[active.selectionStart,active.selectionEnd];
    const title = route.detail ? '资源详情' : home ? '本机开放区' : UI.name(peer);
    const add = home && !path && !route.detail && !choosing ? btn('add','添加','plus','ra-add') : '';
    const head = UI.header(title,true,add);
    if (!readable(peer)){
      if(view.rows.length||view.pending||view.status!=='initial'){currentRoute=null;renew(route);}
      if(clipboard?.peer===peer)clipboard=undefined;
      selected.clear(); choosing=false;
      return head+'<div class="ra-page">'+gate(route)+'</div>';
    }
    const item = route.detail && find(peer,route.detail);
    if (route.detail) return head + '<div class="ra-page">' + (item ? preview(route,item) : view.status==='error'?empty('无法读取资源',view.error):empty(view.status==='initial'?'正在读取详情…':'资源已移出开放区')) + '</div>';
    const list = children(peer,path).filter(matches);
    const toolbar = choosing ? btn('all',list.length && selected.size===list.length?'取消全选':'全选','check','',!list.length) + btn('done','完成','') :
      btn('filter','筛选','search')+btn('options','查看与排序','more')+(list.length ? btn('select','选择','check') : '');
    return head + '<div class="ra-page">' + (path ? crumbs(route) : '') +
      '<div class="ra-toolbar"><span data-ra-count>' + (choosing ? '已选 '+selected.size+' 项' : list.length+' 项') + '</span><div>' + toolbar + '</div></div>' +
      (view.filtering?'<label class="ra-filter">'+icon('search',17)+'<input type="search" data-ra-query aria-label="筛选当前目录" placeholder="筛选当前目录" value="'+e(view.query)+'"></label>':'')+
      '<div data-ra-body class="'+(grid?'ra-grid':'ra-list')+'">'+browserBody(peer,path)+'</div></div>';
  }
  function navigate(route,fields) {
    UI.go(Object.assign({page:'resources',peer:route.peer,path:route.path || ''},fields));
  }
  function toggle(id) {
    choosing=true;
    if(selected.has(id)) selected.delete(id); else selected.add(id);
    UI.render();
  }
  async function receive(peer,items,custom=false) {
    if(!readable(peer)){UI.toast('当前无法访问这台设备');return;}
    const valid=items.filter(item=>!item.invalid);
    if(!valid.length){UI.toast('请选择可获取的资源');return;}
    await UI.receive(peer,valid,custom);
  }
  function copy(peer,items) {
    const valid = items.filter(r=>!r.invalid);
    if(!valid.length || !readable(peer)){UI.toast('请选择可访问的资源');return;}
    clipboard={peer,path:parent(valid[0].id),ids:valid.map(r=>r.id)};
    UI.toast('已复制 '+valid.length+' 项，可到本机开放区粘贴获取');
  }
  function remove(items) {
    const roots = new Set(items.filter(r=>!parent(r.id)).map(r=>r.id));
    if(!roots.size){UI.toast('请选择已登记的资源');return;}
    const v=view;
    UI.sheet('移出 '+roots.size+' 项开放资源？',[{label:'移出开放区',icon:'trash',danger:true,run:act(async()=>{
      try {await UI.call('remove',{ids:[...roots]});if(mounted(v)){selected.clear();choosing=false;}UI.toast('已移出开放区');}
      finally {await load(v,true);if(mounted(v))UI.render();}
    })}]);
  }
  function details(route,item) {navigate(route,{detail:item.id});}
  function menu(route,item) {
    const actions=[{label:'资源详情',icon:'info',run:()=>details(route,item)},
      {label:'选择',icon:'check',run:()=>toggle(item.id)}];
    if(route.peer!==local && !item.invalid) actions.push(
      {label:'获取到本机',icon:'download',run:act(()=>receive(route.peer,[item]))},
      {label:'获取到其他位置…',icon:'folder',run:act(()=>receive(route.peer,[item],true))},
      {label:'复制资源',icon:'copy',run:()=>copy(route.peer,[item])});
    if(canCopyContent(item))actions.push({label:item.kind==='image'?'复制图片':'复制文字',icon:'copy',run:act(()=>copyContent(route.peer,item))});
    if(route.peer===local && !parent(item.id)) actions.push({label:'移出开放区',icon:'trash',danger:true,run:()=>remove([item])});
    UI.sheet(item.name,actions);
  }
  async function copyContent(peer,item){
    if(!canCopyContent(item) || !readable(peer))return;
    const content=await UI.call('preview',{peer,path:item.id,original:true});
    if(!readable(peer))throw Error('当前无法访问这台设备');
    await UI.call('clipboardWrite',content);
    UI.toast(item.kind==='image'?'图片已复制':'文字已复制');
  }
  async function add(op,args={}){
    const v=view;
    let refresh=true;
    try{
      if(op==='clipboardRead'){
        const content=await UI.call(op,{});
        if(!content || !content.kind)return;
        if(!['image','text'].includes(content.kind))throw Error('剪贴板中没有可添加的文字或图片');
        await UI.call('temp',content);
      }else{
        const result=await UI.call(op,args);
        if(Array.isArray(result) && !result.length)refresh=false;
      }
    }finally{if(refresh)await load(v,true);}
  }
  function addMenu({pasteDraft}={}){
    UI.sheet('添加资源',[
      {label:'选择文件',icon:'file',run:act(()=>add('pickFiles'))},
      {label:'选择文件夹',icon:'folder',run:act(()=>add('pickFolder'))},
      {label:'选择图片',icon:'image',run:act(()=>add('pickPhotos',{usage:'register'}))},
      {label:'添加临时文字',icon:'text',run:()=>UI.prompt('添加临时文字','',s=>{if(s?.trim())return act(()=>add('temp',{kind:'text',text:s}))();})},
      {label:'添加临时图片',icon:'image',run:act(()=>add('pickPhotos',{usage:'temp'}))},
      {label:pasteDraft?'粘贴到草稿':'从剪贴板添加',icon:'copy',run:pasteDraft || act(()=>add('clipboardRead'))}
    ]);
  }
  function sortMenu(peer) {
    const pref=sorts.get(peer) || {key:'name',desc:false};
    const choices=[['name','名称'],['kind','类型'],['size','大小'],['modified','修改时间'],['created','创建时间']];
    UI.sheet('排序方式',choices.map(([key,label])=>({
      label:key===pref.key ? label+(pref.desc?' ↓':' ↑') : label,
      icon:key===pref.key?'check':'sort',run:()=>{sorts.set(peer,{key,desc:key===pref.key?!pref.desc:false});UI.render();}
    })));
  }
  function options(peer){
    UI.sheet('查看与排序',[
      {label:grid?'切换为列表':'切换为图标',icon:grid?'list':'grid',run:()=>{
        grid=!grid;try{localStorage.setItem(prefsKey,grid?'grid':'list');}catch{}
        UI.render();
      }},
      {label:'排序方式',icon:'sort',run:()=>sortMenu(peer)},
      {label:'刷新目录',icon:'refresh',run:act(()=>load(view,true))}
    ]);
  }
  async function handle(route,action) {
    const peer=route.peer, items=route.detail ? [find(peer,route.detail)].filter(Boolean) : all(peer).filter(r=>selected.has(r.id));
    if(action==='unlock'){UI.unlock(peer);return;}
    if(!readable(peer)){UI.render();return;}
    switch(action){
      case 'add': if(peer===local && !route.path)addMenu(); break;
      case 'options': options(peer); break;
      case 'refresh': await load(view,true);break;
      case 'filter': view.filtering=!view.filtering;view.query='';view.focusFilter=view.filtering;UI.render();break;
      case 'select': choosing=true;UI.render();break;
      case 'done': choosing=false;selected.clear();UI.render();break;
      case 'all': {
        const itemsHere=children(peer,route.path||'').filter(matches);
        selected=selected.size===itemsHere.length?new Set():new Set(itemsHere.map(r=>r.id));UI.render();break;
      }
      case 'receive': if(peer!==local)await receive(peer,items);break;
      case 'other': if(peer!==local)await receive(peer,items,true);break;
      case 'content': if(items.length===1)await copyContent(peer,items[0]);break;
      case 'copy': copy(peer,items);break;
      case 'paste': {
        if(!clipboard) return;
        const ref=clipboard;
        if(!readable(ref.peer))throw Error('来源设备当前不可访问');
        const available=normalizeRows(ref.peer,ref.path,await UI.call('list',{peer:ref.peer,path:ref.path}));
        const copied=available.filter(r=>ref.ids.includes(r.id) && !r.invalid);
        if(copied.length!==ref.ids.length)throw Error('复制的资源已发生变化，请重新选择');
        await receive(ref.peer,copied);break;
      }
      case 'remove': if(peer===local && !route.path) remove(items);break;
      case 'info': if(items.length===1) details(route,items[0]);break;
    }
  }
  function afterRender(route) {
    const page=document.querySelector('.ra-page');
    if(!page)return;
    const v=view, peer=route.peer;
    const query=page.querySelector('[data-ra-query]');
    if(query){
      if(v.focusFilter || v.restoreFilter){
        query.focus({preventScroll:true});
        if(v.restoreFilter)query.setSelectionRange(...v.restoreFilter);
        v.focusFilter=false;v.restoreFilter=null;
      }
      query.oninput=()=>{
        v.query=query.value;
        for(const id of selected)if(!matches(find(peer,id)))selected.delete(id);
        page.querySelector('[data-ra-body]').innerHTML=browserBody(peer,v.path);
        const shown=children(peer,v.path).filter(matches);
        page.querySelector('[data-ra-count]').textContent=choosing?'已选 '+selected.size+' 项':shown.length+' 项';
        const allButton=page.querySelector('[data-ra-action="all"]');
        if(allButton){
          const label=shown.length && selected.size===shown.length?'取消全选':'全选';
          allButton.querySelector('span').textContent=label;allButton.setAttribute('aria-label',label);
          allButton.disabled=!shown.length;
        }
        observeThumbs(page,v);
      };
    }
    const add=document.querySelector('[data-ra-action="add"]');
    if(add) add.onclick=act(()=>handle(route,'add'));
    page.onclick=ev=>{
      const button=ev.target.closest('button');if(!button)return;
      if(button.hasAttribute('data-ra-action')) return act(()=>handle(route,button.dataset.raAction))();
      if(button.hasAttribute('data-ra-path')) return navigate(route,{path:button.dataset.raPath});
      const id=button.closest('[data-ra-id]')?.dataset.raId,item=id && find(route.peer,id);
      if(!item || !readable(route.peer))return;
      if(v.suppressed===id && Date.now()<v.suppressUntil)return;
      if(button.hasAttribute('data-ra-more')) return menu(route,item);
      if(choosing) return toggle(id);
      if(item.kind==='folder' && !item.invalid) navigate(route,{path:id});
      else details(route,item);
    };
    let press;
    function stopPress(){if(press)clearTimeout(press.timer);press=null;}
    function hold(id){
      if(v.suppressed===id && Date.now()<v.suppressUntil)return;
      v.suppressed=id;v.suppressUntil=Date.now()+700;
      if(!choosing || !selected.has(id))toggle(id);
    }
    page.onpointerdown=ev=>{
      stopPress();
      const id=ev.target.closest('[data-ra-item]')?.closest('[data-ra-id]')?.dataset.raId;
      if(!id || ev.button!==0 || !ev.isPrimary)return;
      press={x:ev.clientX,y:ev.clientY,timer:setTimeout(()=>{if(page.isConnected)hold(id);},480)};
    };
    page.onpointermove=ev=>{if(press && Math.hypot(ev.clientX-press.x,ev.clientY-press.y)>9)stopPress();};
    page.onpointercancel=page.onpointerup=stopPress;
    page.oncontextmenu=ev=>{
      const entry=ev.target.closest('[data-ra-item]');if(!entry)return;
      ev.preventDefault();stopPress();hold(entry.closest('[data-ra-id]').dataset.raId);
    };
    if(!readable(peer))return;
    void load(v);
    if(route.detail && v.status==='ready')void loadPreview(v);
    observeThumbs(page,v);
    if(route.select && !v.scrolled && selected.has(route.select)){
      const row=[...page.querySelectorAll('[data-ra-id]')].find(r=>r.dataset.raId===route.select);
      requestAnimationFrame(()=>{if(row?.isConnected){row.scrollIntoView({block:'nearest'});v.scrolled=true;}});
    }
  }
  function observeThumbs(page,v){
    observer?.disconnect();observer=null;v.queue.clear();v.targets=null;v.pumpThumbs=null;
    if(!grid || v.detail || !window.IntersectionObserver)return;
    const rows=new Map(all(v.peer).map(r=>[r.id,r]));
    const targets=new Map();
    function pump(){
      if(!page.isConnected || !readable(v.peer))return;
      while(v.loadingThumbs<2 && v.queue.size){
        const id=v.queue.values().next().value;
        v.queue.delete(id);
        if(v.inFlight.has(id)){v.queue.add(id);break;}
        if(v.thumbs.has(id))continue;
        v.loadingThumbs++;v.inFlight.add(id);
        const key=v.signature;
        UI.call('preview',{peer:v.peer,path:id,thumbnail:true}).then(result=>{
          if(!mounted(v) || !readable(v.peer) || key!==v.signature)return;
          const data=result?.kind==='image' && imageData(result.data)?result.data:null;
          v.thumbs.set(id,data);
          if(v.thumbs.size>40)v.thumbs.delete(v.thumbs.keys().next().value);
          const symbol=v.targets?.get(id)?.querySelector('.ra-symbol');
          if(data && symbol?.isConnected){const image=new Image();image.alt='';image.src=data;symbol.replaceChildren(image);}
        }).catch(()=>{if(mounted(v) && key===v.signature)v.thumbs.set(id,null);}).finally(()=>{
          v.loadingThumbs--;v.inFlight.delete(id);v.pumpThumbs?.();
        });
      }
    }
    v.pumpThumbs=pump;v.targets=targets;
    observer=new IntersectionObserver(entries=>{
      if(!page.isConnected)return;
      for(const entry of entries){
        const id=entry.target.dataset.raId;
        if(entry.isIntersecting && !v.thumbs.has(id))v.queue.add(id);
        else v.queue.delete(id);
      }
      pump();
    });
    for(const target of page.querySelectorAll('[data-ra-id]')){
      const id=target.dataset.raId,r=rows.get(id);
      if(!r || r.invalid || !['image','video'].includes(r.kind))continue;
      targets.set(id,target);
      if(!v.thumbs.has(id))observer.observe(target);
    }
  }
  function back(route) {
    if(choosing && currentRoute===route && !route.select){
      choosing=false;selected.clear();UI.render();return true;
    }
    if(currentRoute===route && view.filtering){view.filtering=false;view.query='';UI.render();return true;}
    return false;
  }
  function refresh(){if(view && mounted(view))return load(view,true);}
  function pull(){if(view && mounted(view))return view.pending || load(view,true);}
  function poll(){if(view && mounted(view))return load(view);}
  return {render,afterRender,back,refresh,poll,pull,addMenu,leave};
})();

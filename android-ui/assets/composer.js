'use strict';

window.MobileComposer = (() => {
  let bar, field, preview, pick, post, destination, add;
  let route, lastPublished, publishing = false, picking = false;
  const pictures = new Map();
  const visible = () => !!bar && !bar.hidden;
  const acceptsPaste = () => visible() && document.activeElement === field && !publishing && !picking;
  const errorText = error => error?.message || String(error);
  const rootRoute = () => ({page:'resources', peer:'local', path:'', ...(lastPublished ? {select:lastPublished} : {})});

  function resizeText(){
    field.style.height = 'auto';
    field.style.height = Math.min(field.scrollHeight + 2, 100) + 'px';
  }
  function updateButtons(){
    const busy = publishing || picking;
    pick.disabled = busy;
    add.disabled = busy;
    preview.disabled = busy;
    const count = pictures.size + (field.value.trim() ? 1 : 0);
    post.disabled = busy || count === 0;
    post.textContent = publishing ? '发布中' : count > 1 ? '发布 (' + count + ')' : '发布';
    bar.setAttribute('aria-busy', String(busy));
  }
  function removePicture(value){
    if (value.url) URL.revokeObjectURL(value.url);
    pictures.get(value).remove();
    pictures.delete(value);
    preview.hidden = !pictures.size;
    updateButtons();
  }
  function appendPicture(value){
    const name = value.name || '粘贴的图片';
    const chip = document.createElement('div');
    chip.className = 'compose-attachment';
    chip.innerHTML = UI.icon('image') + '<span></span><button type="button">' + UI.icon('close',16) + '</button>';
    const source = value.thumbnail || value.url || value.data;
    if (source) {
      const image = new Image();
      image.alt = '';
      image.src = source;
      chip.firstElementChild.replaceWith(image);
    }
    chip.querySelector('span').textContent = name;
    const remove = chip.querySelector('button');
    remove.setAttribute('aria-label','移除待发布图片 ' + name);
    remove.onclick = () => {
      if (publishing || picking) return;
      removePicture(value);
      if (value.token) UI.run(() => UI.call('discardPhoto',{token:value.token}));
    };
    pictures.set(value,chip);
    preview.appendChild(chip);
    preview.hidden = false;
    updateButtons();
  }
  function stageImage(value){
    if (value?.kind !== 'image' || typeof value.data !== 'string' || !value.data.startsWith('data:image/png;base64,')) {
      throw Error('没有可添加的图片');
    }
    appendPicture(value);
  }
  function acceptImage(value){
    if (!acceptsPaste()) return false;
    try { stageImage(value); return true; }
    catch (error) { UI.toast(errorText(error)); return false; }
  }
  function insertText(text){
    field.setRangeText(text, field.selectionStart, field.selectionEnd, 'end');
    resizeText();
    updateButtons();
  }
  async function readDraft(kind){
    if (!visible() || publishing || picking) return;
    picking = true;
    updateButtons();
    try {
      if (kind === 'pickPhotos') {
        const chosen = await UI.call('pickPhotos',{usage:'draft'});
        for (const image of chosen) appendPicture(image);
        return;
      }
      const result = await UI.call(kind, {});
      if (!result) return;
      if (result.kind === 'image') stageImage(result);
      else if (result.kind === 'text' && typeof result.text === 'string') insertText(result.text);
      else throw Error('剪贴板中没有可用的文字或图片');
    } catch (error) {
      UI.toast(errorText(error));
    } finally {
      picking = false;
      updateButtons();
    }
  }
  const paste = () => readDraft('clipboardRead');
  function pngData(file){
    return new Promise((resolve,reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(reader.result);
      reader.onerror = () => reject(Error('无法读取待发布图片'));
      reader.readAsDataURL(file);
    });
  }

  async function publish(){
    if (!visible() || publishing || picking || post.disabled) return;
    const text = field.value;
    let sent = 0;
    publishing = true;
    updateButtons();
    try {
      if (text.trim()) {
        const result = await UI.call('temp', {kind:'text', text});
        lastPublished = result.id;
        sent++;
        // Keep edits made by an input method while a native request was in flight.
        if (field.value === text) field.value = '';
        else if (field.value.startsWith(text)) field.value = field.value.slice(text.length);
      }
      for (const image of pictures.keys()) {
        const result = image.token
          ? await UI.call('publishPhoto', {token:image.token})
          : await UI.call('temp', {kind:'image', data:image.file ? await pngData(image.file) : image.data});
        lastPublished = result.id;
        sent++;
        removePicture(image);
      }
      if (!text.trim() && field.value === text) field.value = '';
      UI.toast(sent > 1 ? '已发布 ' + sent + ' 项临时资源' : '已发布到本机临时资源');
    } catch (error) {
      UI.toast((sent ? '已发布 ' + sent + ' 项，其余保留在草稿中。' : '') + errorText(error));
    } finally {
      publishing = false;
      resizeText();
      updateButtons();
      if (sent && visible() && !route.path) await MobileRA.refresh();
    }
  }

  function build(){
    bar = document.getElementById('composer');
    bar.setAttribute('aria-label','发布本机临时资源');
    bar.innerHTML =
      '<button type="button" class="compose-path" hidden>发布到本机开放区 / 临时资源 ' + UI.icon('chevron',14) + '</button>' +
      '<fieldset class="compose-preview" aria-label="待发布图片" hidden></fieldset>' +
      '<div class="compose-row"><button type="button" class="compose-add" aria-label="更多添加方式">' + UI.icon('plus',22) + '</button>' +
        '<textarea rows="1" aria-label="待发布文字" placeholder="输入或粘贴文字" enterkeyhint="enter"></textarea>' +
        '<button type="button" class="compose-pick" aria-label="选择待发布图片">' + UI.icon('image',21) + '</button>' +
        '<button type="button" class="compose-post">发布</button></div>';
    field = bar.querySelector('textarea');
    add = bar.querySelector('.compose-add');
    pick = bar.querySelector('.compose-pick');
    post = bar.querySelector('.compose-post');
    preview = bar.querySelector('.compose-preview');
    destination = bar.querySelector('.compose-path');
    destination.onclick = () => UI.go(rootRoute());
    add.onclick = () => MobileRA.addMenu({pasteDraft:paste});
    pick.onclick = () => readDraft('pickPhotos');
    post.onpointerdown = event => { if (document.activeElement === field) event.preventDefault(); };
    post.onclick = publish;
    field.oninput = () => { resizeText(); updateButtons(); };
    field.onbeforeinput = event => { if (publishing && event.cancelable) event.preventDefault(); };
    field.onpaste = event => {
      if (publishing || picking) { event.preventDefault(); return; }
      const transfer = event.clipboardData;
      const imageItem = Array.from(transfer?.items || []).find(it => it.type.startsWith('image/'));
      const file = imageItem?.type === 'image/png' && imageItem.getAsFile();
      if (file) {
        event.preventDefault();
        if (file.size > 16*1024*1024) { UI.toast('临时图片上限为 16 MiB'); return; }
        // Retain the clipboard blob and encode only when the user publishes it.
        appendPicture({file, url:URL.createObjectURL(file)});
      } else if (!transfer || imageItem || !Array.from(transfer.types).includes('text/plain')) {
        // Android can resolve image URIs and normalize other supported formats to PNG.
        event.preventDefault();
        void paste();
      }
    };
    field.onkeydown = event => {
      if (event.ctrlKey && event.key === 'Enter' && !event.isComposing) {
        event.preventDefault(); void publish();
      }
    };
    updateButtons();
  }

  function update(next){
    if (!bar) build();
    route = next;
    const active = route.page === 'resources' && route.peer === 'local' && !route.detail;
    const wasHidden = bar.hidden;
    bar.hidden = !active;
    if (!active) return;
    destination.hidden = !route.path;
    if (wasHidden) resizeText();
  }
  return {update, acceptsPaste, acceptImage, paste};
})();

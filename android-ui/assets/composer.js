'use strict';

window.MobileComposer = (() => {
  let bar, field, photo, preview, pick, post, attachment, destination, add;
  let route, picture, lastPublished, publishing = false, picking = false;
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
    attachment.disabled = busy;
    post.disabled = busy || (!field.value.trim() && !picture);
    post.textContent = publishing ? '发布中' : '发布';
    pick.setAttribute('aria-label', picture ? '更换待发布图片' : '选择待发布图片');
    bar.setAttribute('aria-busy', String(busy));
  }
  function setPicture(value){
    if (picture?.url) URL.revokeObjectURL(picture.url);
    picture = value;
    if (value) photo.src = value.url || value.data;
    else photo.removeAttribute('src');
    preview.hidden = !value;
    updateButtons();
  }
  function stageImage(value){
    if (value?.kind !== 'image' || typeof value.data !== 'string' || !value.data.startsWith('data:image/png;base64,')) {
      throw Error('没有可添加的图片');
    }
    setPicture(value);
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
    const text = field.value, image = picture;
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
      if (image) {
        const content = image.file ? {kind:'image', data:await pngData(image.file)} : image;
        const result = await UI.call('temp', content);
        lastPublished = result.id;
        sent++;
        if (picture === image) setPicture(null);
        if (!text.trim() && field.value === text) field.value = '';
      }
      UI.toast(sent === 2 ? '已发布文字和图片' : '已发布到本机临时资源');
    } catch (error) {
      UI.toast((sent ? '文字已发布，图片仍在草稿中。' : '') + errorText(error));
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
      '<div class="compose-preview" hidden><img alt="待发布图片"><span>待发布图片</span>' +
        '<button type="button" aria-label="移除待发布图片">' + UI.icon('close',16) + '</button></div>' +
      '<div class="compose-row"><button type="button" class="compose-add" aria-label="更多添加方式">' + UI.icon('plus',22) + '</button>' +
        '<textarea rows="1" aria-label="待发布文字" placeholder="输入或粘贴文字" enterkeyhint="enter"></textarea>' +
        '<button type="button" class="compose-pick" aria-label="选择待发布图片">' + UI.icon('image',21) + '</button>' +
        '<button type="button" class="compose-post">发布</button></div>';
    field = bar.querySelector('textarea');
    add = bar.querySelector('.compose-add');
    pick = bar.querySelector('.compose-pick');
    post = bar.querySelector('.compose-post');
    preview = bar.querySelector('.compose-preview');
    photo = preview.querySelector('img');
    attachment = preview.querySelector('button');
    destination = bar.querySelector('.compose-path');
    destination.onclick = () => UI.go(rootRoute());
    add.onclick = () => MobileRA.addMenu({pasteDraft:paste});
    pick.onclick = () => readDraft('pickImage');
    attachment.onclick = () => setPicture(null);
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
        setPicture({file, url:URL.createObjectURL(file)});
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

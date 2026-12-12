/* Temporary bytes are published only after the user selects Add. */
window.Temporary = (() => {
  'use strict';

  const raster = /^image\/(png|jpeg|webp|gif|bmp|avif|x-icon|vnd\.microsoft\.icon)$/i;
  const rasterName = /\.(png|jpe?g|webp|gif|bmp|avif|ico)$/i;
  const label = 'style="display:grid;gap:6px;margin:0 0 14px"';
  const field =
    'style="box-sizing:border-box;width:100%;padding:8px 10px;border:1px solid #d0d5d4;border-radius:6px;font:inherit"';
  const previewStyle =
    'display:block;max-width:100%;max-height:260px;margin:auto;object-fit:contain;border-radius:5px';
  const $ = (sel) => document.querySelector(sel);

  function accessible(device) {
    return device ? FX.canRead(device) : FX.local;
  }

  function identity() {
    return FX.local ? null : FX.deviceId();
  }

  function add(kind = 'text', initial) {
    if (!FX.local) return;
    const image = kind === 'image';
    let source = '';
    let bytes = 0;
    let reading = 0;
    const body =
      '<label ' +
      label +
      '>名称<input data-temp-name ' +
      field +
      ' maxlength="180" placeholder="可选"></label>' +
      (image
        ? '<div data-temp-drop tabindex="0" style="border:1px dashed #b8c5c2;border-radius:8px;padding:22px;text-align:center">' +
          '<div data-temp-photo></div><p data-temp-hint style="margin:8px 0">在此粘贴或拖入图片</p>' +
          '<button type="button" data-temp-pick>选择图片</button>' +
          '<input data-temp-image type="file" accept="image/png,image/jpeg,image/webp,image/gif,image/bmp,image/avif" hidden></div>'
        : '<label ' +
          label +
          '>内容<textarea data-temp-text ' +
          field +
          ' rows="8" placeholder="输入文字，或按 Ctrl+V 粘贴"></textarea></label>') +
      '<p data-temp-error role="status" style="margin:8px 0 0;color:#9f4437"></p>';
    FX.dialog(image ? '添加临时图片' : '添加临时文本', body, [
      { label: '取消' },
      {
        label: '添加',
        primary: true,
        keep: true,
        async run() {
          if (!FX.local) return FX.closeDialog();
          const text = image ? '' : $('[data-temp-text]').value;
          if (image ? !source : !text.trim()) {
            $('[data-temp-error]').textContent = image ? '请先选一张图片。' : '请先输入内容。';
            return;
          }
          const name = $('[data-temp-name]').value.trim();
          const submit = $('#dialog-actions .primary');
          submit.disabled = true;
          try {
            let data = source;
            if (image && !data.startsWith('data:image/png;base64,')) {
              const blob = await png({body:source});
              data = await new Promise((resolve,reject) => {
                const reader = new FileReader();
                reader.onload = () => resolve(reader.result);
                reader.onerror = () => reject(Error('无法读取图片'));
                reader.readAsDataURL(blob);
              });
            }
            await FX.call('temp', image ? {kind:'image',name,data} : {kind:'text',name,text});
          } finally { submit.disabled = false; }
          FX.closeDialog();
          await Commander.showRegistered('clips');
          FX.toast('已加入本机临时资源');
        },
      },
    ]);
    if (!image) {
      const editor = $('[data-temp-text]');
      if (typeof initial === 'string') editor.value = initial;
      editor.focus();
      return;
    }
    const error = $('[data-temp-error]');
    const photo = $('[data-temp-photo]');
    const name = $('[data-temp-name]');
    const load = (url, size, suggested) => {
      source = url;
      bytes = size;
      if (!name.value) name.value = suggested || '';
      error.textContent = '';
      photo.replaceChildren();
      const img = new Image();
      img.alt = '待添加图片';
      img.style.cssText = previewStyle;
      img.onerror = () => {
        if (source !== url) return;
        source = '';
        error.textContent = '无法预览此图片，请选择其他文件。';
      };
      img.src = url;
      photo.append(img);
      $('[data-temp-hint]').textContent = '粘贴或拖入另一张图片可替换';
    };
    const loadFile = (file) => {
      if (!file || !(raster.test(file.type) || (!file.type && rasterName.test(file.name || '')))) {
        error.textContent = '请选择常见格式的图片。';
        return;
      }
      if (file.size > 24*1024*1024) {
        error.textContent = '临时图片较大，请将原文件直接登记到开放区。';
        return;
      }
      const token = ++reading;
      const reader = new FileReader();
      reader.onload = () => {
        if (token !== reading || !$('#dialog').open) return;
        load(String(reader.result), file.size, file.name || '剪贴板图片');
      };
      reader.onerror = () => {
        if (token === reading) error.textContent = '无法读取所选图片。';
      };
      const ext = (file.name || '').split('.').pop().toLowerCase();
      const mime = { jpg: 'jpeg', ico: 'x-icon' }[ext] || ext;
      reader.readAsDataURL(file.type ? file : new Blob([file], { type: 'image/' + mime }));
    };
    const input = $('[data-temp-image]');
    $('[data-temp-pick]').onclick = () => input.click();
    input.onchange = () => {
      if (input.files.length) loadFile(input.files[0]);
    };
    const drop = $('[data-temp-drop]');
    drop.ondragover = (e) => {
      e.preventDefault();
      e.dataTransfer.dropEffect = 'copy';
    };
    drop.ondrop = (e) => {
      e.preventDefault();
      e.stopPropagation();
      loadFile(e.dataTransfer.files[0]);
    };
    const modal = $('#dialog');
    function paste(e) {
      const file = Array.from(e.clipboardData?.items || [])
        .find((i) => i.kind === 'file' && raster.test(i.type))
        ?.getAsFile();
      if (file) {
        e.preventDefault();
        e.stopPropagation();
        loadFile(file);
      }
    }
    modal.addEventListener('paste', paste);
    modal.addEventListener(
      'close',
      () => {
        modal.removeEventListener('paste', paste);
        reading++;
      },
      { once: true },
    );
    drop.focus();
    if (initial instanceof Blob) loadFile(initial);
  }

  function sourceURL(item) {
    return /^data:image\/(png|jpeg|webp|gif|bmp|avif|x-icon|vnd\.microsoft\.icon);base64,/i.test(item.body)
      ? item.body
      : '';
  }

  let copying = 0;
  async function copyResources(peer, ids, asContent = false) {
    const attempt = ++copying;
    const waiting = setTimeout(() => {
      if (attempt === copying) FX.toast('正在准备复制，完成后即可粘贴…');
    }, 350);
    try {
      const written = await FX.call('clipboardCopy', {peer, ids, asContent});
      if (attempt !== copying) return;
      if (written === 'fileOnly') FX.toast('已复制原文件。此图片可作为附件或粘贴到文件夹');
      else FX.toast(written ? '已复制 ' + ids.length + ' 项，可直接粘贴' : '剪贴板已有新内容，本次复制已取消');
    } catch (error) {
      if (attempt === copying) FX.fault(error);
    } finally {
      clearTimeout(waiting);
    }
  }

  async function pasteEvent(event, allowTemporary) {
    const data = event.clipboardData;
    if (!data) return;
    event.preventDefault();
    // Chromium only exposes event data synchronously. Prefer our own RA
    // selection for in-app paste even when it also has an image or text flavor.
    const image = allowTemporary && Array.from(data.items).find(
      item => item.kind === 'file' && raster.test(item.type))?.getAsFile();
    const text = allowTemporary && data.getData('text/plain');
    try {
      const snapshot = await FX.call('clipboardReference');
      if (snapshot) Commander.pasteReference(snapshot);
      else if (image) add('image', image);
      else if (text) add('text', text);
      else FX.toast('请先在对端资源窗口复制要获取的项目');
    } catch (error) { FX.fault(error); }
  }

  async function pasteCurrent() {
    try {
      const snapshot = await FX.call('clipboardReference');
      if (snapshot) Commander.pasteReference(snapshot);
      else FX.toast('请先在对端资源窗口复制要获取的项目');
    } catch (error) { FX.fault(error); }
  }

  async function png(item) {
    const url = sourceURL(item);
    if (!url) throw new Error('image unavailable');
    const img = new Image();
    img.src = url;
    await img.decode();
    const canvas = document.createElement('canvas');
    canvas.width = img.naturalWidth;
    canvas.height = img.naturalHeight;
    canvas.getContext('2d').drawImage(img, 0, 0);
    return new Promise((resolve, reject) =>
      canvas.toBlob((blob) => (blob ? resolve(blob) : reject(new Error('image unavailable'))), 'image/png'),
    );
  }

  async function preview(item) {
    const device = identity();
    if (!item || !accessible(device)) return FX.toast('当前设备不可访问');
    const image = item.type === 'image';
    const dialogPeer = device || 'local';
    const marker = crypto.randomUUID();
    FX.dialog(item.name,'<p data-pending-preview="' + marker + '">正在读取…</p>',[{label:'关闭'}]);
    let value;
    try { value = await FX.call('preview',{peer:dialogPeer,path:item.id}); }
    catch(e) {
      const pending = document.querySelector('[data-pending-preview="' + marker + '"]');
      if (pending) pending.textContent = e.message;
      return;
    }
    if (!document.querySelector('dialog[open] [data-pending-preview="' + marker + '"]')) return;
    const data = image ? sourceURL({body:value.data}) : value.text;
    if (typeof data !== 'string' || (image && !data)) {
      FX.dialog(item.name,'<p>当前格式无法预览。</p>',[{label:'关闭'}]); return;
    }
    const content = image ? '<img alt="图片预览" style="' + previewStyle + '" src="' + FX.esc(data) + '">' :
      '<textarea readonly rows="9" aria-label="文字预览" ' + field + '>' + FX.esc(data) + '</textarea>' +
      (value.truncated ? '<p>仅显示开头片段。</p>' : '');
    const actions = [{label:'关闭'}];
    if (device) actions.push({label:'保存到接收位置',run:()=>Transfers.acquire(device,[item])});
    actions.push({label:image ? '复制原图' : '复制文本',primary:true,keep:true,run:()=>copyResources(dialogPeer,[item.id],true)});
    FX.dialog(item.name,content,actions);
  }

  return { add, preview, sourceURL, copyResources, pasteEvent, pasteCurrent };
})();

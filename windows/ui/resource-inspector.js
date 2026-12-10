'use strict';

window.ResourceInspector = (() => {
  const states = new WeakMap();
  const missing = '—';

  function summarize(items) {
    const total = {count:items.length, files:0, folders:0, knownFiles:0, bytes:0, unavailable:0};
    for (const item of items) {
      if (item.invalid) total.unavailable++;
      if (item.type === 'folder') { total.folders++; continue; }
      total.files++;
      const bytes = ResourceView.size(item);
      if (bytes !== null) { total.knownFiles++; total.bytes += bytes; }
    }
    return total;
  }

  function add(parent, tag, className, text) {
    const el = document.createElement(tag);
    if (className) el.className = className;
    if (text !== undefined) el.textContent = text;
    parent.append(el);
    return el;
  }
  const title = (el, name) => add(el, 'h3', 'ri-title', name);
  const note = (el, text) => add(el, 'p', 'ri-note', text);
  function properties(el, pairs) {
    const list = add(el, 'dl', 'ri-properties');
    for (const [label, value] of pairs) {
      add(list, 'dt', '', label);
      add(list, 'dd', '', value);
    }
  }
  function icon(el, kind) {
    const box = add(el, 'span', 'ri-icon kind ' + kind);
    box.innerHTML = FX.icon(kind, 30);
    return box;
  }
  function sizeLabel(bytes, adapter) {
    if (bytes === null) return missing;
    return bytes < 1024 ? adapter.byteLabel(bytes) :
      adapter.byteLabel(bytes) + '（' + bytes.toLocaleString('zh-CN') + ' 字节）';
  }
  function summary(el, total, adapter) {
    icon(el, 'layers');
    title(el, '已选择 ' + total.count + ' 项');
    const fields = [['文件夹', total.folders], ['文件与临时内容', total.files]];
    if (total.files) fields.push(['已知大小合计', total.knownFiles ? sizeLabel(total.bytes, adapter) : missing]);
    if (total.files > total.knownFiles) fields.push(['大小未知', (total.files - total.knownFiles) + ' 项']);
    if (total.unavailable) fields.push(['已失效', total.unavailable + ' 项']);
    properties(el, fields);
  }
  function textContent(el, sample, code) {
    if (!sample || typeof sample.text !== 'string') {
      note(el, '暂时无法读取此文件的文本预览。');
      return;
    }
    if (!sample.text.length) { note(el, '空文本文件'); return; }
    add(el, 'pre', code ? 'ri-text ri-code' : 'ri-text', sample.text);
    if (sample.truncated) note(el, '仅显示开头片段');
  }

  // Defer reading until the selection settles. A late reply belongs only to the
  // inspector instance and selection that requested it.
  function deferred(container, entry, load, show) {
    entry.pending = setTimeout(async () => {
      let value = null;
      if (!container.isConnected || states.get(container) !== entry) return;
      try { value = await load(); } catch { /* unavailable or released file */ }
      if (container.isConnected && states.get(container) === entry) show(value);
    }, 110);
  }

  function media(container, stage, entry, item, kind, adapter, details) {
    icon(stage, kind);
    const fail = () => {
      if (!details) note(stage, kind === 'video' ? '暂无可用的视频代表画面' : '暂无可用的图片预览');
    };
    const show = (url) => {
      if (!url) { fail(); return; }
      const img = new Image();
      img.alt = kind === 'video' ? '视频代表画面' : '图片预览';
      img.className = 'ri-image';
      img.decoding = 'async';
      img.onload = () => {
        if (stage.isConnected && states.get(container) === entry) stage.replaceChildren(img);
      };
      img.onerror = () => { if (stage.isConnected && states.get(container) === entry) fail(); };
      img.src = url;
    };
    deferred(container, entry, () =>
      details ? MediaPreviews.thumbnail(JSON.stringify([adapter.peerId,item.id,item.date || '',item.size])) :
        LiveRA.call('preview',{peer:adapter.peerId,path:item.id}).then(value=>Temporary.sourceURL({body:value?.data})), show);
  }

  function render(container, mode, adapter) {
    const old = states.get(container);
    if (mode === 'closed' || !adapter.accessible) {
      if (old) { clearTimeout(old.pending); states.delete(container); }
      container.replaceChildren();
      if (mode !== 'closed') note(container, '当前无法访问此开放区。');
      return;
    }
    const selected = adapter.selected;
    const item = selected.length === 1 ? selected[0] : null;
    const total = selected.length > 1 ? summarize(selected) : null;
    const path = adapter.path, dir = path.at(-1);
    const where = [adapter.rootName, ...path.map(part => part.name)].join(' ／ ');
    const directorySummary = !selected.length && mode === 'details';
    const currentCount = directorySummary ? adapter.currentCount : null;
    const shownCount = directorySummary ? adapter.items.length : null;
    const sourcePath = adapter.side === 'local' && item?.sourcePath || '';
    const key = [mode, adapter.peerId, where, dir?.picked, currentCount, shownCount,
      item?.id, item?.name, item?.type, item?.size, item?.date, item?.created, item?.invalid, sourcePath,
      item?.body, item?.thumbnail, item?.thumbnailKey, item?.textKey, ...(total ? Object.values(total) : [])];
    if (old && key.length === old.key.length && key.every((v, i) => v === old.key[i])) return;
    if (old) clearTimeout(old.pending);
    const entry = {key, pending:null};
    states.set(container, entry);
    container.replaceChildren();
    container.tabIndex = 0;
    container.setAttribute('aria-label', mode === 'details' ? '资源详细信息' : '资源预览内容');
    container.scrollTop = 0;
    if (total) { summary(container, total, adapter); return; }
    if (!item) {
      if (mode === 'preview') { note(container, '选择一个文件或临时资源以查看预览。'); return; }
      icon(container, 'folder');
      title(container, dir?.name || adapter.rootName);
      const fields = [['位置', where]];
      if (dir?.picked) fields.push(['目录内容', '尚未读取']);
      else {
        fields.push(['项目数', currentCount]);
        if (shownCount !== currentCount) fields.push(['当前显示', shownCount + ' 项']);
      }
      properties(container, fields);
      return;
    }

    const kind = adapter.kind(item);
    const visual = ['image','video'].includes(kind);
    const size = ResourceView.size(item);
    const details = mode === 'details';
    if (details || visual) {
      const stage = add(container, 'div', 'ri-art' + (details ? ' ri-compact' : ''));
      if (visual && !item.invalid) media(container, stage, entry, item, kind, adapter, details);
      else icon(stage, kind);
    }
    title(container, item.name);
    if (details) {
      const fields = [['类型', ResourceView.type(item)]];
      if (item.type !== 'folder') fields.push(['大小', sizeLabel(size, adapter)]);
      fields.push(['创建时间', ResourceView.formatDate(item.created)],
        ['修改时间', ResourceView.formatDate(item.date)], ['所在位置', where]);
      if (sourcePath) fields.push(['本机来源', sourcePath]);
      fields.push(['状态', item.invalid ? '已失效' : '可用']);
      properties(container, fields);
      return;
    }
    if (item.invalid) { note(container, '原位置已失效，暂时无法预览。'); return; }
    if (visual) {
      note(container, [kind === 'video' ? '视频代表画面' : ResourceView.type(item), size === null ? '' : adapter.byteLabel(size)].filter(Boolean).join(' · '));
      return;
    }
    if (kind === 'text' || kind === 'code' || /\.(log|csv|tsv|ya?ml|toml|ini|cfg|conf|xml|html?|css|jsx?|mjs|cjs|tsx?|py|go|cpp|hpp|cs|java|kt|rs|sh|ps1|sql)$/i.test(item.name)) {
      const loading = note(container, '正在读取文本…');
      deferred(container, entry, () => LiveRA.call('preview',{peer:adapter.peerId,path:item.id}), result => {
        loading.remove();
        textContent(container,result,kind === 'code');
      });
    } else {
      note(container, item.type === 'folder' ? '打开文件夹可浏览其内容。' :
        [ResourceView.type(item), size === null ? '' : adapter.byteLabel(size), '暂无内容预览'].filter(Boolean).join(' · '));
    }
  }
  return {render, summarize};
})();

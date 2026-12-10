'use strict';

window.ResourceView = (() => {
  const views = { details: '详细信息', list: '紧凑列表', icons: '大图标', tiles: '平铺' };
  const sorts = { name: '名称', type: '类型', created: '创建时间', date: '修改时间', size: '大小' };
  const collator = new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' });
  const timeFormat = new Intl.DateTimeFormat('sv-SE', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  });
  const storageKey = (id) => 'fax.resource-view.v1.' + id;

  function read(id) {
    let value;
    try {
      value = JSON.parse(localStorage.getItem(storageKey(id)));
    } catch {
      /* private profile */
    }
    return {
      view: Object.hasOwn(views, value?.view) ? value.view : 'details',
      sort: Object.hasOwn(sorts, value?.sort) ? value.sort : 'name',
      descending: value?.descending === true,
    };
  }
  function save(id, { view, sort, descending }) {
    try {
      localStorage.setItem(storageKey(id), JSON.stringify({ view, sort, descending }));
    } catch {
      /* browsing preferences still work for this window */
    }
  }
  function type(item) {
    if (item.type === 'folder') return '文件夹';
    if (item.temp) return item.type === 'image' ? '临时图片' : '临时文字';
    const match = /\.([^.]+)$/.exec(item.name);
    return match ? match[1].toUpperCase() + ' 文件' : '文件';
  }
  function timestamp(value) {
    const t =
      typeof value === 'number' ? value : typeof value === 'string' && value ? Date.parse(value) : NaN;
    return Number.isFinite(t) ? t : null;
  }
  function formatDate(value) {
    const t = timestamp(value);
    if (t === null) return '—';
    // A date-only value has no time zone or time of day.
    if (typeof value === 'string' && /^\d{4}-\d\d-\d\d$/.test(value)) return value;
    return timeFormat.format(t);
  }
  const size = (item) =>
    item.invalid || !Number.isFinite(item.size) || item.type === 'folder' ? null : item.size;
  function order(items, prefs) {
    const { sort, descending } = prefs;
    function value(item) {
      if (sort === 'type') return type(item);
      if (sort === 'size') return size(item);
      if (sort === 'name') return item.name;
      return timestamp(item[sort]);
    }
    return items.sort((a, b) => {
      if ((sort === 'name' || sort === 'type') && (a.type === 'folder') !== (b.type === 'folder'))
        return a.type === 'folder' ? -1 : 1;
      const av = value(a),
        bv = value(b);
      if ((av === null) !== (bv === null)) return av === null ? 1 : -1;
      const delta = av === null ? 0 : typeof av === 'string' ? collator.compare(av, bv) : av - bv;
      return (descending ? -delta : delta) || collator.compare(a.name, b.name) || a.id.localeCompare(b.id);
    });
  }
  return { views, sorts, read, save, type, formatDate, size, order };
})();

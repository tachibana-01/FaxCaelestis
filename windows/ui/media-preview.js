'use strict';
window.MediaPreviews = (() => {
  const cache = new Map(), requests = new Map(), watchers = new Map(), visible = new Set();
  let cachedBytes = 0, active = 0, generation = 0;
  function clear() { generation++; cache.clear(); requests.clear(); cachedBytes = 0; }
  function thumbnail(key) {
    if (cache.has(key)) {
      const url=cache.get(key); cache.delete(key); cache.set(key,url); return Promise.resolve(url);
    }
    if (requests.has(key)) return requests.get(key);
    const [peer,path] = JSON.parse(key);
    const stamp = generation;
    const req = LiveRA.call('preview',{peer,path,thumbnail:true}).then(value=>{
      const url = Temporary.sourceURL({body:value?.data});
      if(stamp!==generation) return '';
      cache.set(key,url);
      cachedBytes+=url.length;
      while (cache.size>128 || cachedBytes>8*1024*1024) {
        const first=cache.keys().next().value; cachedBytes-=cache.get(first).length; cache.delete(first);
      }
      return url;
    }).catch(()=>'').finally(()=>{if (requests.get(key)===req) requests.delete(key);});
    requests.set(key,req);
    return req;
  }
  function drain() {
    while(active<3 && visible.size) {
      const cell=visible.values().next().value;
      visible.delete(cell);
      if (!cell.isConnected) continue;
      const key=cell.dataset.thumbnailKey;
      active++;
      thumbnail(key).then(url=>{
        if(!cell.isConnected || cell.dataset.thumbnailKey!==key || !url) return;
        const img=new Image();
        img.alt=''; img.draggable=false;
        img.onload=()=>{if(cell.isConnected && cell.dataset.thumbnailKey===key){cell.replaceChildren(img);cell.classList.add('has-thumbnail');}};
        img.src=url;
      }).finally(()=>{active--;drain();});
    }
  }
  function bind(scroller) {
    for(const [target,o] of watchers) if(!target.isConnected || target===scroller){o.disconnect(); watchers.delete(target);}
    const cells=scroller.querySelectorAll('[data-thumbnail-key]');
    if(!cells.length) return;
    const observer=new IntersectionObserver(entries=>{
      for(const e of entries) {
        if(e.isIntersecting && !e.target.classList.contains('has-thumbnail')) visible.add(e.target);
        else visible.delete(e.target);
      }
      drain();
    },{root:scroller,rootMargin:'40px 0px'});
    watchers.set(scroller,observer);
    cells.forEach(cell=>observer.observe(cell));
  }
  function unbind() { for(const o of watchers.values()) o.disconnect(); watchers.clear(); visible.clear(); }
  return {bind,unbind,thumbnail,clear};
})();

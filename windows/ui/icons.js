// Compact line icons share one baseline with native Windows controls.
(function () {
  const paths = {
    layers: '<path d="m3 7 9-4.5L21 7l-9 4.5zM3 12l9 4.5 9-4.5M3 17l9 4.5 9-4.5"/>',
    folder:
      '<path d="M3 7a2 2 0 0 1 2-2h5l2 2h7a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/><path d="M3 10h18"/>',
    file: '<path d="M6 3h8l5 5v13H6zM14 3v5h5M9 13h7M9 16h5"/>',
    code: '<path d="m8 7-5 5 5 5m8-10 5 5-5 5m-3-13-2 18"/>',
    zip: '<path d="M6 3h9l4 4v14H6zM11 4v2m1 1v2m-1 1v2m1 1v2"/><rect x="10" y="16" width="4" height="3" rx="1"/>',
    image:
      '<rect x="3" y="3" width="18" height="18" rx="3"/><circle cx="8.5" cy="8" r="1.5"/><path d="m3 17 5-5 4 4 3-5 6 7"/>',
    video:
      '<rect x="2.5" y="4" width="19" height="16" rx="2"/><path d="m10 8 6 4-6 4z"/>',
    text: '<path d="M4 6h16M4 10h12M4 14h16M4 18h10"/>',
    desktop: '<rect x="2.5" y="4" width="19" height="13" rx="2"/><path d="M12 17v4m-5 0h10"/>',
    phone: '<rect x="6" y="2" width="12" height="20" rx="2.8"/><path d="M10 5h4m-3 14h2"/>',
    laptop: '<rect x="5" y="4" width="14" height="12" rx="1.6"/><path d="m5 16-3 3v1h20v-1l-3-3"/>',
    shield: '<path d="m12 2 8 3v6c0 5-3.5 8.5-8 11-4.5-2.5-8-6-8-11V5z"/><path d="m8.5 11.5 2.5 2.5 4.5-5"/>',
    lock: '<rect x="5" y="10" width="14" height="11" rx="2"/><path d="M8 10V7a4 4 0 0 1 8 0v3m-4 4v3"/>',
    download: '<path d="M12 3v12m-4-4 4 4 4-4M4 16v4h16v-4"/>',
    transfer: '<path d="M4 7h15m-4-4 4 4-4 4M20 17H5m4 4-4-4 4-4"/>',
    clock: '<circle cx="12" cy="12" r="9"/><path d="M12 6v6l4 2"/>',
    settings:
      '<path d="m9 4 1-2h4l1 2 3 2 2 .3 2 3.4-1 2v2l1 2-2 3.4-2 .3-3 2-1 1h-4l-1-2-3-1.5-2-.3-2-3.4 1-2v-2l-1-2 2-3.4L6 6z" transform="translate(1 1) scale(.91)"/><circle cx="12" cy="12" r="3"/>',
    add: '<path d="M12 5v14M5 12h14"/>',
    down: '<path d="m7 10 5 5 5-5"/>',
    right: '<path d="m9 5 7 7-7 7"/>',
    back: '<path d="m14 5-7 7 7 7"/>',
    up: '<path d="M12 20V4m-7 7 7-7 7 7"/>',
    copy: '<rect x="8" y="8" width="12" height="13" rx="2"/><path d="M16 8V4H4v12h4"/>',
    search: '<circle cx="10.5" cy="10.5" r="6.5"/><path d="m16 16 5 5"/>',
    grid: '<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/>',
    list: '<path d="M8 6h13M8 12h13M8 18h13M3 6h1M3 12h1M3 18h1"/>',
    sort: '<path d="M4 6h16M4 11h12M4 16h8"/>',
    more: '<circle cx="4" cy="12" r="1" fill="currentColor"/><circle cx="12" cy="12" r="1" fill="currentColor"/><circle cx="20" cy="12" r="1" fill="currentColor"/>',
    clip: '<rect x="5" y="4" width="14" height="17" rx="2"/><rect x="9" y="2" width="6" height="4" rx="1" fill="white"/>',
    check: '<path d="m4 12 5 5L20 6"/>',
    alert: '<path d="m12 3 10 18H2zM12 9v4m0 3v.2"/>',
    refresh: '<path d="M20 10a8 8 0 1 0-.5 6M20 4v6h-6"/>',
    users:
      '<circle cx="9" cy="8" r="3"/><path d="M2 20v-2a7 7 0 0 1 14 0v2m0-14a3 3 0 0 1 0 6m2 3c3 .5 4 2.5 4 5"/>',
    trash: '<path d="M3 6h18M9 6V3h6v3m3 1-1 14H7L6 7m4 3v7m4-7v7"/>',
    pause: '<path d="M8 5v14M16 5v14" stroke-width="3"/>',
    play: '<path d="m7 4 13 8-13 8z"/>',
    wifi: '<path d="M2 8a15 15 0 0 1 20 0M5 12a10 10 0 0 1 14 0m-11 4a5 5 0 0 1 8 0"/><circle cx="12" cy="20" r="1"/>',
    info: '<circle cx="12" cy="12" r="9"/><path d="M12 10v7m0-11v1"/>',
    x: '<path d="m6 6 12 12M18 6 6 18"/>',
    edit: '<path d="m4 20 5-1 12-12-4-4L5 15zM14 6l4 4"/>',
    arrow: '<path d="M4 12h16m-6-6 6 6-6 6"/>',
    link: '<path d="m9 15 6-6m-2-3 2-2a4 4 0 1 1 6 6l-3 3m-7 5-2 2a4 4 0 1 1-6-6l3-3"/>',
    home: '<path d="m3 10 9-7 9 7v10h-6v-6H9v6H3z"/>',
    panel: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9 4v16"/>',
    pin: '<path d="m15.8 3.2 5 5-2.6 1-3.7 3.7-.5 3.5-2.7-2.7-5.8 5.8-.9-.9 5.8-5.8-2.7-2.7 3.5-.5 3.7-3.7z"/>',
  };
  window.FxIcon = (name, size = 18) => {
    if (name === 'brand') {
      return `<img class="ico" alt="" src="logo-windows.png" width="${Number(size)}" height="${Number(size)}" draggable="false" />`;
    }
    return '<svg class="ico" aria-hidden="true" width="' +
    Number(size) +
    '" height="' +
    Number(size) +
    '" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round">' +
    (paths[name] || paths.file) +
    '</svg>';
  };
})();

package panel

import (
	"crypto/sha256"
	"encoding/hex"
)

// panelJSVersion goes in panel.js's address, so a browser holding an older
// copy in its cache asks for the new one after an upgrade.
var panelJSVersion = func() string {
	h := sha256.Sum256([]byte(panelJS))
	return hex.EncodeToString(h[:6])
}()

// panelJS adds what plain HTML cannot: Ctrl K (or /) opens "Go to…" with
// its search focused, typing there filters the pages, Escape or a click
// outside closes the open menu, opening one menu closes the others, and the
// sidebar keeps its scroll from page to page.
// Without it every menu still opens and every link works.
const panelJS = `(() => {
  // The sidebar scrolls on its own and every page is a new load: keep its
  // place across pages, and bring the current page's entry into view.
  const side = document.querySelector('aside.side');
  if (side) {
    const key = 'fireguild.side.scroll';
    const saved = Number(sessionStorage.getItem(key));
    if (saved) side.scrollTop = saved;
    const here = Array.from(side.querySelectorAll('nav a[aria-current="page"]')).find(a => a.offsetParent);
    if (here) {
      const r = here.getBoundingClientRect(), box = side.getBoundingClientRect();
      if (r.top < box.top || r.bottom > box.bottom) here.scrollIntoView({block: 'nearest'});
    }
    addEventListener('pagehide', () => sessionStorage.setItem(key, String(side.scrollTop)));
  }
  const menus = () => document.querySelectorAll('details[data-menu]');
  const closeAll = (except) => menus().forEach(d => { if (d !== except) d.open = false; });
  menus().forEach(d => d.addEventListener('toggle', () => { if (d.open) closeAll(d); }));
  document.addEventListener('click', e => { if (!e.target.closest('details[data-menu]')) closeAll(null); });
  const go = document.querySelector('details[data-goto]');
  const q = go && go.querySelector('[data-goto-q]');
  const links = go ? Array.from(go.querySelectorAll('nav a')) : [];
  const filter = () => {
    const t = q.value.trim().toLowerCase();
    let first = null;
    links.forEach(a => {
      const hit = !t || a.textContent.toLowerCase().includes(t);
      a.hidden = !hit;
      if (hit && !first) first = a;
    });
    go.querySelectorAll('.group').forEach(g => { g.hidden = !!t; });
    return first;
  };
  if (go) {
    go.addEventListener('toggle', () => { if (go.open) { q.value = ''; filter(); if (!matchMedia('(pointer: coarse)').matches) q.focus(); } });
    q.addEventListener('input', filter);
    q.addEventListener('keydown', e => {
      if (e.key === 'Enter') { const a = filter(); if (a) { e.preventDefault(); location.href = a.href; } }
    });
  }
  document.addEventListener('keydown', e => {
    const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement && document.activeElement.tagName);
    if (go && ((e.key === 'k' && (e.ctrlKey || e.metaKey)) || (e.key === '/' && !typing))) {
      e.preventDefault(); go.open = true;
    } else if (e.key === 'Escape') {
      const open = document.querySelector('details[data-menu][open]');
      if (open) { open.open = false; open.querySelector('summary').focus(); }
    }
  });
})();
`

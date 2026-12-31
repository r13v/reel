(() => {
  if (window.__demoCursor) return;
  window.__demoCursor = true;

  const pageCSS = document.createElement('style');
  pageCSS.textContent = '[data-demo-hide] { display: none !important; } html { scrollbar-width: none; }';
  const css = document.createElement('style');
  css.textContent = `
    #__layer {
      position: fixed; inset: 0; width: auto; height: auto; margin: 0; padding: 0; border: 0;
      background: none; overflow: visible; pointer-events: none;
    }
    #__cur {
      position: fixed; left: 0; top: 0; z-index: 2147483647; pointer-events: none;
      width: 28px; height: 28px; transform: translate(-100px,-100px);
      will-change: transform; filter: drop-shadow(0 1px 2px rgba(0,0,0,.38));
    }
    #__cur svg { display: block; overflow: visible; transform-origin: 5px 3px; }
    #__cur g { display: none; }
    #__cur[data-shape="arrow"] .arrow, #__cur[data-shape="hand"] .hand, #__cur[data-shape="text"] .text { display: inline; }
    #__cur.touch {
      width: 44px; height: 44px; margin: -22px 0 0 -22px; border-radius: 50%; filter: none;
      background: rgba(23,23,23,.28); box-shadow: 0 0 0 2px rgba(255,255,255,.85), 0 2px 8px rgba(0,0,0,.3);
      opacity: 0; transition: opacity .3s ease-out;
    }
    #__cur.touch.down { opacity: 1; transition: none; }
    #__ring {
      position: fixed; left: 0; top: 0; z-index: 2147483646; pointer-events: none;
      width: 48px; height: 48px; margin: -24px 0 0 -24px; border-radius: 50%;
      background: rgba(23,23,23,.22); box-shadow: 0 0 0 2px rgba(255,255,255,.8);
      opacity: 0; transform: scale(.3);
    }
    #__ring.go { animation: __ring .45s ease-out; }
    @keyframes __ring {
      0% { opacity: .95; transform: scale(.3); }
      100% { opacity: 0; transform: scale(1.3); }
    }
    #__hud {
      --hud-x: 0; --hud-y: 8px;
      position: fixed; z-index: 2147483645; pointer-events: none;
      transform: translate(var(--hud-x), var(--hud-y)); opacity: 0;
      display: inline-flex; align-items: center; gap: 8px;
      padding: 12px 22px; border-radius: 12px;
      background: color-mix(in srgb, var(--reel-bg, #09090b) 90%, transparent);
      color: var(--reel-fg, #f8fafc);
      border: 1px solid color-mix(in srgb, var(--reel-accent, #3b82f6) 55%, rgba(255, 255, 255, 0.18));
      box-shadow: 0 12px 32px rgba(0, 0, 0, 0.38);
      font: 600 22px/1 -apple-system, BlinkMacSystemFont, "SF Pro Display", ui-sans-serif, system-ui, sans-serif;
      letter-spacing: 0.02em;
      transition: opacity .12s ease-out, transform .12s ease-out;
    }
    #__hud[data-pos^="bottom"] { bottom: 44px; }
    #__hud[data-pos^="top"] { top: 44px; --hud-y: -8px; }
    #__hud[data-pos$="left"] { left: 44px; }
    #__hud[data-pos$="right"] { right: 44px; }
    #__hud[data-pos="bottom"], #__hud[data-pos="top"] { left: 50%; --hud-x: -50%; }
    #__hud.show { opacity: 1; transform: translate(var(--hud-x), 0); }
  `;

  const touch = !!window.__demoTouch;
  const cur = document.createElement('div');
  cur.id = '__cur';
  if (touch) cur.className = 'touch';
  const NS = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(NS, 'svg');
  svg.setAttribute('viewBox', '0 0 28 28');
  svg.setAttribute('width', '28');
  svg.setAttribute('height', '28');
  // Each shape has its hotspot at (5, 3).
  const solid = { fill: '#111', stroke: '#fff', 'stroke-width': 1.6 };
  const beam = 'M1.5-6.5Q5-6.5 5-4V10Q5 12.5 1.5 12.5M8.5-6.5Q5-6.5 5-4M5 10Q5 12.5 8.5 12.5';
  const shapes = {
    arrow: [{ d: 'M5 3l0 19 5-4.6 3.3 7.4 3.2-1.4-3.3-7.3 6.8-.4z', ...solid }],
    hand: [{ d: 'M3 5a2 2 0 0 1 4 0v6.2a1.9 1.9 0 0 1 3.5.7 1.9 1.9 0 0 1 3.4.8 1.8 1.8 0 0 1 3.1 1.3v4.6a6.4 6.4 0 0 1-6.4 6.4h-1.8a6.4 6.4 0 0 1-5.3-2.8l-4.6-6.9a1.75 1.75 0 0 1 2.7-2.2l1.4 1.5z', ...solid }],
    text: [
      { d: beam, fill: 'none', stroke: '#fff', 'stroke-width': 4 },
      { d: beam, fill: 'none', stroke: '#111', 'stroke-width': 1.6 },
    ],
  };
  for (const [name, paths] of Object.entries(shapes)) {
    const g = document.createElementNS(NS, 'g');
    g.setAttribute('class', name);
    for (const attrs of paths) {
      const p = document.createElementNS(NS, 'path');
      for (const [k, v] of Object.entries({ 'stroke-linejoin': 'round', 'stroke-linecap': 'round', ...attrs })) p.setAttribute(k, v);
      g.appendChild(p);
    }
    svg.appendChild(g);
  }
  cur.dataset.shape = 'arrow';
  const shapeOver = (el) => {
    if (!(el instanceof Element)) return 'arrow';
    // After url() images, the last item of the value is a keyword.
    const keyword = getComputedStyle(el).cursor.split(',').pop().trim();
    return { pointer: 'hand', text: 'text' }[keyword] || 'arrow';
  };
  if (!touch) cur.appendChild(svg);

  const ring = document.createElement('div');
  ring.id = '__ring';

  const hud = document.createElement('div');
  hud.id = '__hud';
  hud.dataset.pos = window.__demoHudPosition;

  // The overlay is in a closed shadow tree, so the CSS, the scripts, and the locators of the page
  // do not find it. The inline style keeps page CSS from hiding the host.
  const host = document.createElement('div');
  host.id = '__overlay';
  host.style.cssText = 'all: initial !important; display: contents !important';
  const root = host.attachShadow({ mode: 'closed' });
  window.__demoOverlay = root;
  // A modal dialog and a popover paint above every z-index, in the order they opened. The layer is
  // a popover too, and raise() opens it again to put it on top.
  const layer = document.createElement('div');
  layer.id = '__layer';
  layer.popover = 'manual';
  layer.append(cur, ring, hud);
  root.append(css, layer);
  const raise = () => {
    if (!layer.isConnected) return;
    if (layer.matches(':popover-open')) layer.hidePopover();
    layer.showPopover();
  };
  // Without this, a raise would play the ring of the last click again.
  ring.addEventListener('animationend', () => ring.classList.remove('go'));

  let curX = null, curY = null;
  // The element under a still cursor changes when a dialog opens or closes.
  const settle = () => {
    raise();
    if (curX === null) return;
    let el = null;
    for (let tree = document; tree; tree = el && el.shadowRoot) {
      const hit = tree.elementFromPoint(curX, curY);
      if (!hit || hit === el) break;
      el = hit;
    }
    cur.dataset.shape = shapeOver(el);
  };
  window.addEventListener('toggle', settle, true);
  // A toggle event does not leave a shadow tree, so the inputs that can open a dialog settle too.
  for (const type of ['click', 'keydown']) window.addEventListener(type, () => setTimeout(settle), true);
  const place = (x, y) => {
    curX = x; curY = y;
    cur.style.transform = touch ? 'translate(' + x + 'px,' + y + 'px)' : 'translate(' + (x - 5) + 'px,' + (y - 3) + 'px)';
  };
  window.addEventListener('pagehide', () => {
    if (curX !== null) {
      try { sessionStorage.setItem('__cur', curX + ',' + curY); } catch (e) {}
    }
  });

  let hudTimer = null;
  window.__demoShowKey = (label) => {
    raise();
    hud.textContent = label;
    hud.classList.add('show');
    if (hudTimer) clearTimeout(hudTimer);
    hudTimer = setTimeout(() => { hud.classList.remove('show'); }, 900);
  };

  window.__demoSetCursor = place;

  const applyTheme = (t) => {
    if (!document.documentElement || !t) return;
    if (t.background) document.documentElement.style.setProperty('--reel-bg', t.background);
    if (t.text) document.documentElement.style.setProperty('--reel-fg', t.text);
    if (t.accent) document.documentElement.style.setProperty('--reel-accent', t.accent);
  };
  window.__demoApplyTheme = applyTheme;

  const mount = () => {
    if (!document.documentElement) return;
    if (!pageCSS.isConnected) {
      applyTheme(window.__demoTheme);
      document.documentElement.appendChild(pageCSS);
    }
    if (!host.isConnected) {
      document.documentElement.appendChild(host);
      raise();
    }
  };

  const applyHide = () => {
    const sels = window.__demoHideSelectors;
    if (!sels || sels.length === 0) return;
    for (const sel of sels) {
      try {
        document.querySelectorAll(sel).forEach((el) => el.setAttribute('data-demo-hide', ''));
      } catch (e) {}
    }
  };
  window.__demoApplyHide = applyHide;

  mount();
  applyHide();
  try {
    const p = (sessionStorage.getItem('__cur') || '').split(',');
    if (p.length === 2 && !Number.isNaN(+p[0]) && !Number.isNaN(+p[1])) place(+p[0], +p[1]);
  } catch (e) {}

  const pulse = (x, y) => {
    ring.style.left = x + 'px';
    ring.style.top = y + 'px';
    ring.classList.remove('go');
    void ring.offsetWidth;
    ring.classList.add('go');
  };
  if (touch) {
    // A finger shows only while it is down: a dot that follows it, and a ring where it lands.
    const at = (e) => e.touches[0] || e.changedTouches[0];
    window.addEventListener('touchstart', (e) => {
      const t = at(e);
      raise();
      place(t.clientX, t.clientY);
      cur.classList.add('down');
      pulse(t.clientX, t.clientY);
    }, { capture: true, passive: true });
    window.addEventListener('touchmove', (e) => { const t = at(e); place(t.clientX, t.clientY); }, { capture: true, passive: true });
    const up = () => cur.classList.remove('down');
    window.addEventListener('touchend', up, true);
    window.addEventListener('touchcancel', up, true);
  } else {
    window.addEventListener('mousemove', (e) => {
      raise();
      place(e.clientX, e.clientY);
      cur.dataset.shape = shapeOver(e.composedPath()[0]);
    }, true);
    window.addEventListener('mousedown', (e) => {
      pulse(e.clientX, e.clientY);
      svg.animate([{ transform: 'scale(1)' }, { transform: 'scale(.86)' }, { transform: 'scale(1)' }], 200);
    }, true);
  }

  new MutationObserver(() => { mount(); applyHide(); }).observe(document, { childList: true, subtree: true });
  document.addEventListener('DOMContentLoaded', () => { mount(); applyHide(); });
})();

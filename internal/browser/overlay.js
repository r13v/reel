(() => {
  if (window.__demoCursor) return;
  window.__demoCursor = true;

  const css = document.createElement('style');
  css.textContent = `
    [data-demo-hide] { display: none !important; }
    #__cur {
      position: fixed; left: 0; top: 0; z-index: 2147483647; pointer-events: none;
      width: 28px; height: 28px; transform: translate(-100px,-100px);
      will-change: transform; filter: drop-shadow(0 1px 2px rgba(0,0,0,.38));
    }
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
    html { scrollbar-width: none; }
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
  const arrow = document.createElementNS(NS, 'path');
  arrow.setAttribute('d', 'M5 3l0 19 5-4.6 3.3 7.4 3.2-1.4-3.3-7.3 6.8-.4z');
  arrow.setAttribute('fill', '#111');
  arrow.setAttribute('stroke', '#fff');
  arrow.setAttribute('stroke-width', '1.6');
  arrow.setAttribute('stroke-linejoin', 'round');
  svg.appendChild(arrow);
  if (!touch) cur.appendChild(svg);

  const ring = document.createElement('div');
  ring.id = '__ring';

  const hud = document.createElement('div');
  hud.id = '__hud';
  hud.dataset.pos = window.__demoHudPosition;

  let curX = null, curY = null;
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
    if (!css.isConnected) {
      applyTheme(window.__demoTheme);
      document.documentElement.appendChild(css);
    }
    if (!cur.isConnected) document.documentElement.appendChild(cur);
    if (!ring.isConnected) document.documentElement.appendChild(ring);
    if (!hud.isConnected) document.documentElement.appendChild(hud);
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
      place(t.clientX, t.clientY);
      cur.classList.add('down');
      pulse(t.clientX, t.clientY);
    }, { capture: true, passive: true });
    window.addEventListener('touchmove', (e) => { const t = at(e); place(t.clientX, t.clientY); }, { capture: true, passive: true });
    const up = () => cur.classList.remove('down');
    window.addEventListener('touchend', up, true);
    window.addEventListener('touchcancel', up, true);
  } else {
    window.addEventListener('mousemove', (e) => place(e.clientX, e.clientY), true);
    window.addEventListener('mousedown', (e) => pulse(e.clientX, e.clientY), true);
  }

  new MutationObserver(() => { mount(); applyHide(); }).observe(document, { childList: true, subtree: true });
  document.addEventListener('DOMContentLoaded', () => { mount(); applyHide(); });
})();

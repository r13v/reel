// The page clock of reel. reel installs it before page scripts run, with
// window.__reelClockOffset set: the page time is the real time plus that offset, in ms.
// It replaces Date, setTimeout, setInterval, clearTimeout, clearInterval, and
// performance.now. window.__reelClock.sync(offset) moves the clock to a new offset and runs,
// in time order, each timer that comes due on the way.
(() => {
  if (window.__reelClock) return;
  const NativeDate = Date;
  const nativeSetTimeout = window.setTimeout.bind(window);
  const nativeClearTimeout = window.clearTimeout.bind(window);
  const nativePerfNow = performance.now.bind(performance);
  const loadOffset = window.__reelClockOffset;
  // A timer that reschedules itself with no delay would run forever in one sync: time does not
  // move between its runs.
  const maxRunsAtOneTime = 10000;

  let offset = loadOffset;
  let pinned = null; // the page time while sync runs a timer
  const now = () => (pinned !== null ? pinned : NativeDate.now() + offset);

  const timers = new Map();
  let nextId = 1;
  let handle = null;

  // due returns the first timer due at limit, of the timers with an id below maxId.
  const due = (limit, maxId = Infinity) => {
    let first = null;
    for (const t of timers.values()) {
      if (t.at <= limit && t.id < maxId && (first === null || t.at < first.at || (t.at === first.at && t.id < first.id))) first = t;
    }
    return first;
  };

  // fire runs timer t. An error of the callback is thrown later, as an uncaught error of a
  // native timer, so the other timers still run.
  const fire = (t) => {
    if (t.interval === null) timers.delete(t.id);
    else t.at += t.interval;
    try {
      if (typeof t.fn === 'function') t.fn.apply(window, t.args);
      else (0, eval)(String(t.fn));
    } catch (e) {
      nativeSetTimeout(() => { throw e; });
    }
  };

  const arm = () => {
    if (handle !== null) nativeClearTimeout(handle);
    handle = null;
    let first = null;
    for (const t of timers.values()) if (first === null || t.at < first.at) first = t;
    if (first === null) return;
    handle = nativeSetTimeout(tick, Math.max(0, first.at - now()));
  };

  function tick() {
    handle = null;
    const limit = now();
    // A timer that a callback adds runs in a later tick, as in a browser.
    const maxId = nextId;
    for (let t = due(limit, maxId); t !== null; t = due(limit, maxId)) fire(t);
    arm();
  }

  const add = (fn, delay, args, repeat) => {
    // As in a browser, a delay that is not a number counts as 0, and a delay above 2^31-1 as 1.
    let ms = Math.max(0, Number(delay) || 0);
    if (ms > 2147483647) ms = 1;
    const id = nextId++;
    timers.set(id, { id, fn, args, at: now() + ms, interval: repeat ? Math.max(1, ms) : null });
    arm();
    return id;
  };
  const clear = (id) => {
    if (timers.delete(id)) arm();
  };

  window.setTimeout = (fn, delay, ...args) => add(fn, delay, args, false);
  window.setInterval = (fn, delay, ...args) => add(fn, delay, args, true);
  window.clearTimeout = clear;
  window.clearInterval = clear;

  function ReelDate(...args) {
    if (!new.target) return new NativeDate(now()).toString();
    return args.length === 0 ? new NativeDate(now()) : new NativeDate(...args);
  }
  ReelDate.prototype = NativeDate.prototype;
  ReelDate.now = now;
  ReelDate.parse = NativeDate.parse;
  ReelDate.UTC = NativeDate.UTC;
  window.Date = ReelDate;

  performance.now = () => nativePerfNow() + (now() - NativeDate.now() - loadOffset);

  window.__reelClock = {
    sync(newOffset) {
      const target = NativeDate.now() + newOffset;
      let runsAtOneTime = 0;
      try {
        for (let t = due(target); t !== null; t = due(target)) {
          runsAtOneTime = t.at === pinned ? runsAtOneTime + 1 : 1;
          if (runsAtOneTime > maxRunsAtOneTime) {
            throw new Error('clock ran ' + maxRunsAtOneTime + ' timers at one time; a timer reschedules itself with no delay');
          }
          pinned = t.at;
          fire(t);
        }
      } finally {
        pinned = null;
        offset = newOffset;
        arm();
      }
    },
  };
})();

package magicink

import "encoding/json"

// PersistRule tells a model how a widget keeps what the user did in it.
const PersistRule = `- Fill the width you get, from 240px up: no fixed outer width, outer card, border or shadow.
- The widget may stay on the user's desktop. Keep what they tick, type, choose or start in localStorage, and restore it on load.`

// storageScript gives a widget a localStorage, which a sandboxed page has none
// of. It starts with state and reports each change, and the widget's height, to
// the page around the widget.
func storageScript(state string) string {
	var kept map[string]string
	if json.Unmarshal([]byte(state), &kept) != nil || kept == nil {
		kept = map[string]string{}
	}
	initial, _ := json.Marshal(kept) // escapes <, so no value ends the script
	return `<script>
(() => {
  const storage = (entries, changed) => {
    const m = new Map(entries);
    const api = {
      getItem: k => m.has(String(k)) ? m.get(String(k)) : null,
      setItem: (k, v) => { m.set(String(k), String(v)); changed(m); },
      removeItem: k => { m.delete(String(k)); changed(m); },
      clear: () => { m.clear(); changed(m); },
      key: i => [...m.keys()][i] ?? null,
      get length() { return m.size; },
    };
    return new Proxy(api, {
      get: (t, k) => k in t || typeof k === 'symbol' ? t[k] : m.get(k),
      set: (t, k, v) => { t.setItem(k, v); return true; },
      deleteProperty: (t, k) => { t.removeItem(k); return true; },
      has: (t, k) => m.has(k) || k in t,
      ownKeys: () => [...m.keys()],
      getOwnPropertyDescriptor: (t, k) => m.has(k) ? { value: m.get(k), writable: true, enumerable: true, configurable: true } : undefined,
    });
  };
  const report = msg => parent.postMessage(msg, '*');
  const local = storage(Object.entries(` + string(initial) + `), m => report({ kotoState: JSON.stringify(Object.fromEntries(m)) }));
  Object.defineProperty(window, 'localStorage', { value: local });
  Object.defineProperty(window, 'sessionStorage', { value: storage([], () => {}) });
  addEventListener('load', () => {
    const height = () => report({ kotoHeight: Math.ceil(document.body.getBoundingClientRect().height) });
    height();
    new ResizeObserver(height).observe(document.body);
  });
})();
</script>`
}

// PageState is the JavaScript that returns what reportScript gathered, as
// {state, height}. state is "" until the widget changes it.
const PageState = `return window.kotoWidget || null`

// reportScript gathers what the widget reports and changes the page's title
// after each report, the one change of a page that a WebView tells about.
const reportScript = `<script>
(() => {
  const frame = document.querySelector('iframe');
  const widget = window.kotoWidget = { state: '', height: 0 };
  let reports = 0, timer = 0;
  addEventListener('message', e => {
    if (e.source !== frame.contentWindow || !e.data) return;
    if (typeof e.data.kotoState === 'string' && e.data.kotoState.length <= 1 << 20) widget.state = e.data.kotoState;
    else if (typeof e.data.kotoHeight === 'number') widget.height = e.data.kotoHeight;
    else return;
    if (reports === 0) { document.title = 'report ' + (++reports); return; }
    timer = timer || setTimeout(() => { timer = 0; document.title = 'report ' + (++reports); }, 200);
  });
})();
</script>`

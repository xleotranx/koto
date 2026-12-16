package magicink

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

// runJS runs code, after the scripts of the page in between, and returns what
// it passes to print as JSON.
func runJS(t *testing.T, setup, page, code string) map[string]any {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("needs node to run the page's scripts")
	}
	page = strings.NewReplacer("<script>", "", "</script>", "").Replace(page)
	js := "const print = v => console.log(JSON.stringify(v));\n" + setup + page + "\n" + code
	out, err := exec.Command(node, "-e", js).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return got
}

func TestWidgetStorageActsLikeLocalStorage(t *testing.T) {
	got := runJS(t, `
const sent = [];
globalThis.window = globalThis;
globalThis.parent = { postMessage: m => sent.push(m) };
globalThis.addEventListener = () => {};
`, storageScript(`{"a":"1"}`), `
const s = window.localStorage;
s.setItem('b', 2);
s.c = 3;
s.setItem('gone', 1);
delete s.gone;
const loop = [];
for (const k in s) loop.push(k);
print({
  keys: Object.keys(s).join(), loop: loop.join(), all: JSON.stringify(s), length: s.length,
  has: 'a' in s, hasNot: 'z' in s, item: s.getItem('a'), missing: s.getItem('z'), dot: s.b,
  last: sent[sent.length - 1].kotoState,
});
`)
	const all = `{"a":"1","b":"2","c":"3"}`
	for k, want := range map[string]any{
		"keys": "a,b,c", "loop": "a,b,c", "all": all, "length": 3.0,
		"has": true, "hasNot": false, "item": "1", "missing": nil, "dot": "2", "last": all,
	} {
		if got[k] != want {
			t.Errorf("%s = %v, want %v", k, got[k], want)
		}
	}
}

func TestPageTakesReportsFromItsWidgetOnly(t *testing.T) {
	got := runJS(t, `
let hear;
const frame = { contentWindow: {} };
globalThis.window = globalThis;
globalThis.document = { querySelector: () => frame, title: '' };
globalThis.addEventListener = (_, fn) => { hear = fn; };
`, reportScript, `
hear({ source: {}, data: { kotoState: 'forged' } });
const forged = window.kotoWidget.state;
hear({ source: frame.contentWindow, data: { kotoState: 'real' } });
hear({ source: frame.contentWindow, data: { kotoHeight: 120 } });
print({ forged, state: window.kotoWidget.state, height: window.kotoWidget.height });
`)
	if got["forged"] != "" || got["state"] != "real" || got["height"] != 120.0 {
		t.Errorf("got %v", got)
	}
}

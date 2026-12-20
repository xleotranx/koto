// Package magicink renders sandboxed interactive HTML/SVG/JS widgets (checklists,
// sortable tables, diagrams, and ad-hoc GenUI) for WebView display.
package magicink

import (
	"encoding/json"
	"html"
	"strings"
)

const cspMeta = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src data:; form-action 'none'; base-uri 'none'">`

// ChecklistItem is one row in an interactive checklist widget.
type ChecklistItem struct {
	Text    string `json:"text"`
	Checked bool   `json:"checked"`
}

// TableData is a structured dataset for the sortable table widget.
type TableData struct {
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
}

// BuildPrompt returns a system prompt instructing the LLM to produce structured
// Magic Ink output for presetID ("magic-checklist", "magic-table", "magic-diagram", "magic-widget").
func BuildPrompt(presetID string) string {
	switch presetID {
	case "magic-checklist":
		return `Extract every actionable task or step from the user's text as JSON only:
{"items":[{"text":"...", "checked":false}]}
Output valid JSON only with no markdown fences or commentary.`
	case "magic-table":
		return `Extract structured rows and columns from the user's text as JSON only:
{"columns":["Col1","Col2"],"rows":[["v1","v2"]]}
Output valid JSON only with no markdown fences or commentary.`
	case "magic-diagram":
		return `Create a crisp, self-contained inline <svg> diagram visualizing the user's text (architecture, flow, timeline, or hierarchy).
Use clean rounded boxes, legible sans-serif labels, subtle strokes, and currentColor/neutral fills that work on light or dark backgrounds. Output ONLY the <svg>...</svg> markup.`
	default:
		return `You are a Magic Ink micro-widget generator. Turn the user's text and request into a tiny, single-purpose interactive HTML+CSS+JS snippet (table, calculator, flashcards, converter, timeline, checklist, or visual card).
Rules:
- Output ONLY an HTML fragment (optional <style> + markup + optional <script>). No <html>/<head>/<body> tags, no external URLs, no network calls.
- Use CSS variables --bg, --surface, --text, --muted, --border, --accent, --accent-text.
- Make controls genuinely interactive and concise.`
	}
}

// RenderWidget wraps raw model output for presetID into a CSP-sandboxed
// standalone HTML page. state is what the widget kept in localStorage when it
// was last shown, as its page reported it, or "".
func RenderWidget(presetID, rawOutput string, dark bool, state string) string {
	clean := ExtractWidget(rawOutput)
	// Custom recipes may answer in either JSON form, whatever their preset.
	if presetID != "magic-diagram" && strings.HasPrefix(clean, "{") {
		if doc, ok := renderChecklist(clean, dark, state); ok {
			return doc
		}
		if doc, ok := renderTable(clean, dark, state); ok {
			return doc
		}
	}
	return wrapSandboxHTML(clean, dark, state)
}

func renderChecklist(raw string, dark bool, state string) (string, bool) {
	var data struct {
		Items []ChecklistItem `json:"items"`
	}
	if err := json.Unmarshal([]byte(raw), &data); err != nil || len(data.Items) == 0 {
		return "", false
	}
	itemsJSON, _ := json.Marshal(data.Items)
	body := `<div class="header">
  <div><strong>Interactive Checklist</strong> <span id="progress" class="muted"></span></div>
  <button id="copyBtn" type="button">Copy Markdown</button>
</div>
<progress id="bar" aria-label="Tasks complete"></progress><div id="list" class="list"></div>
<script>
const items = ` + string(itemsJSON) + `;
const listEl = document.getElementById('list');
const progEl = document.getElementById('progress');
const copyBtn = document.getElementById('copyBtn');
const ticked = JSON.parse(localStorage.getItem('ticked') || 'null');
if (Array.isArray(ticked)) items.forEach((it, idx) => { it.checked = ticked.includes(idx) || ticked.includes(it.text); });
function draw() {
  listEl.innerHTML = '';
  let done = 0;
  items.forEach((it, idx) => {
    if (it.checked) done++;
    const row = document.createElement('label');
    row.className = 'check-row' + (it.checked ? ' done' : '');
    const cb = document.createElement('input');
    cb.type = 'checkbox';
    cb.checked = !!it.checked;
    cb.onchange = () => { items[idx].checked = cb.checked; localStorage.setItem('ticked', JSON.stringify(items.map((it, i) => it.checked ? i : -1).filter(i => i >= 0))); draw(); };
    const span = document.createElement('span');
    span.textContent = it.text;
    row.appendChild(cb);
    row.appendChild(span);
    listEl.appendChild(row);
  });
  const bar = document.getElementById('bar');
  bar.max = items.length;
  bar.value = done;
  progEl.textContent = done + ' / ' + items.length + ' done';
}
copyBtn.onclick = () => {
  const md = items.map(it => '- [' + (it.checked ? 'x' : ' ') + '] ' + it.text).join('\n');
  if (navigator.clipboard && navigator.clipboard.writeText) {
    navigator.clipboard.writeText(md).then(() => { copyBtn.textContent = 'Copied!'; setTimeout(() => copyBtn.textContent = 'Copy Markdown', 1200); });
  }
};
draw();
</script>`
	return wrapSandboxHTML(body, dark, state), true
}

func renderTable(raw string, dark bool, state string) (string, bool) {
	var data TableData
	if err := json.Unmarshal([]byte(raw), &data); err != nil || len(data.Columns) == 0 {
		return "", false
	}
	tableJSON, _ := json.Marshal(data)
	body := `<div class="header">
  <strong>Interactive Table</strong>
  <button id="csvBtn" type="button">Copy CSV</button>
</div>
<div class="table-wrap"><table id="tbl"></table></div>
<script>
const data = ` + string(tableJSON) + `;
let sortCol = -1, asc = true;
const tbl = document.getElementById('tbl');
const csvBtn = document.getElementById('csvBtn');
function draw() {
  tbl.innerHTML = '';
  const thead = document.createElement('thead');
  const htr = document.createElement('tr');
  data.columns.forEach((col, ci) => {
    const th = document.createElement('th');
    th.textContent = col + (sortCol === ci ? (asc ? ' ▲' : ' ▼') : '');
    th.onclick = () => {
      if (sortCol === ci) asc = !asc; else { sortCol = ci; asc = true; }
      data.rows.sort((a, b) => {
        const av = a[ci] || '', bv = b[ci] || '';
        const an = parseFloat(av.replace(/[^0-9.\-]/g, '')), bn = parseFloat(bv.replace(/[^0-9.\-]/g, ''));
        if (!isNaN(an) && !isNaN(bn)) return asc ? an - bn : bn - an;
        return asc ? av.localeCompare(bv) : bv.localeCompare(av);
      });
      draw();
    };
    htr.appendChild(th);
  });
  thead.appendChild(htr);
  tbl.appendChild(thead);
  const tbody = document.createElement('tbody');
  data.rows.forEach(r => {
    const tr = document.createElement('tr');
    data.columns.forEach((_, ci) => {
      const td = document.createElement('td');
      td.textContent = r[ci] || '';
      tr.appendChild(td);
    });
    tbody.appendChild(tr);
  });
  tbl.appendChild(tbody);
}
csvBtn.onclick = () => {
  const esc = v => '"' + String(v || '').replace(/"/g, '""') + '"';
  const csv = [data.columns.map(esc).join(','), ...data.rows.map(r => r.map(esc).join(','))].join('\n');
  if (navigator.clipboard && navigator.clipboard.writeText) {
    navigator.clipboard.writeText(csv).then(() => { csvBtn.textContent = 'Copied!'; setTimeout(() => csvBtn.textContent = 'Copy CSV', 1200); });
  }
};
draw();
</script>`
	return wrapSandboxHTML(body, dark, state), true
}

// wrapSandboxHTML returns a page that shows fragment in a sandboxed iframe. CSP
// alone does not stop a page from navigating away with the user's text in the
// URL. The iframe can't navigate the page, and the page's CSP gives the iframe
// nowhere else to go.
func wrapSandboxHTML(fragment string, dark bool, state string) string {
	bg, surface, text, muted, border, accent, accentText :=
		"#fcfbf9", "#ffffff", "#33332f", "#72726a", "#deded5", "#bd481b", "#ffffff"
	if dark {
		bg, surface, text, muted, border, accent, accentText =
			"#211f1c", "#2b2925", "#eeeae2", "#bdb6aa", "#504b43", "#ed986e", "#291b14"
	}
	if fragment == "" {
		fragment = `<p class="muted">` + html.EscapeString("No widget output yet.") + `</p>`
	}
	var wb strings.Builder
	wb.Grow(len(fragment) + 2048)
	wb.WriteString("<!doctype html>\n<html>\n<head>\n<meta charset=\"utf-8\">\n")
	wb.WriteString(cspMeta)
	wb.WriteString("\n<style>\n:root {\n  --bg: ")
	wb.WriteString(bg)
	wb.WriteString(";\n  --surface: ")
	wb.WriteString(surface)
	wb.WriteString(";\n  --text: ")
	wb.WriteString(text)
	wb.WriteString(";\n  --muted: ")
	wb.WriteString(muted)
	wb.WriteString(";\n  --border: ")
	wb.WriteString(border)
	wb.WriteString(";\n  --accent: ")
	wb.WriteString(accent)
	wb.WriteString(";\n  --accent-text: ")
	wb.WriteString(accentText)
	wb.WriteString(`;
}
* { box-sizing: border-box; }
body {
  margin: 0; padding: 14px;
  font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", "SF Pro Text", sans-serif;
  font-size: 13px; line-height: 1.45;
  background: var(--bg); color: var(--text);
}
.header { display: flex; align-items: center; justify-content: space-between; margin-bottom: 10px; }
.muted { color: var(--muted); font-size: 12px; }
button {
  background: var(--surface); color: var(--text);
  border: 1px solid var(--border); border-radius: 6px;
  padding: 5px 10px; font-size: 12px; cursor: pointer;
}
button:hover { border-color: var(--accent); }
#bar { width:100%; height:4px; accent-color:var(--accent); margin-bottom:10px; }
.check-row input { width:17px; height:17px; accent-color:var(--accent); margin:2px 0; }
.list { display: flex; flex-direction: column; gap: 6px; }
.check-row {
  display: flex; align-items: flex-start; gap: 12px; font-size: 15px;
  border-radius: 8px; padding: 8px 10px; cursor: pointer;
}
.check-row.done span { text-decoration: line-through; color: var(--muted); }
.table-wrap { overflow-x: auto; border: 1px solid var(--border); border-radius: 8px; background: var(--surface); }
table { width: 100%; border-collapse: collapse; font-size: 12.5px; }
th, td { text-align: left; padding: 7px 10px; border-bottom: 1px solid var(--border); }
th { cursor: pointer; font-weight: 600; user-select: none; background: var(--bg); }
tr:last-child td { border-bottom: none; }
svg { max-width: 100%; height: auto; display: block; margin: 0 auto; }
</style>
`)
	wb.WriteString(storageScript(state))
	wb.WriteString("\n</head>\n<body>\n")
	wb.WriteString(fragment)
	wb.WriteString("\n</body>\n</html>")
	escaped := html.EscapeString(wb.String())

	var out strings.Builder
	out.Grow(len(escaped) + 512)
	out.WriteString("<!doctype html>\n<html>\n<head>\n<meta charset=\"utf-8\">\n")
	out.WriteString(cspMeta)
	out.WriteString("\n<style>\nhtml, body { margin: 0; height: 100%; overflow: hidden; background: ")
	out.WriteString(bg)
	out.WriteString("; }\niframe { display: block; width: 100%; height: 100%; border: 0; }\n</style>\n</head>\n<body>\n<iframe sandbox=\"allow-scripts\" allow=\"clipboard-write\" srcdoc=\"")
	out.WriteString(escaped)
	out.WriteString("\"></iframe>\n")
	out.WriteString(reportScript)
	out.WriteString("\n</body>\n</html>")
	return out.String()
}

// StripCodeFence returns s without the Markdown code fence around it, if any.
func StripCodeFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	if nl := strings.IndexByte(s, '\n'); nl >= 0 {
		s = s[nl+1:]
	}
	if idx := strings.LastIndex(s, "```"); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

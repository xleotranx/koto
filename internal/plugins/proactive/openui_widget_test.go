package proactive

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"koto/internal/contract/proactive"
	"koto/internal/store"
	"koto/internal/widgetdata"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/xleotranx/hako/miniapp"
	"github.com/xleotranx/hako/openui"
)

const testOpenUIProgram = `root = App("Tasks", [count, list])
$tasks = [{id: 1, title: "Buy milk", done: false}]
count = Text(@Count($tasks) + " items")
list = Column(@Each($tasks, "task", Text(task.title)))`

const testOpenUIPatch = `root = App("Tasks Plus", [count, list])`

func newOpenUIDeskRig(t *testing.T) (*rig, *[]*fakeDeskWindow) {
	t.Helper()
	r := newRig(t)
	r.host.Data = t.TempDir()
	wins := &[]*fakeDeskWindow{}
	r.openDesk = func(_ string, b proactive.DesktopBounds, view func(*ui.Context)) (proactive.DesktopWindow, error) {
		w := &fakeDeskWindow{bounds: b, view: view}
		*wins = append(*wins, w)
		return w, nil
	}
	r.answer.Store(testOpenUIProgram)
	return r, wins
}

func TestDetectOpenUIListStatePrefersEditedOrObjectList(t *testing.T) {
	source := `root = App("Mix", [labels, tasks])
$labels = ["bug", "idea"]
$tasks = [{id: 1, title: "Buy milk", done: false}]
labels = @Each($labels, "label", Text(label))
tasks = @Each($tasks, "task", Row([Text(task.title), Button("Done", @Set($tasks, @Update($tasks, task.id, {done: true}))), Button("Delete", @Set($tasks, @Remove($tasks, task.id)))]))`
	name, items, ok := detectOpenUIListState(source, map[string]any{
		"$labels": []any{"bug", "idea"},
		"$tasks":  []any{map[string]any{"id": float64(1), "title": "Buy milk", "done": false}},
	})
	if !ok || name != "tasks" || len(items) != 1 {
		t.Fatalf("edited list = %q, %v, %v; want tasks", name, items, ok)
	}
	static := `root = App("Mix", [labels, tasks])
$labels = ["bug", "idea"]
$tasks = [{id: 1, title: "Buy milk", done: false}]
labels = @Each($labels, "label", Text(label))
tasks = @Each($tasks, "task", Text(task.title))`
	name, _, ok = detectOpenUIListState(static, nil)
	if !ok || name != "tasks" {
		t.Fatalf("object default list = %q, %v; want tasks", name, ok)
	}
	name, items, ok = detectOpenUIListState(static, map[string]any{"$labels": []any{"bug"}, "$tasks": []any{}})
	if !ok || name != "tasks" || len(items) != 0 {
		t.Fatalf("empty edited list = %q, %v, %v; want empty tasks", name, items, ok)
	}
}

func TestOpenUIWorkbenchPinRestoreAndRefine(t *testing.T) {
	r, wins := newOpenUIDeskRig(t)
	r.inputText = "buy milk"
	r.runWorkbenchAction(r.action(t, "magic-widget"))
	r.h.Flush()

	if r.wbFormat != "openui" || r.wbApp == nil || r.wbApp.Empty() {
		t.Fatalf("expected non-empty openui app, format=%q err=%q out=%q", r.wbFormat, r.outputErr, r.outputText)
	}
	if r.wbWebView != nil || r.wbWebViewHTML != "" {
		t.Fatal("openui widget should not create a WebView")
	}
	if r.activeTitle != "Tasks" {
		t.Fatalf("activeTitle = %q, want Tasks", r.activeTitle)
	}

	// Renders natively in the panel via ui.NewTester.
	tt := ui.NewTester(func(c *ui.Context) { r.workbenchView(c) }, 500, 600)
	tt.Frame()
	if !tt.HasText("Buy milk") {
		t.Fatal("native OpenUI content not rendered in workbench")
	}
	if err := tt.Click("Pin to Desktop"); err != nil {
		t.Fatalf("Pin to Desktop: %v", err)
	}
	r.h.Flush()

	if len(*wins) != 1 || len(r.desk) != 1 || r.desk[0].Format != "openui" || r.desk[0].app == nil {
		t.Fatalf("expected 1 native openui desktop widget, got %d wins / %d desk", len(*wins), len(r.desk))
	}
	if (*wins)[0].web != nil {
		t.Fatal("desktop openui widget should not touch WebView")
	}

	// Refine via openui.Merge patch while preserving state.
	d := r.desk[0]
	r.refineDeskWidget(d)
	if r.wbFormat != "openui" || r.deskTarget != d.ID {
		t.Fatalf("refineDeskWidget format=%q target=%q", r.wbFormat, r.deskTarget)
	}
	r.answer.Store(testOpenUIPatch)
	r.runWorkbenchFollowup("rename title to Tasks Plus")
	r.h.Flush()
	if r.activeTitle != "Tasks Plus" || !strings.Contains(r.wbWidget, "Tasks Plus") || !strings.Contains(r.wbWidget, "$tasks") {
		t.Fatalf("patch failed: title=%q widget=%q", r.activeTitle, r.wbWidget)
	}
	r.clickPanel(t, "Update on Desktop")
	if d.Title != "Tasks Plus" {
		t.Fatalf("desktop title = %q, want Tasks Plus", d.Title)
	}

	// Persist across close/restore.
	r.closeDesktop()
	r.restoreDesktop()
	if len(*wins) != 2 || len(r.desk) != 1 || r.desk[0].Format != "openui" || r.desk[0].app == nil {
		t.Fatalf("restore failed: wins=%d desk=%+v", len(*wins), r.desk)
	}

	// History recall recognizes OpenUI source.
	r.showTab(tabHistory)
	r.setSource("other")
	htt := ui.NewTester(func(c *ui.Context) { r.workbenchView(c) }, 500, 600)
	htt.Frame()
	if err := htt.Click("Open"); err != nil {
		t.Fatalf("history Open: %v", err)
	}
	if r.wbFormat != "openui" || r.wbApp == nil || r.wbApp.Empty() {
		t.Fatalf("history recall did not restore OpenUI app: format=%q", r.wbFormat)
	}
}

func TestClosingDesktopFlushesPendingWidgetState(t *testing.T) {
	r, wins := newOpenUIDeskRig(t)
	w := store.Widget{
		ID: "counter", Format: "openui",
		Source: `root = App("Counter", [Button("Increment", @Set($n, $n + 1)), Text("Count " + $n)])
$n = 0`,
		Bounds: proactive.DesktopBounds{W: 340, H: 250},
	}
	if err := r.openDeskWidget(w, false); err != nil {
		t.Fatal(err)
	}
	d := r.desk[0]
	r.saveDeskWidget(d)
	tt := ui.NewTester((*wins)[0].view, 340, 250)
	tt.Frame()
	if err := tt.Click("Increment"); err != nil {
		t.Fatal(err)
	}
	if !d.stateDirty || d.moved || !d.host.stateTask.Running() {
		t.Fatalf("expected pending state-only save, state=%q", d.State)
	}
	r.closeDesktop()
	saved, err := r.db.ListWidgets()
	if err != nil || len(saved) != 1 || saved[0].State != `{"$n":1}` {
		t.Fatalf("saved widgets = %+v, err = %v", saved, err)
	}
	r.h.Flush()
}

func TestOpenUIFollowupUsesBindingDrafts(t *testing.T) {
	r, _ := newOpenUIDeskRig(t)
	w := store.Widget{ID: "w-ref", Title: "Tasks", Source: testOpenUIProgram, Format: "openui", Bounds: proactive.DesktopBounds{W: 340, H: 240}}
	if err := r.openDeskWidget(w, false); err != nil {
		t.Fatal(err)
	}
	r.refineDeskWidget(r.desk[0])
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "tasks.csv")
	if err := os.WriteFile(csvPath, []byte("text,done\nAlpha,false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.deskFolderDraft, r.deskFileDraft = dir, csvPath
	r.answer.Store(testOpenUIPatch)
	r.runWorkbenchFollowup("use the bound file")
	r.h.Flush()
	body, _ := r.lastBody.Load().(string)
	if !strings.Contains(body, "file.read_table") {
		t.Fatalf("follow-up prompt did not include the new bound-file tools: %s", body)
	}
}

func TestPinOpenUIWidgetClearsResetState(t *testing.T) {
	r, _ := newOpenUIDeskRig(t)
	const source = `root = App("Counter", [Button("Reset", @Reset($n)), Text("Count " + $n)])
$n = 0`
	w := store.Widget{
		ID: "counter", Title: "Counter", Format: "openui", Source: source,
		State: `{"$n":1}`, Bounds: proactive.DesktopBounds{W: 340, H: 240},
	}
	if err := r.openDeskWidget(w, false); err != nil {
		t.Fatal(err)
	}
	d := r.desk[0]
	r.refineDeskWidget(d)
	r.wbApp = miniapp.New(r.wbHost, nil)
	r.wbApp.SetProgram(source, false)
	r.wbState = d.State
	r.pinWidget(d.Title, source, d.Input, r.wbState, d.ID, nil)
	if d.State != "" {
		t.Fatalf("updated widget kept reset state: %q", d.State)
	}
	saved, err := r.db.ListWidgets()
	if err != nil || len(saved) != 1 || saved[0].State != "" {
		t.Fatalf("saved widget = %+v, %v", saved, err)
	}
}

func TestOpenUIFeedSelectionToWidget(t *testing.T) {
	r, _ := newOpenUIDeskRig(t)
	r.inputText = "buy milk"
	r.runWorkbenchAction(r.action(t, "magic-widget"))
	r.h.Flush()
	r.clickPanel(t, "Pin to Desktop")

	sel := proactive.SelectionContext{Text: "ship release", AppName: "Slack", Source: "selection"}
	items := r.buildDropdownItems(nil, "translate", "")
	found := slices.ContainsFunc(items, func(qa quickAction) bool {
		return qa.DeskWidgetID == r.desk[0].ID && qa.Label == "Add to Tasks"
	})
	if !found {
		t.Fatalf("dropdown missing Add to Tasks: %+v", items)
	}

	before := r.desk[0].Widget
	r.answer.Store(`{"var":"other","append":["wrong list"]}`)
	r.feedSelectionToWidget(r.desk[0].ID, sel)
	r.h.Flush()

	if r.desk[0].Source != before.Source || r.desk[0].State != before.State || slices.Contains(r.host.Toasts, "Added to Tasks") {
		t.Fatal("unexpected model target must leave widget unchanged")
	}
}

func TestWidgetDropdownSkipsNonListsBeforeLimit(t *testing.T) {
	r, _ := newOpenUIDeskRig(t)
	for _, id := range []string{"a", "b", "c", "list"} {
		src := `root = App("Info", [Text("Hello")])`
		if id == "list" {
			src = testOpenUIProgram
		}
		if err := r.openDeskWidget(store.Widget{ID: id, Format: "openui", Source: src}, false); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for _, q := range r.buildDropdownItems(nil, taskActionID, "") {
		if q.DeskWidgetID != "" {
			ids = append(ids, q.DeskWidgetID)
		}
	}
	if !slices.Equal(ids, []string{"list"}) {
		t.Fatalf("widget targets = %v, want only list", ids)
	}
}

func TestCanvasTaskUsesCurrentText(t *testing.T) {
	r, _ := newOpenUIDeskRig(t)
	r.setSource("Typed task")
	r.runPickerChoice(r.taskChoice())
	r.setSourceForSelection(proactive.SelectionContext{Text: "Old selection"})
	r.inputText = "Edited task"
	r.runPickerChoice(r.taskChoice())
	if len(r.desk) != 1 {
		t.Fatalf("got %d widgets, want one", len(r.desk))
	}
	state := r.desk[0].State
	if !strings.Contains(state, "Typed task") || !strings.Contains(state, "Edited task") || strings.Contains(state, "Old selection") {
		t.Fatalf("unexpected tasks: %s", state)
	}
}

func TestOfflineTasks(t *testing.T) {
	t.Setenv("OPENCODE_API_KEY", "")
	r, _ := newOpenUIDeskRig(t)
	r.apiKey = ""
	_ = r.setBaseURL.Set("https://example.com")
	for _, text := range []string{"Pay rent", "Call Sam", "Write $tasks = []"} {
		sel := proactive.SelectionContext{Text: text}
		q := r.resolveInstantAction(sel, nil)
		if q.ID != taskActionID {
			t.Fatalf("unexpected action %+v", q)
		}
		r.setSourceForSelection(sel)
		r.runQuickAction(q)
		r.h.Flush()
	}
	if len(r.desk) != 1 {
		t.Fatalf("widgets %d", len(r.desk))
	}
	d := r.desk[0]
	if d.app.Empty() || len(d.app.Problems()) != 0 {
		t.Fatalf("template: %v", d.app.Problems())
	}
	rows, err := r.db.ListWidgets()
	if err != nil || len(rows) != 1 || rows[0].Source != taskProgram || !strings.Contains(rows[0].State, `"id":3`) || !strings.Contains(rows[0].State, "Pay rent") || !strings.Contains(rows[0].State, "Write $tasks") {
		t.Fatalf("saved %+v %v", rows, err)
	}
	r.closeDesktop()
	r.restoreDesktop()
	if len(r.desk) != 1 || !strings.Contains(encodeWidgetState(r.desk[0].app.State()), "Call Sam") {
		t.Fatal("missing restored task")
	}
}

func TestWidgetHostOSToolsAndDataTools(t *testing.T) {
	r, _ := newOpenUIDeskRig(t)
	r.clipRead = func() string { return "copied from clipboard" }

	dir := t.TempDir()
	csvPath := filepath.Join(dir, "tasks.csv")
	if err := os.WriteFile(csvPath, []byte("text,done\nAlpha,false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "readme.md"), []byte("# Hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	w := store.Widget{
		ID:       "w-data",
		Title:    "Data",
		Source:   testOpenUIProgram,
		Format:   "openui",
		Folder:   dir,
		DataFile: csvPath,
		Watch:    false,
		Bounds:   proactive.DesktopBounds{X: 10, Y: 10, W: 340, H: 240},
	}
	if err := r.openDeskWidget(w, false); err != nil {
		t.Fatalf("openDeskWidget: %v", err)
	}
	d := r.desk[0]
	h := d.host

	// calendar.add
	h.Fetch(openui.Fetch{ID: 1, Tool: "calendar.add", Mutation: true, Args: map[string]any{
		"title": "Sync", "start_iso": "2026-12-21 10:00:00", "end_iso": "2026-12-21 11:00:00",
	}})
	r.h.Flush()
	if !r.bridge.calendarHit {
		t.Error("calendar.add did not invoke bridge")
	}

	// file.open
	h.Fetch(openui.Fetch{ID: 2, Tool: "file.open", Mutation: true, Args: map[string]any{
		"path": csvPath, "line": 3.0,
	}})
	r.h.Flush()
	if r.bridge.openedPath != csvPath || r.bridge.openedLine != 3 {
		t.Errorf("file.open got %q:%d", r.bridge.openedPath, r.bridge.openedLine)
	}

	// speak
	h.Fetch(openui.Fetch{ID: 3, Tool: "speak", Mutation: true, Args: map[string]any{
		"text": "hello world",
	}})
	r.h.Flush()
	if r.bridge.spokenText != "hello world" {
		t.Errorf("speak got %q", r.bridge.spokenText)
	}

	// clipboard.read
	if r.readClipboardText() != "copied from clipboard" {
		t.Errorf("readClipboardText mismatch")
	}

	// Verify tool list exposes bound folder & file tools.
	tools := kotoTools(widgetdata.Binding{Folder: d.Folder, DataFile: d.DataFile})
	if len(tools) < 8 {
		t.Errorf("expected OS + data tools, got %d", len(tools))
	}

	// @ToAssistant event triggers refine + follow-up.
	r.answer.Store(testOpenUIPatch)
	h.Event(openui.Event{Type: openui.EventMessage, Params: map[string]any{"message": "rename title"}})
	r.h.Flush()
	if r.deskTarget != d.ID || r.activeTitle != "Tasks Plus" {
		t.Errorf("@ToAssistant event: target=%q title=%q", r.deskTarget, r.activeTitle)
	}

	// Direct check that miniapp.App renders cleanly with deskView.
	tt := ui.NewTester(r.desk[0].win.(*fakeDeskWindow).view, 340, 300)
	tt.Frame()
	if !tt.HasText("Buy milk") {
		t.Error("desktop OpenUI widget failed to render")
	}
}

func TestDesktopWatcherArmsAndCleansUp(t *testing.T) {
	r, _ := newOpenUIDeskRig(t)
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "live.csv")
	if err := os.WriteFile(csvPath, []byte("name,val\nA,1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := store.Widget{
		ID:       "w-watch",
		Title:    "Watch",
		Source:   testOpenUIProgram,
		Format:   "openui",
		Folder:   dir,
		DataFile: csvPath,
		Watch:    true,
		Bounds:   proactive.DesktopBounds{X: 10, Y: 10, W: 340, H: 240},
	}
	if err := r.openDeskWidget(w, false); err != nil {
		t.Fatalf("openDeskWidget: %v", err)
	}
	d := r.desk[0]
	if d.watchScope == nil || d.watchFP == "" {
		t.Fatalf("watcher not armed: scope=%v fp=%q", d.watchScope, d.watchFP)
	}
	r.removeDeskWidget(d)
	r.h.Flush()
	if d.watchScope != nil {
		t.Fatal("watcher scope not disposed on remove")
	}
}

func TestWidgetWriteTableRejectsMalformedRows(t *testing.T) {
	r, _ := newOpenUIDeskRig(t)
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "tasks.csv")
	const original = "text,done\nAlpha,false\n"
	if err := os.WriteFile(csvPath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	w := store.Widget{
		ID: "w-write", Title: "Write", Source: testOpenUIProgram, Format: "openui",
		DataFile: csvPath, Bounds: proactive.DesktopBounds{W: 340, H: 240},
	}
	if err := r.openDeskWidget(w, false); err != nil {
		t.Fatal(err)
	}
	h := r.desk[0].host
	for i, args := range []map[string]any{
		{},
		{"rows": "not an array"},
		{"rows": []any{nil, map[string]any{"text": "Alpha", "done": false}}},
	} {
		h.Fetch(openui.Fetch{ID: uint64(i + 1), Tool: "file.write_table", Mutation: true, Args: args})
		r.h.Flush()
		if got, err := os.ReadFile(csvPath); err != nil || string(got) != original {
			t.Fatalf("args %#v changed the file: %q, %v", args, got, err)
		}
	}
}

func TestOpenUIFastAppendPath(t *testing.T) {
	r, _ := newOpenUIDeskRig(t)
	r.inputText = "buy milk"
	r.runWorkbenchAction(r.action(t, "magic-widget"))
	r.h.Flush()
	r.clickPanel(t, "Pin to Desktop")

	origSource := r.desk[0].Source
	r.answer.Store(`{"var":"tasks","append":[{"title":"ship release","done":false}]}`)
	r.feedSelectionToWidget(r.desk[0].ID, proactive.SelectionContext{
		Text:    "ship release",
		AppName: "Slack",
		Source:  "selection",
	})
	r.h.Flush()

	if r.desk[0].Source != origSource {
		t.Fatalf("fast append should not rewrite Source: got %q", r.desk[0].Source)
	}
	if !strings.Contains(r.desk[0].State, "Buy milk") || !strings.Contains(r.desk[0].State, "ship release") || !strings.Contains(r.desk[0].State, `"id":2`) {
		t.Fatalf("fast append state = %q", r.desk[0].State)
	}
	if !slices.Contains(r.host.Toasts, "Added to Tasks") {
		t.Fatalf("missing success toast: %q", r.host.Toasts)
	}
}

func TestPickDeskBindingAndOpenDeskData(t *testing.T) {
	r, _ := newOpenUIDeskRig(t)
	r.openDialog = func(opts mygo.OpenDialogOptions) ([]string, error) {
		if opts.Directory {
			return []string{`C:\notes`}, nil
		}
		return []string{`C:\notes\todo.md`}, nil
	}

	r.pickDeskBinding(true)
	r.h.Flush()
	if r.deskFolderDraft != `C:\notes` {
		t.Fatalf("deskFolderDraft = %q", r.deskFolderDraft)
	}

	r.pickDeskBinding(false)
	r.h.Flush()
	if r.deskFileDraft != `C:\notes\todo.md` {
		t.Fatalf("deskFileDraft = %q", r.deskFileDraft)
	}

	d := &deskWidget{Widget: store.Widget{
		ID:       "w-open",
		Title:    "Todo",
		Folder:   `C:\notes`,
		DataFile: `C:\notes\todo.md`,
	}}
	r.openDeskData(d)
	r.h.Flush()
	if r.bridge.openedPath != `C:\notes\todo.md` {
		t.Fatalf("openedPath = %q, want C:\\notes\\todo.md", r.bridge.openedPath)
	}
}

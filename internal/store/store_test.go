package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"koto/internal/contract/proactive"
)

func TestStoreActionsAndHistoryFTS(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()

	presets := []proactive.Action{
		{
			ID:          "rewrite",
			PresetID:    "rewrite",
			Name:        "Ghost Rewrite",
			Description: "Improve clarity",
			Category:    "Ghost Edit",
			Kind:        proactive.ActionAI,
			OutputMode:  proactive.OutputReplace,
			Pinned:      true,
		},
		{
			ID:          "magic-checklist",
			PresetID:    "magic-checklist",
			Name:        "Interactive Checklist",
			Description: "Turn notes into clickable checklist",
			Category:    "Magic Ink",
			Kind:        proactive.ActionMagicInk,
			OutputMode:  proactive.OutputShow,
			Pinned:      true,
		},
	}
	if err := s.SeedPresets(presets); err != nil {
		t.Fatalf("SeedPresets: %v", err)
	}
	list, err := s.ListActions()
	if err != nil || len(list) != 2 {
		t.Fatalf("ListActions = %d, err=%v", len(list), err)
	}
	edited := list[0]
	edited.Name = "My Rewrite"
	if err := s.SaveAction(edited); err != nil {
		t.Fatalf("SaveAction: %v", err)
	}
	if err := s.SeedPresets(presets); err != nil {
		t.Fatalf("SeedPresets 2nd call: %v", err)
	}
	list, _ = s.ListActions()
	if list[0].Name != "My Rewrite" {
		t.Fatalf("SeedPresets overwrote user edit: got %q", list[0].Name)
	}
	if err := s.RecordUsage("rewrite"); err != nil {
		t.Fatalf("RecordUsage: %v", err)
	}
	list, _ = s.ListActions()
	if list[0].UsageCount != 1 {
		t.Fatalf("UsageCount = %d, want 1", list[0].UsageCount)
	}

	if err := s.AddHistory(HistoryEntry{
		ID:         "h1",
		ActionID:   "rewrite",
		ActionName: "Ghost Rewrite",
		Kind:       proactive.ActionAI,
		SourceApp:  "Slack",
		InputText:  "pls fix quarterly roadmap ASAP",
		OutputText: "Please update the quarterly roadmap as soon as possible.",
		Model:      "deepseek-v4.1-flash",
		ElapsedMs:  420,
	}); err != nil {
		t.Fatalf("AddHistory 1: %v", err)
	}
	if err := s.AddHistory(HistoryEntry{
		ID:         "h2",
		ActionID:   "magic-checklist",
		ActionName: "Interactive Checklist",
		Kind:       proactive.ActionMagicInk,
		InputText:  "Buy milk, ship Koto",
		OutputText: `{"items":[{"text":"Buy milk"}]}`,
	}); err != nil {
		t.Fatalf("AddHistory 2: %v", err)
	}

	hits, err := s.SearchHistory("roadmap", "", false, 20)
	if err != nil || len(hits) != 1 || hits[0].ID != "h1" {
		t.Fatalf("SearchHistory(roadmap) = %+v, err=%v", hits, err)
	}
	starred, err := s.ToggleStar("h1")
	if err != nil || !starred {
		t.Fatalf("ToggleStar = %v, %v", starred, err)
	}
	if err := s.ClearHistory(false); err != nil {
		t.Fatalf("ClearHistory: %v", err)
	}
	hits, _ = s.SearchHistory("", "", false, 20)
	if len(hits) != 1 || hits[0].ID != "h1" {
		t.Fatalf("expected starred h1 to survive ClearHistory(false), got %+v", hits)
	}
}

func TestHistoryFiltersByActionAfterRename(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "koto.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for i, e := range []HistoryEntry{
		{ActionID: "rewrite", ActionName: "Old Name"},
		{ActionID: "rewrite", ActionName: "New Name"},
		{ActionID: "local-json-format", ActionName: "Format JSON"},
	} {
		e.ID, e.CreatedAt = string(rune('a'+i)), int64(i+1)
		if err := s.AddHistory(e); err != nil {
			t.Fatal(err)
		}
	}
	names := map[string]string{}
	actions, err := s.HistoryActions()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range actions {
		names[a.ID] = a.Name
	}
	if len(names) != 2 || names["rewrite"] != "New Name" || names["local-json-format"] != "Format JSON" {
		t.Fatalf("HistoryActions = %v", names)
	}
	if hits, err := s.SearchHistory("", "rewrite", false, 10); err != nil || len(hits) != 2 {
		t.Fatalf("filtered history = %+v, %v, want both entries", hits, err)
	}
}

func TestEveryConnectionWaitsForLocks(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "koto.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for i := range 2 {
		conn, err := s.db.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		var timeout, keys int
		if err := conn.QueryRowContext(context.Background(), `PRAGMA busy_timeout`).Scan(&timeout); err != nil {
			t.Fatal(err)
		}
		if err := conn.QueryRowContext(context.Background(), `PRAGMA foreign_keys`).Scan(&keys); err != nil {
			t.Fatal(err)
		}
		if timeout != 5000 || keys != 1 {
			t.Errorf("connection %d: busy_timeout = %d, foreign_keys = %d", i, timeout, keys)
		}
	}
}

func TestOpenAddsWidgetsToAnOlderDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "koto.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddHistory(HistoryEntry{ActionID: "a", OutputText: "kept"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DROP TABLE widgets; PRAGMA user_version = 1`); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SaveWidget(Widget{ID: "w", Source: "<b>"}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SearchHistory("", "", false, 0); err != nil || len(got) != 1 {
		t.Fatalf("history = %+v, %v", got, err)
	}
}

func TestWidgetV4MigrationAndFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "koto.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a v3 database with a legacy widgets table lacking format/folder/data_file/watch.
	if _, err := s.db.Exec(`DROP TABLE widgets;
		CREATE TABLE widgets (
			seq INTEGER PRIMARY KEY,
			id TEXT NOT NULL UNIQUE,
			title TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL,
			input_text TEXT NOT NULL DEFAULT '',
			state TEXT NOT NULL DEFAULT '',
			x INTEGER NOT NULL, y INTEGER NOT NULL,
			w INTEGER NOT NULL, h INTEGER NOT NULL,
			floating INTEGER NOT NULL DEFAULT 0
		);
		INSERT INTO widgets (id, title, source, x, y, w, h) VALUES ('legacy', 'Legacy', '<b>hi</b>', 10, 20, 300, 200);
		PRAGMA user_version = 3;`); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	if err := s.SaveWidget(Widget{
		ID:       "oui-1",
		Title:    "Tasks",
		Source:   `root = App("Tasks", [])`,
		Input:    "buy milk",
		State:    `{"tasks":[]}`,
		Format:   "openui",
		Folder:   `/tmp/inbox`,
		DataFile: `/tmp/todo.md`,
		Watch:    true,
		Bounds:   proactive.DesktopBounds{X: 30, Y: 40, W: 340, H: 280},
	}); err != nil {
		t.Fatalf("SaveWidget: %v", err)
	}

	got, err := s.ListWidgets()
	if err != nil {
		t.Fatalf("ListWidgets: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len(ListWidgets) = %d, want 2", len(got))
	}
	if got[0].ID != "legacy" || got[0].Format != "html" || got[0].Watch {
		t.Fatalf("legacy widget = %+v", got[0])
	}
	if got[1].ID != "oui-1" || got[1].Format != "openui" || got[1].Folder != "/tmp/inbox" || got[1].DataFile != "/tmp/todo.md" || !got[1].Watch {
		t.Fatalf("openui widget = %+v", got[1])
	}
}

func TestHistoryPruneKeepsStarredAndThousandUnstarred(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for i := range 1101 {
		e := HistoryEntry{
			ID:         fmt.Sprintf("h-%d", i),
			CreatedAt:  int64(i + 1),
			ActionID:   "rewrite",
			ActionName: "Improve",
			Starred:    i < 100,
		}
		if err := s.AddHistory(e); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.SearchHistory("", "", false, 2000)
	if err != nil {
		t.Fatal(err)
	}
	starred, unstarred := 0, 0
	for _, e := range all {
		if e.Starred {
			starred++
		} else {
			unstarred++
		}
	}
	if starred != 100 || unstarred != 1000 || len(all) != 1100 {
		t.Fatalf("history = %d rows (%d starred, %d unstarred), want 100 starred and 1000 unstarred", len(all), starred, unstarred)
	}
}

func TestReorderActions(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()

	if err := s.SeedPresets([]proactive.Action{
		{ID: "a", Name: "Alpha"},
		{ID: "b", Name: "Beta"},
		{ID: "c", Name: "Gamma"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReorderActions([]string{"c", "a", "b"}); err != nil {
		t.Fatalf("ReorderActions: %v", err)
	}
	list, err := s.ListActions()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].ID != "c" || list[1].ID != "a" || list[2].ID != "b" {
		t.Fatalf("ListActions order = [%s, %s, %s], want [c, a, b]", list[0].ID, list[1].ID, list[2].ID)
	}
}

func BenchmarkSeedPresets(b *testing.B) {
	presets := []proactive.Action{
		{ID: "translate", PresetID: "translate", Name: "Translate"},
		{ID: "rewrite", PresetID: "rewrite", Name: "Improve"},
		{ID: "make-concise", PresetID: "make-concise", Name: "Shorten"},
		{ID: "extract-tasks", PresetID: "extract-tasks", Name: "Summarize"},
		{ID: "magic-checklist", PresetID: "magic-checklist", Name: "Make Checklist"},
		{ID: "calendar-event", PresetID: "calendar-event", Name: "Add to Calendar"},
		{ID: "proactive-agent", PresetID: "proactive-agent", Name: "Auto (AI)"},
		{ID: "magic-table", PresetID: "magic-table", Name: "Make Table"},
		{ID: "magic-diagram", PresetID: "magic-diagram", Name: "Diagram"},
		{ID: "magic-widget", PresetID: "magic-widget", Name: "Build Widget"},
		{ID: "reply-draft", PresetID: "reply-draft", Name: "Draft Reply"},
		{ID: "polish-prompt", PresetID: "polish-prompt", Name: "Polish Prompt"},
		{ID: "fix-grammar", PresetID: "fix-grammar", Name: "Fix Grammar"},
	}
	s, err := Open(filepath.Join(b.TempDir(), "koto.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := s.SeedPresets(presets); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for b.Loop() {
		if err := s.SeedPresets(presets); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAddHistory(b *testing.B) {
	s, err := Open(filepath.Join(b.TempDir(), "koto.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for b.Loop() {
		if err := s.AddHistory(HistoryEntry{
			ActionID:   "rewrite",
			ActionName: "Improve",
			Kind:       proactive.ActionAI,
			SourceApp:  "VS Code",
			InputText:  "make this sentence much clearer and tighter please",
			OutputText: "Please make this sentence clearer and tighter.",
			Model:      "deepseek-v4.1-flash",
			ElapsedMs:  120,
		}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSearchHistory(b *testing.B) {
	s, err := Open(filepath.Join(b.TempDir(), "koto.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for i := range 500 {
		if err := s.AddHistory(HistoryEntry{
			ActionID:   "rewrite",
			ActionName: "Improve",
			Kind:       proactive.ActionAI,
			SourceApp:  "VS Code",
			InputText:  "quarterly roadmap review meeting notes",
			OutputText: "Quarterly roadmap review notes updated.",
			CreatedAt:  int64(i + 1),
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for b.Loop() {
		if _, err := s.SearchHistory("roadmap", "rewrite", false, 200); err != nil {
			b.Fatal(err)
		}
	}
}

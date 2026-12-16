package store

import (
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
			Shortcut:    6,
			AppBoost:    []string{"Slack", "Mail"},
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
			Shortcut:    1,
		},
	}
	if err := s.SeedPresets(presets); err != nil {
		t.Fatalf("SeedPresets: %v", err)
	}
	list, err := s.ListActions()
	if err != nil || len(list) != 2 {
		t.Fatalf("ListActions = %d, err=%v", len(list), err)
	}
	if len(list[0].AppBoost) != 2 || list[0].AppBoost[0] != "Slack" {
		t.Fatalf("AppBoost not preserved: %+v", list[0].AppBoost)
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

	raw, err := s.ExportActionsJSON()
	if err != nil {
		t.Fatalf("ExportActionsJSON: %v", err)
	}
	if _, err := s.ImportActionsJSON(raw); err != nil {
		t.Fatalf("ImportActionsJSON: %v", err)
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

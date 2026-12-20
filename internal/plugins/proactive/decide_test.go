package proactive

import (
	"slices"
	"strings"
	"testing"
	"time"

	"koto/internal/contract/proactive"
)

func TestResolveInstantAction(t *testing.T) {
	r := newRig(t)

	// 1. JSON -> Format JSON (0ms)
	jsonSel := proactive.SelectionContext{Text: `{"a":1,"b":2}`, Writable: false}
	qa := r.resolveInstantAction(jsonSel, r.computeSuggestions(jsonSel))
	if qa.ID != "local-json-format" || qa.Label != "Format JSON" {
		t.Fatalf("JSON primary = %+v, want local-json-format / Format JSON", qa)
	}

	// 2. Tracking URL -> Clean Link (0ms)
	urlSel := proactive.SelectionContext{Text: "https://koto.design/a?utm_source=x&id=1", Writable: false}
	qa = r.resolveInstantAction(urlSel, r.computeSuggestions(urlSel))
	if qa.ID != "local-clean-url" || qa.Label != "Clean Link" {
		t.Fatalf("URL primary = %+v, want local-clean-url / Clean Link", qa)
	}

	// 3. Read-only prose -> configured default (Translate)
	proseRO := proactive.SelectionContext{Text: "Xin chào mọi người, hôm nay thế nào?", Writable: false}
	qa = r.resolveInstantAction(proseRO, r.computeSuggestions(proseRO))
	if qa.ID != "translate" || qa.Label != "Translate" {
		t.Fatalf("read-only prose primary = %+v, want translate", qa)
	}

	// 4. Editable prose -> configured default (Improve)
	proseRW := proactive.SelectionContext{Text: "This sentence need some fixing.", Writable: true}
	qa = r.resolveInstantAction(proseRW, r.computeSuggestions(proseRW))
	if qa.ID != "rewrite" || qa.Label != "Improve" {
		t.Fatalf("editable prose primary = %+v, want rewrite / Improve", qa)
	}

	// 5. Custom default override
	_ = r.setDefaultReadOnly.Set("extract-tasks")
	qa = r.resolveInstantAction(proseRO, nil)
	if qa.ID != "extract-tasks" || qa.Label != "Summarize" {
		t.Fatalf("custom read-only default = %+v, want extract-tasks", qa)
	}
}

func TestBuildSystemPromptWithLangs(t *testing.T) {
	r := newRig(t)
	tr := r.action(t, "translate")
	prompt := BuildSystemPromptWithLangs(tr, "Safari", "2026-12-17", "Japanese", "French")
	if !strings.Contains(prompt, "Japanese") || !strings.Contains(prompt, "French") {
		t.Fatalf("expected expanded languages in prompt: %q", prompt)
	}
}

func TestBuildDropdownItemsFixedOrderAndDedup(t *testing.T) {
	r := newRig(t)
	sel := proactive.SelectionContext{Text: "Hello world from Koto", Writable: false}
	sugs := r.computeSuggestions(sel)
	primary := r.resolveInstantAction(sel, sugs)
	items := r.buildDropdownItems(sugs, primary.ID, "make-concise")

	if len(items) == 0 {
		t.Fatal("expected dropdown items")
	}
	if items[0].ID != "make-concise" || !items[0].IsAI {
		t.Fatalf("expected AI pick first in dropdown, got %+v", items[0])
	}
	var ids []string
	for _, it := range items {
		if it.ID == primary.ID {
			t.Fatalf("primary %q should not be duplicated in dropdown", primary.ID)
		}
		if slices.Contains(ids, it.ID) {
			t.Fatalf("duplicate ID %q in dropdown %v", it.ID, ids)
		}
		ids = append(ids, it.ID)
	}
}

func TestAIDecisionParseAndHoverLock(t *testing.T) {
	r := newRig(t)

	id, ok := parseAIDecision("```json\n{\"id\":\"calendar-event\"}\n```", r.actions)
	if !ok || id != "calendar-event" {
		t.Fatalf("parseAIDecision = (%q, %v), want calendar-event", id, ok)
	}
	if _, ok := parseAIDecision(`{"id":"nonexistent"}`, r.actions); ok {
		t.Fatal("expected nonexistent action ID to be rejected")
	}

	// Anti-misclick lock: when pillHovered is true, primary button must NOT swap
	r.pillPrimary = actionToQuickAction(r.action(t, "translate"), false)
	r.pillHovered = true
	r.applyAIDecision("calendar-event")
	if r.pillPrimary.ID != "translate" {
		t.Fatalf("pillPrimary changed while hovered: got %q, want translate", r.pillPrimary.ID)
	}
	if r.aiPickID != "calendar-event" {
		t.Fatalf("aiPickID = %q, want calendar-event", r.aiPickID)
	}

	// When not hovered and dropdown closed, primary button updates to AI pick
	r.pillHovered = false
	r.dropdownOpen = false
	r.applyAIDecision("calendar-event")
	if r.pillPrimary.ID != "calendar-event" || !r.pillPrimary.IsAI {
		t.Fatalf("expected pillPrimary updated to AI pick, got %+v", r.pillPrimary)
	}

	// When dropdown is open, primary button stays locked too
	r.pillPrimary = actionToQuickAction(r.action(t, "translate"), false)
	r.dropdownOpen = true
	r.applyAIDecision("make-concise")
	if r.pillPrimary.ID != "translate" || r.aiPickID != "make-concise" {
		t.Fatalf("expected dropdownOpen lock, got primary=%+v aiPickID=%q", r.pillPrimary, r.aiPickID)
	}
}

func TestAIDecisionRunsWithLocalOllamaWithoutKey(t *testing.T) {
	t.Setenv("OPENCODE_API_KEY", "")
	r := newRig(t)
	_ = r.saveSecretKey("")
	_ = r.setAISuggest.Set(true)
	r.answer.Store(`{"id":"rewrite"}`)
	sel := proactive.SelectionContext{Text: "please make this clearer today", Writable: true}
	r.selection = sel
	r.pillPrimary = r.resolveInstantAction(sel, nil)
	r.scheduleAIDecision(sel)
	time.Sleep(aiSuggestDebounce + 80*time.Millisecond)
	r.h.Flush()
	if r.aiPickID != "rewrite" {
		t.Fatalf("AI decision did not run for local Ollama: aiPickID=%q", r.aiPickID)
	}
}

func TestScheduleAIDecisionSkipsInstantSuggestionWinner(t *testing.T) {
	r := newRig(t)
	_ = r.setAISuggest.Set(true)
	r.answer.Store(`{"id":"rewrite"}`)

	// JSON selection has a 0ms high-confidence Suggestion -> must NOT schedule AI decision
	r.onMouseSelection(r.triggerPt, false, proactive.SelectionContext{
		Text:     `{"token":"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.sig","ok":true}`,
		AppName:  "Notes",
		BundleID: "com.apple.Notes",
		Writable: true,
		TargetID: 12,
		Source:   "selection",
	})
	if r.pillPrimary.ID != "local-json-format" || r.pillPrimary.Suggestion == nil {
		t.Fatalf("expected instant JSON winner, got %+v", r.pillPrimary)
	}
	time.Sleep(aiSuggestDebounce + 80*time.Millisecond)
	r.h.Flush()
	if r.pillPrimary.ID != "local-json-format" || r.aiPickID != "" {
		t.Fatalf("AI decision ran over 0ms suggestion: primary=%+v aiPickID=%q", r.pillPrimary, r.aiPickID)
	}
	if body, ok := r.lastBody.Load().(string); ok && body != "" {
		t.Fatalf("expected no LLM request for 0ms winner, got %s", body)
	}
}

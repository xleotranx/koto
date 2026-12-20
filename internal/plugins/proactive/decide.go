package proactive

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"koto/internal/contract/proactive"
	"koto/internal/llm"
	"koto/internal/magicink"

	"github.com/xleotranx/wada-kit/kernel"
)

const (
	aiSuggestDebounce = 350 * time.Millisecond
	aiSuggestMaxRunes = 600
	instantMinScore   = 87
)

type quickAction struct {
	ID           string
	Label        string
	Icon         string
	IsAI         bool
	InlineCopy   bool
	DeskWidgetID string
	Suggestion   *proactive.Suggestion
	Action       *proactive.Action
}

func shortSuggestionLabel(s proactive.Suggestion) string {
	switch s.ActionID {
	case "local-clean-url":
		return "Clean Link"
	case "os-open-path":
		return "Open File"
	case "local-json-format":
		return "Format JSON"
	case "local-json-minify":
		return "Minify JSON"
	case "calendar-event":
		return "Add to Calendar"
	case "magic-table":
		return "Make Table"
	case "proactive-agent":
		if strings.Contains(strings.ToLower(s.Title), "fetch") {
			return "Fetch & Act"
		}
		return "Inspect File"
	default:
		return s.Title
	}
}

func suggestionIcon(s proactive.Suggestion) string {
	switch s.Kind {
	case proactive.ActionLocal:
		if s.ActionID == "local-clean-url" {
			return "link"
		}
		return "zap"
	case proactive.ActionOS:
		if s.ActionID == "calendar-event" {
			return "calendar"
		}
		return "expand"
	case proactive.ActionMagicInk:
		return "list"
	case proactive.ActionAgent:
		return "sparkles"
	case proactive.ActionAI:
		return "sparkles"
	default:
		return "sparkles"
	}
}

func (p *Plugin) suggestionToQuickAction(s proactive.Suggestion) quickAction {
	sCopy := s
	qa := quickAction{
		ID:         s.ActionID,
		Label:      shortSuggestionLabel(s),
		Icon:       suggestionIcon(s),
		Suggestion: &sCopy,
	}
	if preview := strings.TrimSpace(s.InlinePreview); preview != "" {
		qa.Label = preview
		qa.InlineCopy = true
		qa.Icon = "copy"
	}
	if act, ok := p.findAction(s.ActionID); ok {
		actCopy := act
		qa.Action = &actCopy
		if act.Icon != "" && !qa.InlineCopy {
			qa.Icon = act.Icon
		}
	}
	return qa
}

func actionToQuickAction(a proactive.Action, isAI bool) quickAction {
	aCopy := a
	return quickAction{
		ID:     a.ID,
		Label:  a.Name,
		Icon:   a.Icon,
		IsAI:   isAI,
		Action: &aCopy,
	}
}

// resolveInstantAction picks the 0ms primary action for sel: high-confidence
// structured matches win first; otherwise the user's configured default for
// editable vs. read-only text.
func (p *Plugin) resolveInstantAction(sel proactive.SelectionContext, sugs []proactive.Suggestion) quickAction {
	for _, s := range sugs {
		if s.Score >= instantMinScore {
			return p.suggestionToQuickAction(s)
		}
	}

	defID := "translate"
	if sel.Writable {
		defID = "rewrite"
	}
	if sel.Writable && p.setDefaultEditable != nil {
		if v := strings.TrimSpace(p.setDefaultEditable.Get()); v != "" {
			defID = v
		}
	} else if !sel.Writable && p.setDefaultReadOnly != nil {
		if v := strings.TrimSpace(p.setDefaultReadOnly.Get()); v != "" {
			defID = v
		}
	}

	if p.openDesk != nil && p.effectiveAPIKey() == "" && !llm.IsLocalURL(p.setBaseURL.Get()) &&
		(defID == "rewrite" || defID == "translate") {
		return p.taskChoice()
	}
	if act, ok := p.findAction(defID); ok {
		return actionToQuickAction(act, false)
	}
	fallbackID := "translate"
	if sel.Writable {
		fallbackID = "rewrite"
	}
	if act, ok := p.findAction(fallbackID); ok {
		return actionToQuickAction(act, false)
	}
	if len(p.actions) > 0 {
		return actionToQuickAction(p.actions[0], false)
	}
	return quickAction{ID: "translate", Label: "Translate", Icon: "chat"}
}

// buildDropdownItems returns the fixed curated action list for the dropdown,
// optionally preceded by an AI pick or top 0ms context suggestion not already
// shown on the primary pill button.
func (p *Plugin) buildDropdownItems(sugs []proactive.Suggestion, primaryID, aiPickID string) []quickAction {
	var items []quickAction
	seen := map[string]bool{}
	if primaryID != "" {
		seen[primaryID] = true
	}

	if aiPickID != "" && !seen[aiPickID] {
		if act, ok := p.findAction(aiPickID); ok {
			items = append(items, actionToQuickAction(act, true))
			seen[act.ID] = true
		}
	}

	for _, s := range sugs {
		if s.Kind != proactive.ActionLocal && s.Score < instantMinScore {
			continue
		}
		if !seen[s.ActionID] {
			items = append(items, p.suggestionToQuickAction(s))
			seen[s.ActionID] = true
			break
		}
	}

	for _, a := range p.actions {
		if !a.Pinned || seen[a.ID] {
			continue
		}
		items = append(items, actionToQuickAction(a, false))
		seen[a.ID] = true
	}

	if p.openDesk != nil && primaryID != taskActionID {
		items = append(items, p.taskChoice())
	}
	added := 0
	for _, d := range p.desk {
		if d.Format != "openui" || d.app == nil || d.Source == taskProgram || d.DataFile != "" || d.Folder != "" {
			continue
		}
		if _, _, ok := detectOpenUIListState(d.Source, d.app.State()); !ok {
			continue
		}
		items = append(items, quickAction{
			ID:           "feed:" + d.ID,
			Label:        "Add to " + d.Title,
			Icon:         "pin",
			DeskWidgetID: d.ID,
		})
		added++
		if added >= 3 {
			break
		}
	}
	return items
}

const maxPickerItems = 5

type pickerCacheEntry struct {
	valid          bool
	text           string
	query          string
	writable       bool
	aiPickID       string
	actionsRev     uint64
	suggestionsRev uint64
	defRO          string
	defRW          string
	items          []quickAction
}

// pickerActions returns at most 5 deduplicated actions for the command sheet,
// placing the 0ms/contextual smart pick first when query is empty, or a custom
// "Ask: …" row followed by matching actions when query is non-empty.
func (p *Plugin) pickerActions(sel proactive.SelectionContext, sugs []proactive.Suggestion, query string) []quickAction {
	var defRO, defRW string
	if p.setDefaultReadOnly != nil {
		defRO = p.setDefaultReadOnly.Get()
	}
	if p.setDefaultEditable != nil {
		defRW = p.setDefaultEditable.Get()
	}
	if p.pickerCache.valid &&
		p.pickerCache.text == sel.Text &&
		p.pickerCache.query == query &&
		p.pickerCache.writable == sel.Writable &&
		p.pickerCache.aiPickID == p.aiPickID &&
		p.pickerCache.actionsRev == p.actionsRev &&
		p.pickerCache.suggestionsRev == p.suggestionsRev &&
		p.pickerCache.defRO == defRO &&
		p.pickerCache.defRW == defRW {
		return p.pickerCache.items
	}
	items := p.computePickerActions(sel, sugs, query)
	p.pickerCache = pickerCacheEntry{
		valid:          true,
		text:           sel.Text,
		query:          query,
		writable:       sel.Writable,
		aiPickID:       p.aiPickID,
		actionsRev:     p.actionsRev,
		suggestionsRev: p.suggestionsRev,
		defRO:          defRO,
		defRW:          defRW,
		items:          items,
	}
	return items
}

func (p *Plugin) computePickerActions(sel proactive.SelectionContext, sugs []proactive.Suggestion, query string) []quickAction {
	primary := p.resolveInstantAction(sel, sugs)
	rest := p.buildDropdownItems(sugs, primary.ID, p.aiPickID)
	all := make([]quickAction, 0, 1+len(rest)+len(p.actions))
	seen := map[string]bool{}
	addUnique := func(qa quickAction) {
		if qa.ID == "" || seen[qa.ID] {
			return
		}
		seen[qa.ID] = true
		all = append(all, qa)
	}
	addUnique(primary)
	for _, it := range rest {
		addUnique(it)
	}
	for _, a := range p.actions {
		addUnique(actionToQuickAction(a, false))
	}

	q := strings.TrimSpace(query)
	if q == "" {
		if len(all) > maxPickerItems {
			return all[:maxPickerItems]
		}
		return all
	}

	lq := strings.ToLower(q)
	out := []quickAction{{
		ID:    "custom-ask",
		Label: fmt.Sprintf("Ask: %q", q),
		Icon:  "sparkles",
		IsAI:  true,
	}}
	for _, it := range all {
		if len(out) >= maxPickerItems {
			break
		}
		if strings.Contains(strings.ToLower(it.Label), lq) ||
			(it.Action != nil && (strings.Contains(strings.ToLower(it.Action.Name), lq) || strings.Contains(strings.ToLower(it.Action.Description), lq))) ||
			(it.Suggestion != nil && strings.Contains(strings.ToLower(it.Suggestion.Subtitle), lq)) {
			out = append(out, it)
		}
	}
	return out
}

func buildDecisionPrompt(sel proactive.SelectionContext, actions []proactive.Action) []llm.Message {
	var catalog strings.Builder
	for _, a := range actions {
		fmt.Fprintf(&catalog, "- %q: %s — %s\n", a.ID, a.Name, a.Description)
	}
	snippet := truncateRunes(strings.TrimSpace(sel.Text), aiSuggestMaxRunes)
	app := sel.AppName
	if app == "" {
		app = "macOS"
	}
	mode := "read-only"
	if sel.Writable {
		mode = "editable"
	}
	sys := "You are Koto's action router. Pick the single best action ID from the list below for text selected in " + app + " (" + mode + ").\n" +
		"Available actions:\n" + catalog.String() +
		`Return JSON only: {"id":"<action_id>"}`
	return []llm.Message{
		{Role: "system", Content: sys},
		{Role: "user", Content: snippet},
	}
}

func parseAIDecision(raw string, actions []proactive.Action) (string, bool) {
	s := magicink.StripCodeFence(raw)
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(s), &out); err != nil || strings.TrimSpace(out.ID) == "" {
		return "", false
	}
	target := strings.TrimSpace(out.ID)
	for _, a := range actions {
		if a.ID == target {
			return a.ID, true
		}
	}
	return "", false
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func hasAtLeastRunes(s string, minCount int) bool {
	count := 0
	for i := 0; i < len(s); {
		_, sz := utf8.DecodeRuneInString(s[i:])
		i += sz
		count++
		if count >= minCount {
			return true
		}
	}
	return false
}

// scheduleAIDecision runs an opt-in, debounced model classification for the
// current floating selection. If the user is already hovering the pill or has
// the dropdown open, the primary button stays locked to prevent misclicks.
func (p *Plugin) scheduleAIDecision(sel proactive.SelectionContext) {
	p.decideTask.Cancel()
	p.aiPickID = ""
	if p.pillPrimary.Suggestion != nil {
		return
	}
	if p.setAISuggest == nil || !p.setAISuggest.Get() {
		return
	}
	noKey := strings.TrimSpace(p.effectiveAPIKey()) == ""
	if noKey && !llm.IsLocalURL(p.setBaseURL.Get()) {
		return
	}
	if !hasAtLeastRunes(strings.TrimSpace(sel.Text), 12) {
		return
	}
	actions := append([]proactive.Action(nil), p.actions...)
	if len(actions) == 0 {
		return
	}
	msgs := buildDecisionPrompt(sel, actions)
	baseURL := p.setBaseURL.Get()
	model := p.setModel.Get()
	apiKey := p.effectiveAPIKey()
	client := p.llmClient
	selText := sel.Text

	kernel.Go(p.ctx, &p.decideTask, func(ctx context.Context) (string, error) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(aiSuggestDebounce):
		}
		raw, _, err := client.Stream(ctx, llm.Request{
			BaseURL:   baseURL,
			APIKey:    apiKey,
			Model:     model,
			Messages:  msgs,
			MaxTokens: 32,
		}, nil)
		return raw, err
	}, func(raw string, err error) {
		if err != nil || p.selection.Text != selText {
			return
		}
		id, ok := parseAIDecision(raw, actions)
		if !ok {
			return
		}
		p.applyAIDecision(id)
	})
}

func (p *Plugin) applyAIDecision(id string) {
	act, ok := p.findAction(id)
	if !ok {
		return
	}
	p.aiPickID = id
	// Anti-misclick guard: never swap the primary button under the cursor or while dropdown is open.
	if p.pillHovered || p.dropdownOpen {
		if p.dropWin != nil && p.dropWin.IsVisible() {
			p.dropWin.Invalidate()
		}
		return
	}
	p.pillPrimary = actionToQuickAction(act, true)
	if p.pillWin != nil && p.pillWin.IsVisible() {
		p.pillWin.Invalidate()
	}
}

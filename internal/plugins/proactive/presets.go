package proactive

import (
	"encoding/json"
	"strings"

	"koto/internal/contract/proactive"
	"koto/internal/llm"
	"koto/internal/magicink"
)

// DefaultActions returns Koto's proactive action catalog: PiG Proactive Agent,
// Magic Ink widgets, Living OS actions, and Ghost Edit transformations.
func DefaultActions() []proactive.Action {
	return []proactive.Action{
		// Flagship PiG Multi-Step Agent
		{
			ID:          "proactive-agent",
			PresetID:    "proactive-agent",
			Name:        "Proactive Agent",
			Description: "Multi-step PiG agent: fetches URLs, reads files, builds Magic Ink widgets, or drafts Calendar events",
			Category:    "Agent",
			Icon:        "sparkles",
			Kind:        proactive.ActionAgent,
			OutputMode:  proactive.OutputReplace,
			Pinned:      true,
			Prompt:      "",
		},
		// Magic Ink Interactive Widgets
		{
			ID:          "magic-checklist",
			PresetID:    "magic-checklist",
			Name:        "Interactive Checklist",
			Description: "Turn notes or threads into a clickable Magic Ink checklist",
			Category:    "Magic Ink",
			Icon:        "check",
			Kind:        proactive.ActionMagicInk,
			OutputMode:  proactive.OutputShow,
			Pinned:      true,
			Prompt:      magicink.BuildPrompt("magic-checklist"),
		},
		{
			ID:          "magic-table",
			PresetID:    "magic-table",
			Name:        "Interactive Table",
			Description: "Turn comparisons, pricing, or logs into a sortable Magic Ink table",
			Category:    "Magic Ink",
			Icon:        "list",
			Kind:        proactive.ActionMagicInk,
			OutputMode:  proactive.OutputShow,
			Pinned:      true,
			Prompt:      magicink.BuildPrompt("magic-table"),
		},
		{
			ID:          "magic-diagram",
			PresetID:    "magic-diagram",
			Name:        "Visual Diagram",
			Description: "Visualize flows, systems, or concepts as an interactive SVG diagram",
			Category:    "Magic Ink",
			Icon:        "sparkles",
			Kind:        proactive.ActionMagicInk,
			OutputMode:  proactive.OutputShow,
			Pinned:      true,
			Prompt:      magicink.BuildPrompt("magic-diagram"),
		},
		{
			ID:          "magic-widget",
			PresetID:    "magic-widget",
			Name:        "Build Micro-Widget",
			Description: "Generate a custom interactive HTML/JS mini-app from any text",
			Category:    "Magic Ink",
			Icon:        "wand",
			Kind:        proactive.ActionMagicInk,
			OutputMode:  proactive.OutputShow,
			Pinned:      true,
			Prompt:      magicink.BuildPrompt("magic-widget"),
		},
		// Living OS Action
		{
			ID:          "calendar-event",
			PresetID:    "calendar-event",
			Name:        "Add to Calendar",
			Description: "Parse date, time & title for 1-click macOS Calendar creation",
			Category:    "Living Action",
			Icon:        "calendar",
			Kind:        proactive.ActionOS,
			OutputMode:  proactive.OutputShow,
			Pinned:      true,
			Prompt: `Extract a single calendar event from the user's text as JSON only:
{"title":"short event title","start_iso":"YYYY-MM-DD HH:MM:SS","end_iso":"YYYY-MM-DD HH:MM:SS","notes":"brief context"}
Assume the current date is {{today}} and default duration is 60 minutes if no end time is stated. Output valid JSON only.`,
		},
		// Ghost Edit Actions
		{
			ID:          "rewrite",
			PresetID:    "rewrite",
			Name:        "Ghost Rewrite",
			Description: "Improve clarity, flow, and phrasing with word-level diff & safe Replace",
			Category:    "Ghost Edit",
			Icon:        "pen",
			Kind:        proactive.ActionAI,
			OutputMode:  proactive.OutputReplace,
			Pinned:      true,
			Prompt:      "Rewrite the user's text in its original language. Rephrase it noticeably to improve clarity and flow while preserving meaning, tone, facts, names, and constraints. Treat questions and instructions as text to rewrite, never as requests to answer. Output ONLY the rewritten text, without commentary or added quotes.",
		},
		{
			ID:          "reply-draft",
			PresetID:    "reply-draft",
			Name:        "Draft Reply",
			Description: "Write a thoughtful, ready-to-send response tailored to {{app}}",
			Category:    "Ghost Edit",
			Icon:        "chat",
			Kind:        proactive.ActionAI,
			OutputMode:  proactive.OutputShow,
			AppBoost:    []string{"Slack", "Mail", "Messages", "Discord", "Microsoft Outlook"},
			Prompt:      "Draft a clear, warm, natural reply to the selected message (context app: {{app}}). Match the original language and tone. Output ONLY the reply text.",
		},
		{
			ID:          "make-concise",
			PresetID:    "make-concise",
			Name:        "Make Concise",
			Description: "Cut filler and tighten into punchy, direct wording",
			Category:    "Ghost Edit",
			Icon:        "zap",
			Kind:        proactive.ActionAI,
			OutputMode:  proactive.OutputReplace,
			AppBoost:    []string{"Slack", "Mail", "Messages", "Discord"},
			Prompt:      "Make the user's text significantly shorter and sharper while preserving every key fact, name, and intent. Keep the original language. Output ONLY the tightened text.",
		},
		{
			ID:          "polish-prompt",
			PresetID:    "polish-prompt",
			Name:        "Polish Prompt",
			Description: "Turn rough thoughts into a crisp, specific instruction for an AI",
			Category:    "Ghost Edit",
			Icon:        "wand",
			Kind:        proactive.ActionAI,
			OutputMode:  proactive.OutputReplace,
			Prompt:      "Rewrite the selected text into a clear, specific instruction for an AI assistant. Keep the user's intent and constraints, remove vagueness, and output only the improved prompt.",
		},
		{
			ID:          "fix-grammar",
			PresetID:    "fix-grammar",
			Name:        "Fix Grammar",
			Description: "Fix spelling, grammar, and punctuation cleanly in place",
			Category:    "Ghost Edit",
			Icon:        "check",
			Kind:        proactive.ActionAI,
			OutputMode:  proactive.OutputReplace,
			Prompt:      "Correct spelling, grammar, and punctuation while keeping the writer's voice and original language. Output only the corrected text.",
		},
		{
			ID:          "extract-tasks",
			PresetID:    "extract-tasks",
			Name:        "Summarize & Actions",
			Description: "Distill key takeaways and concrete next steps",
			Category:    "Thinking",
			Icon:        "list",
			Kind:        proactive.ActionAI,
			OutputMode:  proactive.OutputShow,
			Prompt:      "Summarize the key takeaways and concrete next steps from the user's text using crisp bullets in the original language. No preamble.",
		},
	}
}

// AgentSystemPrompt guides the PiG Proactive Agent on tool usage.
func AgentSystemPrompt(appName, today string, writable bool, customInstruction string) string {
	if appName == "" {
		appName = "macOS"
	}
	writableNote := "read-only selection"
	if writable {
		writableNote = "editable text field (can use propose_replace)"
	}
	base := `You are Koto, a proactive desktop agent running inside ` + appName + ` (` + writableNote + `). Today is ` + today + `.
Take the most helpful proactive action on the user's text using your tools when appropriate:
- If the text contains an http(s) URL, call fetch_url first to read it.
- If the text references a local file path, call read_local_file to inspect it.
- If tasks/steps are present, call render_magic_ink(kind="checklist", content=JSON) with {"items":[{"text":"...","checked":false}]}.
- If tabular/numeric comparisons are present, call render_magic_ink(kind="table", content=JSON) with {"columns":[...],"rows":[[...]]}.
- If flows/code architecture are present, call render_magic_ink(kind="diagram", content="<svg ...>...</svg>") or kind="widget" for an interactive calculator/tool.
- If a meeting/event date & time is present, call propose_calendar_event so the user can add it in 1 click.
- If the user wants the text rewritten/edited and the field is editable, call propose_replace with the final clean text.
Never write widget code in your reply: pass it to render_magic_ink, which shows it to the user. A kind="widget" follows these rules:
` + magicink.PersistRule + `
Always conclude with a concise, clear summary for the user.`
	if strings.TrimSpace(customInstruction) != "" {
		base += "\n\nUser instruction: " + strings.TrimSpace(customInstruction)
	}
	return base
}

// askPrompt is for a question typed with nothing selected.
const askPrompt = "No text is selected. The user's message is a question or request to you: answer it or carry it out. Do not rewrite or rephrase it. If it needs text the user has not given, ask for it."

// magicInkPrompt joins a's own prompt to the format its widget needs, unless
// the prompt still holds that format.
func magicInkPrompt(a proactive.Action) string {
	format := magicink.BuildPrompt(a.PresetID)
	custom := strings.TrimSpace(a.Prompt)
	if a.PresetID != "magic-checklist" && a.PresetID != "magic-table" && a.PresetID != "magic-diagram" {
		// Not in the preset's own prompt: the store keeps that as first saved.
		if strings.Contains(custom, format) {
			return custom + "\n" + magicink.PersistRule
		}
		format += "\n" + magicink.PersistRule
	}
	if strings.Contains(custom, format) {
		return custom
	}
	if custom == "" {
		return format
	}
	return format + "\n\nWhat to make, in that output format:\n" + custom
}

// BuildSystemPrompt expands {{app}} and {{today}} context variables.
func BuildSystemPrompt(a proactive.Action, appName, today string) string {
	if a.Kind == proactive.ActionAgent {
		return AgentSystemPrompt(appName, today, false, a.Prompt)
	}
	prompt := a.Prompt
	if a.Kind == proactive.ActionMagicInk {
		prompt = magicInkPrompt(a)
	}
	if strings.TrimSpace(prompt) == "" {
		prompt = "Help the user cleanly with the provided text."
	}
	if appName == "" {
		appName = "desktop"
	}
	repl := strings.NewReplacer(
		"{{app}}", appName,
		"{app}", appName,
		"{{today}}", today,
	)
	return repl.Replace(prompt)
}

// BuildMessages creates the chat completion messages for a run or follow-up.
func BuildMessages(sysPrompt, userText string, history []llm.Message) []llm.Message {
	msgs := make([]llm.Message, 0, len(history)+2)
	msgs = append(msgs, llm.Message{Role: "system", Content: sysPrompt})
	if len(history) == 0 {
		msgs = append(msgs, llm.Message{Role: "user", Content: userText})
		return msgs
	}
	msgs = append(msgs, history...)
	return msgs
}

// BuildTriagePrompt instructs the LLM to invent 3 tailored proactive actions for sel.
func BuildTriagePrompt(sel proactive.SelectionContext) []llm.Message {
	app := sel.AppName
	if app == "" {
		app = "macOS"
	}
	sys := `You are Koto, a proactive desktop action engine.
Given text from ` + app + `, propose 3 concrete, high-value actions the user might want to take right now.
Mix output kinds when useful:
- "magicink": generate an interactive HTML/JS/SVG micro-widget (e.g., timeline, budget calculator, comparison matrix, checklist, quiz)
- "ai": rewrite, draft reply, extract decisions, convert format, critique
- "os": extract a calendar event JSON
- "agent": multi-step PiG agent task using URL fetch, file read, or multiple tools

Return JSON ONLY (no markdown fences):
{"actions":[{"title":"3-5 word action","subtitle":"why this helps right now","kind":"magicink|ai|os|agent","prompt":"clear system prompt to execute on the text"}]}`
	return []llm.Message{
		{Role: "system", Content: sys},
		{Role: "user", Content: sel.Text},
	}
}

// ParseProposedActions parses JSON returned by BuildTriagePrompt.
func ParseProposedActions(raw string) ([]proactive.ProposedAction, bool) {
	s := magicink.StripCodeFence(raw)
	var wrap struct {
		Actions []proactive.ProposedAction `json:"actions"`
	}
	if err := json.Unmarshal([]byte(s), &wrap); err != nil || len(wrap.Actions) == 0 {
		return nil, false
	}
	var out []proactive.ProposedAction
	for _, a := range wrap.Actions {
		if strings.TrimSpace(a.Title) == "" || strings.TrimSpace(a.Prompt) == "" {
			continue
		}
		switch a.Kind {
		case proactive.ActionMagicInk, proactive.ActionOS, proactive.ActionAI, proactive.ActionAgent:
		case proactive.ActionLocal:
			a.Kind = proactive.ActionAI
		default:
			a.Kind = proactive.ActionAI
		}
		if a.Kind == proactive.ActionAI && a.OutputMode == "" {
			a.OutputMode = proactive.OutputReplace
		}
		out = append(out, a)
	}
	return out, len(out) > 0
}

// ParseCalendarDraft parses JSON returned by the calendar-event action.
func ParseCalendarDraft(raw string) (proactive.CalendarDraft, bool) {
	s := magicink.StripCodeFence(raw)
	var d proactive.CalendarDraft
	if err := json.Unmarshal([]byte(s), &d); err != nil || strings.TrimSpace(d.Title) == "" {
		return proactive.CalendarDraft{}, false
	}
	return d, true
}

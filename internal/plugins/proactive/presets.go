package proactive

import (
	"encoding/json"
	"strings"

	"koto/internal/contract/proactive"
	"koto/internal/llm"
	"koto/internal/magicink"
)

// DefaultActions returns Koto's proactive action catalog: Translate, Ghost Edit
// writing actions, Magic Ink widgets, Living OS actions, and Auto (AI) Agent.
func DefaultActions() []proactive.Action {
	return []proactive.Action{
		// Pinned Quick Dropdown Defaults (in clean display order)
		{
			ID:          "translate",
			PresetID:    "translate",
			Name:        "Translate",
			Description: "Translate between {{lang_a}} and {{lang_b}}",
			Category:    "Writing",
			Icon:        "chat",
			Kind:        proactive.ActionAI,
			OutputMode:  proactive.OutputShow,
			Pinned:      true,
			Prompt:      "Translate the user's text. If it is written in {{lang_a}}, translate it into {{lang_b}}; otherwise translate it into {{lang_a}}. Preserve meaning, tone, and formatting. Output ONLY the translation without commentary.",
		},
		{
			ID:          "rewrite",
			PresetID:    "rewrite",
			Name:        "Improve",
			Description: "Improve clarity, flow, and phrasing with word-level diff & safe Replace",
			Category:    "Ghost Edit",
			Icon:        "pen",
			Kind:        proactive.ActionAI,
			OutputMode:  proactive.OutputReplace,
			Pinned:      true,
			Prompt:      "Rewrite the user's text in its original language. Rephrase it noticeably to improve clarity and flow while preserving meaning, tone, facts, names, and constraints. Treat questions and instructions as text to rewrite, never as requests to answer. Output ONLY the rewritten text, without commentary or added quotes.",
		},
		{
			ID:          "make-concise",
			PresetID:    "make-concise",
			Name:        "Shorten",
			Description: "Cut filler and tighten into punchy, direct wording",
			Category:    "Ghost Edit",
			Icon:        "zap",
			Kind:        proactive.ActionAI,
			OutputMode:  proactive.OutputReplace,
			Pinned:      true,
			Prompt:      "Make the user's text significantly shorter and sharper while preserving every key fact, name, and intent. Keep the original language. Output ONLY the tightened text.",
		},
		{
			ID:          "extract-tasks",
			PresetID:    "extract-tasks",
			Name:        "Summarize",
			Description: "Distill key takeaways and concrete next steps",
			Category:    "Thinking",
			Icon:        "list",
			Kind:        proactive.ActionAI,
			OutputMode:  proactive.OutputShow,
			Pinned:      true,
			Prompt:      "Summarize the key takeaways and concrete next steps from the user's text using crisp bullets in the original language. No preamble.",
		},
		{
			ID:          "magic-checklist",
			PresetID:    "magic-checklist",
			Name:        "Make Checklist",
			Description: "Turn notes or threads into a clickable Magic Ink checklist",
			Category:    "Magic Ink",
			Icon:        "check",
			Kind:        proactive.ActionMagicInk,
			OutputMode:  proactive.OutputShow,
			Pinned:      true,
			Prompt:      magicink.BuildPrompt("magic-checklist"),
		},
		{
			ID:          "calendar-event",
			PresetID:    "calendar-event",
			Name:        "Add to Calendar",
			Description: "Parse date, time & title for 1-click Calendar creation",
			Category:    "Living Action",
			Icon:        "calendar",
			Kind:        proactive.ActionOS,
			OutputMode:  proactive.OutputShow,
			Pinned:      true,
			Prompt: `Extract a single calendar event from the user's text as JSON only:
{"title":"short event title","start_iso":"YYYY-MM-DD HH:MM:SS","end_iso":"YYYY-MM-DD HH:MM:SS","notes":"brief context"}
Assume the current date is {{today}} and default duration is 60 minutes if no end time is stated. Output valid JSON only.`,
		},
		{
			ID:          "proactive-agent",
			PresetID:    "proactive-agent",
			Name:        "Auto (AI)",
			Description: "Multi-step PiG agent: fetches URLs, reads files, builds widgets, or drafts Calendar events",
			Category:    "Agent",
			Icon:        "sparkles",
			Kind:        proactive.ActionAgent,
			OutputMode:  proactive.OutputReplace,
			Pinned:      true,
			Prompt:      "",
		},
		// Additional Catalog Actions (unpinned by default; available in Settings)
		{
			ID:          "magic-table",
			PresetID:    "magic-table",
			Name:        "Make Table",
			Description: "Turn comparisons, pricing, or logs into a sortable Magic Ink table",
			Category:    "Magic Ink",
			Icon:        "list",
			Kind:        proactive.ActionMagicInk,
			OutputMode:  proactive.OutputShow,
			Pinned:      false,
			Prompt:      magicink.BuildPrompt("magic-table"),
		},
		{
			ID:          "magic-diagram",
			PresetID:    "magic-diagram",
			Name:        "Diagram",
			Description: "Visualize flows, systems, or concepts as an interactive SVG diagram",
			Category:    "Magic Ink",
			Icon:        "sparkles",
			Kind:        proactive.ActionMagicInk,
			OutputMode:  proactive.OutputShow,
			Pinned:      false,
			Prompt:      magicink.BuildPrompt("magic-diagram"),
		},
		{
			ID:          "magic-widget",
			PresetID:    "magic-widget",
			Name:        "Build Widget",
			Description: "Generate a custom interactive HTML/JS mini-app from any text",
			Category:    "Magic Ink",
			Icon:        "wand",
			Kind:        proactive.ActionMagicInk,
			OutputMode:  proactive.OutputShow,
			Pinned:      false,
			Prompt:      magicink.BuildPrompt("magic-widget"),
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
			Pinned:      false,
			Prompt:      "Draft a clear, warm, natural reply to the selected message (context app: {{app}}). Match the original language and tone. Output ONLY the reply text.",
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
			Pinned:      false,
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
			Pinned:      false,
			Prompt:      "Correct spelling, grammar, and punctuation while keeping the writer's voice and original language. Output only the corrected text.",
		},
	}
}

// AgentSystemPrompt guides the PiG Proactive Agent on tool usage.
func AgentSystemPrompt(appName, today, customInstruction string) string {
	if appName == "" {
		appName = defaultAgentAppName()
	}
	base := `You are Koto, a proactive desktop agent running inside ` + appName + `. Today is ` + today + `.
Take the most helpful proactive action on the user's text using your tools when appropriate:
- If the text contains an http(s) URL, call fetch_url first to read it.
- If the text references a local file path, call read_local_file to inspect it.
- If tasks/steps are present, call render_magic_ink(kind="checklist", content=JSON) with {"items":[{"text":"...","checked":false}]}.
- If tabular/numeric comparisons are present, call render_magic_ink(kind="table", content=JSON) with {"columns":[...],"rows":[[...]]}.
- If flows/code architecture are present, call render_magic_ink(kind="diagram", content="<svg ...>...</svg>") or kind="widget" for an interactive calculator/tool.
- If a meeting/event date & time is present, call propose_calendar_event so the user can add it in 1 click.
- If the user wants the text rewritten/edited, call propose_replace with the final clean text.
Never write widget code in your reply: pass it to render_magic_ink, which shows it to the user. A kind="widget" follows these rules:
` + magicink.PersistRule + `
Always conclude with a concise, clear summary for the user.`
	if strings.TrimSpace(customInstruction) != "" {
		base += "\n\nUser instruction: " + strings.TrimSpace(customInstruction)
	}
	return base
}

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

// BuildSystemPrompt expands {{app}}, {{today}}, and default language context variables.
func BuildSystemPrompt(a proactive.Action, appName, today string) string {
	return BuildSystemPromptWithLangs(a, appName, today, "English", "Vietnamese")
}

// BuildSystemPromptWithLangs expands {{app}}, {{today}}, {{lang_a}}, and {{lang_b}} context variables.
func BuildSystemPromptWithLangs(a proactive.Action, appName, today, langA, langB string) string {
	if a.Kind == proactive.ActionAgent {
		return AgentSystemPrompt(appName, today, a.Prompt)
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
	if strings.TrimSpace(langA) == "" {
		langA = "English"
	}
	if strings.TrimSpace(langB) == "" {
		langB = "Vietnamese"
	}
	repl := strings.NewReplacer(
		"{{app}}", appName,
		"{app}", appName,
		"{{today}}", today,
		"{{lang_a}}", langA,
		"{{lang_b}}", langB,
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

// ParseCalendarDraft parses JSON returned by the calendar-event action.
func ParseCalendarDraft(raw string) (proactive.CalendarDraft, bool) {
	s := magicink.StripCodeFence(raw)
	var d proactive.CalendarDraft
	if err := json.Unmarshal([]byte(s), &d); err != nil || strings.TrimSpace(d.Title) == "" {
		return proactive.CalendarDraft{}, false
	}
	return d, true
}

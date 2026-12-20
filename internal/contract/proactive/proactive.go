// Package proactive defines shared contracts and extension points for Koto's
// proactive text-action engine.
package proactive

import (
	"context"

	"github.com/xleotranx/wada-kit/kernel"
)

// PanelWidth is the standard width of Koto's panel for settings and history,
// while CompactPanelWidth is used for the streamlined Actions & Preview card.
const (
	PanelWidth        = 860
	CompactPanelWidth = 460
)

// ActionKind classifies how an action executes and renders its outcome.
type ActionKind string

const (
	ActionAI       ActionKind = "ai"       // Text / Ghost Edit via LLM
	ActionAgent    ActionKind = "agent"    // Multi-step tool-calling Proactive Agent via PiG
	ActionLocal    ActionKind = "local"    // Instant 0ms deterministic local transform
	ActionMagicInk ActionKind = "magicink" // Interactive HTML/SVG/JS widget in WebView
	ActionOS       ActionKind = "os"       // Proactive OS action (Calendar, Open Path, etc.)
)

// OutputMode describes what the user can do with a completed text result.
type OutputMode string

const (
	OutputShow    OutputMode = "show"    // Show only
	OutputReplace OutputMode = "replace" // Text result meant to replace the source
	OutputCopy    OutputMode = "copy"    // Auto-copy result and notify
)

// Action defines a reusable proactive action stored in SQLite.
type Action struct {
	ID            string     `json:"id"`
	PresetID      string     `json:"preset_id,omitempty"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	Category      string     `json:"category"` // Magic Ink, Living Action, Ghost Edit, Writing, Thinking, Custom
	Icon          string     `json:"icon"`
	Kind          ActionKind `json:"kind"`
	Prompt        string     `json:"prompt"`
	OutputMode    OutputMode `json:"output_mode"`
	Pinned        bool       `json:"pinned"`
	ModelOverride string     `json:"model_override,omitempty"`
	UsageCount    int        `json:"usage_count"`
	LastUsedAt    int64      `json:"last_used_at"`
}

// SelectionContext describes text captured from an app, OCR, clipboard, or canvas.
type SelectionContext struct {
	Text     string
	AppName  string
	BundleID string
	Writable bool
	TargetID uint64
	Source   string // "selection" | "ocr" | "clipboard" | "canvas"
}

// CalendarDraft holds parsed fields for a proactive Calendar living action.
type CalendarDraft struct {
	Title    string `json:"title"`
	StartISO string `json:"start_iso"`
	EndISO   string `json:"end_iso"`
	Notes    string `json:"notes"`
}

// Suggestion is a proactive action recommendation surfaced for the current context.
type Suggestion struct {
	ActionID      string
	Title         string
	Subtitle      string
	Badge         string
	InlinePreview string // short 0 ms answer shown directly inside the floating pill
	Kind          ActionKind
	Score         int
	FilePath      string
	FileLine      int
	RunLocal      func(ctx context.Context, sel SelectionContext) (string, error)
}

// Detector inspects a selection context in <1ms and returns ranked suggestions.
type Detector struct {
	Detect func(sel SelectionContext) []Suggestion
}

// Detectors is the extension point for proactive context detectors.
var Detectors = kernel.NewPoint[Detector]("proactive.detectors")

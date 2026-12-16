// Package proactive defines shared contracts and extension points for Koto's
// proactive text-action engine.
package proactive

import (
	"context"

	"github.com/xleotranx/wada-kit/kernel"
)

// ActionKind classifies how an action executes and renders its outcome.
type ActionKind string

const (
	ActionAI       ActionKind = "ai"       // Text / Ghost Edit via LLM
	ActionAgent    ActionKind = "agent"    // Multi-step tool-calling Proactive Agent via PiG
	ActionLocal    ActionKind = "local"    // Instant 0ms deterministic local transform
	ActionMagicInk ActionKind = "magicink" // Interactive HTML/SVG/JS widget in WebView
	ActionOS       ActionKind = "os"       // Proactive macOS action (Calendar, Open Path, etc.)
)

// OutputMode describes what the user can do with a completed text result.
type OutputMode string

const (
	OutputShow    OutputMode = "show"    // Show in popup / canvas
	OutputReplace OutputMode = "replace" // Offer safe in-place Replace & Undo when writable
	OutputCopy    OutputMode = "copy"    // Auto-copy result and notify
	OutputAppend  OutputMode = "append"  // Insert below original selection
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
	Shortcut      int        `json:"shortcut"` // 0 = none, 1..9 = Cmd+1..9
	ModelOverride string     `json:"model_override,omitempty"`
	AppBoost      []string   `json:"app_boost,omitempty"` // App names/bundle hints to boost priority
	UsageCount    int        `json:"usage_count"`
	LastUsedAt    int64      `json:"last_used_at"`
}

// ProposedAction is an ad-hoc proactive action invented by AI triage for a specific selection.
type ProposedAction struct {
	Title      string     `json:"title"`
	Subtitle   string     `json:"subtitle"`
	Kind       ActionKind `json:"kind"`
	OutputMode OutputMode `json:"output_mode,omitempty"`
	Prompt     string     `json:"prompt"`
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
	ActionID     string
	Title        string
	Subtitle     string
	Badge        string
	Kind         ActionKind
	Score        int
	Replaceable  bool
	LocalPreview string
	FilePath     string
	FileLine     int
	RunLocal     func(ctx context.Context, sel SelectionContext) (string, error)
}

// Detector inspects a selection context in <1ms and returns ranked suggestions.
type Detector struct {
	Detect func(sel SelectionContext) []Suggestion
}

// Detectors is the extension point for proactive context detectors.
var Detectors = kernel.NewPoint[Detector]("proactive.detectors")

package proactive

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"koto/internal/contract/proactive"
	"koto/internal/platform"
)

func TestPillInlineAnswerCopiesWithoutOpeningPanel(t *testing.T) {
	r := newRig(t)
	sel := proactive.SelectionContext{Text: "48 * 1.15", Source: "selection", TargetID: 99}
	r.showPillForSelection(platform.Point{X: 20, Y: 20}, false, sel)

	if r.pillPrimary.Label != "= 55.2" || !r.pillPrimary.InlineCopy {
		t.Fatalf("pillPrimary = %+v, want '= 55.2' with InlineCopy", r.pillPrimary)
	}

	r.runPillPrimary()
	if r.host.Copied != "55.2" {
		t.Fatalf("copied = %q, want 55.2", r.host.Copied)
	}
	if !slices.Contains(r.host.Toasts, "Copied 55.2") {
		t.Fatalf("toasts = %q", r.host.Toasts)
	}
	if r.panelOwnsSelection {
		t.Fatal("inline copy should not open the panel")
	}
}

func TestAutoDetectOllama(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprintln(w, `{"models":[{"name":"nomic-embed-text:latest"},{"name":"qwen2.5:7b"}]}`)
	}))
	defer srv.Close()

	// Connects when no API key is configured and preset is default.
	r := newRig(t)
	_ = r.saveSecretKey("")
	_ = r.setPreset.Set("opencode-go")
	r.ollamaProbeURL = srv.URL
	r.autoDetectOllama()
	r.h.Flush()

	if r.setPreset.Get() != "ollama" || r.setBaseURL.Get() != srv.URL+"/v1" || r.setModel.Get() != "qwen2.5:7b" {
		t.Fatalf("got preset=%q base=%q model=%q", r.setPreset.Get(), r.setBaseURL.Get(), r.setModel.Get())
	}
	if !slices.Contains(r.host.Toasts, "Connected to local Ollama") {
		t.Fatalf("toasts = %q", r.host.Toasts)
	}

	// Never overrides when API key is already set.
	r2 := newRig(t)
	_ = r2.saveSecretKey("sk-user")
	_ = r2.setPreset.Set("opencode-go")
	r2.ollamaProbeURL = srv.URL
	r2.autoDetectOllama()
	r2.h.Flush()
	if r2.setPreset.Get() != "opencode-go" {
		t.Fatalf("overrode preset when API key set: %q", r2.setPreset.Get())
	}

	// Never overrides a non-default preset.
	r3 := newRig(t)
	_ = r3.saveSecretKey("")
	_ = r3.setPreset.Set("openai")
	r3.ollamaProbeURL = srv.URL
	r3.autoDetectOllama()
	r3.h.Flush()
	if r3.setPreset.Get() != "openai" {
		t.Fatalf("overrode explicit preset: %q", r3.setPreset.Get())
	}
}

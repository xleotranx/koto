package proactive

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/native"
)

const (
	ollamaBaseURL      = "http://localhost:11434"
	ollamaProbeTimeout = 1200 * time.Millisecond
)

func probeOllama(ctx context.Context, client *http.Client, baseURL string) (model string, ok bool) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = ollamaBaseURL
	}
	if client == nil {
		client = &http.Client{Timeout: ollamaProbeTimeout}
	}
	probeCtx, cancel := context.WithTimeout(ctx, ollamaProbeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, base+"/api/tags", nil)
	if err != nil {
		return "", false
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "", false
	}
	var tags struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &tags); err != nil || len(tags.Models) == 0 {
		return "", false
	}
	for _, m := range tags.Models {
		name := strings.TrimSpace(m.Name)
		if name == "" {
			continue
		}
		lower := strings.ToLower(name)
		if strings.Contains(lower, "embed") || strings.Contains(lower, "bge") || strings.Contains(lower, "mxbai") {
			continue
		}
		return name, true
	}
	first := strings.TrimSpace(tags.Models[0].Name)
	return first, first != ""
}

// autoDetectOllama silently checks for a running local Ollama instance when no
// API key is configured and the user is still on the default preset.
func (p *Plugin) autoDetectOllama() {
	if p.setPreset == nil || p.setBaseURL == nil || p.setModel == nil {
		return
	}
	if p.effectiveAPIKey() != "" || p.setPreset.Get() != "opencode-go" {
		return
	}
	base := strings.TrimRight(strings.TrimSpace(p.ollamaProbeURL), "/")
	if base == "" {
		base = ollamaBaseURL
	}
	kernel.Go(p.ctx, &p.ollamaTask, func(ctx context.Context) (string, error) {
		model, ok := probeOllama(ctx, nil, base)
		if !ok {
			return "", nil
		}
		return model, nil
	}, func(model string, err error) {
		if err != nil || model == "" {
			return
		}
		// Never override if the user configured a key or provider while probing.
		if p.effectiveAPIKey() != "" || p.setPreset.Get() != "opencode-go" {
			return
		}
		_ = p.setPreset.Set("ollama")
		_ = p.setBaseURL.Set(base + "/v1")
		_ = p.setModel.Set(model)
		p.customBaseDraft = base + "/v1"
		p.customModel = model
		p.host.Toast(ui.Toast{
			Title:       "Connected to local Ollama",
			Description: model,
			Type:        native.ToastInfo,
		})
	})
}

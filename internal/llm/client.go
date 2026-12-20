// Package llm implements an OpenAI-compatible SSE streaming client.
package llm

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is the OpenCode Go endpoint.
	DefaultBaseURL = "https://opencode.ai/zen/go/v1"
	// DefaultModel is the default model for OpenCode Go.
	DefaultModel = "deepseek-v4.1-flash"
)

var (
	sseDataPrefix = []byte("data:")
	sseDone       = []byte("[DONE]")
	// ErrMissingKey indicates no API key was configured or set in OPENCODE_API_KEY.
	ErrMissingKey = errors.New("API key is required")
	// ErrInvalidKey indicates the provider rejected the API key (401/403).
	ErrInvalidKey = errors.New("invalid API key")
)

// sessionID identifies this app process to OpenCode Go routing.
var sessionID = func() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "koto-default"
	}
	return hex.EncodeToString(b)
}()

// SessionID returns this process's OpenCode routing session header value.
func SessionID() string { return sessionID }

// Message is one chat turn in the request.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Request configures a streaming chat completion call.
type Request struct {
	BaseURL     string
	APIKey      string
	Model       string
	Messages    []Message
	Temperature float64
	MaxTokens   int
}

// Client streams completions from OpenAI-compatible endpoints.
type Client struct {
	HTTP *http.Client
}

// NewClient returns a Client with sensible streaming timeouts and HTTP/2 keep-alive pooling.
func NewClient() *Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 30 * time.Second
	tr.MaxIdleConnsPerHost = 8
	tr.IdleConnTimeout = 120 * time.Second
	return &Client{
		HTTP: &http.Client{
			Transport: tr,
		},
	}
}

type chatReq struct {
	Model       string    `json:"model"`
	Messages    []Message `json:"messages"`
	Stream      bool      `json:"stream"`
	Temperature *float64  `json:"temperature,omitempty"`
	MaxTokens   int       `json:"max_tokens,omitempty"`
}

type sseChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// Endpoint normalizes baseURL into a /chat/completions endpoint URL.
func Endpoint(baseURL string) string {
	u := strings.TrimSpace(baseURL)
	if u == "" {
		u = DefaultBaseURL
	}
	u = strings.TrimRight(u, "/")
	if strings.HasSuffix(u, "/chat/completions") {
		return u
	}
	return u + "/chat/completions"
}

// IsLocalURL reports whether raw points at this machine, where a provider
// such as Ollama needs no API key.
func IsLocalURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// Stream sends req and calls onDelta for each streamed token chunk.
func (c *Client) Stream(ctx context.Context, req Request, onDelta func(string)) (string, int, error) {
	endpoint := Endpoint(req.BaseURL)
	if strings.TrimSpace(req.APIKey) == "" && !IsLocalURL(endpoint) {
		return "", 0, ErrMissingKey
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = DefaultModel
	}

	payload := chatReq{
		Model:    model,
		Messages: req.Messages,
		Stream:   true,
	}
	if req.Temperature > 0 {
		t := req.Temperature
		payload.Temperature = &t
	}
	if req.MaxTokens > 0 {
		payload.MaxTokens = req.MaxTokens
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", 0, err
	}

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", 0, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("x-opencode-session", sessionID)
	if req.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+req.APIKey)
	}

	start := time.Now()
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		return "", 0, classifyTransportErr(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := readErrorBody(resp.Body)
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			if msg != "" {
				return "", 0, fmt.Errorf("%w: %s", ErrInvalidKey, msg)
			}
			return "", 0, ErrInvalidKey
		}
		if msg != "" {
			return "", 0, fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
		}
		return "", 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	var out strings.Builder
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/json") {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if err != nil {
			return "", 0, err
		}
		var single sseChunk
		if err := json.Unmarshal(raw, &single); err != nil {
			return "", 0, err
		}
		if single.Error != nil && single.Error.Message != "" {
			return "", 0, errors.New(single.Error.Message)
		}
		if len(single.Choices) == 0 {
			return "", 0, unexpectedResponse(ct)
		}
		content := single.Choices[0].Message.Content
		if content == "" {
			content = single.Choices[0].Delta.Content
		}
		if content != "" {
			out.WriteString(content)
			if onDelta != nil {
				onDelta(content)
			}
		}
		return out.String(), int(time.Since(start).Milliseconds()), nil
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	streamed := false
	finished := false
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 || line[0] == ':' {
			continue
		}
		if !bytes.HasPrefix(line, sseDataPrefix) {
			continue
		}
		streamed = true
		data := bytes.TrimSpace(bytes.TrimPrefix(line, sseDataPrefix))
		if bytes.Equal(data, sseDone) {
			finished = true
			break
		}
		var chunk sseChunk
		if err := json.Unmarshal(data, &chunk); err != nil {
			continue
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return out.String(), int(time.Since(start).Milliseconds()), errors.New(chunk.Error.Message)
		}
		for _, ch := range chunk.Choices {
			if ch.FinishReason != "" {
				finished = true
			}
			delta := ch.Delta.Content
			if delta == "" {
				delta = ch.Message.Content
			}
			if delta != "" {
				out.WriteString(delta)
				if onDelta != nil {
					onDelta(delta)
				}
			}
		}
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, context.Canceled) {
		return out.String(), int(time.Since(start).Milliseconds()), classifyTransportErr(err)
	}
	if ctx.Err() != nil {
		return out.String(), int(time.Since(start).Milliseconds()), ctx.Err()
	}
	if !streamed {
		return "", 0, unexpectedResponse(ct)
	}
	if !finished {
		return out.String(), int(time.Since(start).Milliseconds()), fmt.Errorf("completion stream ended before a final response: %w", io.ErrUnexpectedEOF)
	}
	return out.String(), int(time.Since(start).Milliseconds()), nil
}

// unexpectedResponse explains a successful reply that is no chat completion,
// as a captive portal, a proxy or a wrong base URL sends.
func unexpectedResponse(contentType string) error {
	if contentType == "" {
		contentType = "no content type"
	}
	return fmt.Errorf("unexpected response (%s) instead of a chat completion: check the base URL and your network", contentType)
}

// TestConnection performs a minimal request to verify credentials and model access.
func (c *Client) TestConnection(ctx context.Context, baseURL, apiKey, model string) (int, error) {
	_, ms, err := c.Stream(ctx, Request{
		BaseURL: baseURL,
		APIKey:  apiKey,
		Model:   model,
		Messages: []Message{
			{Role: "user", Content: "Reply with OK."},
		},
		MaxTokens: 8,
	}, nil)
	return ms, err
}

func readErrorBody(r io.Reader) string {
	raw, err := io.ReadAll(io.LimitReader(r, 8192))
	if err != nil || len(raw) == 0 {
		return ""
	}
	var wrap struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &wrap) == nil {
		if wrap.Error.Message != "" {
			return wrap.Error.Message
		}
		if wrap.Message != "" {
			return wrap.Message
		}
	}
	return strings.TrimSpace(string(raw))
}

func classifyTransportErr(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	msg := err.Error()
	if strings.Contains(msg, "no such host") || strings.Contains(msg, "connection refused") || strings.Contains(msg, "timeout") {
		return fmt.Errorf("network error: %w", err)
	}
	return err
}

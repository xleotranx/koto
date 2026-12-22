// Package llm adapts hako/llm for Koto's streaming calls and adds a terminal
// event check for SSE replies that end early.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	hakollm "github.com/xleotranx/hako/llm"
)

const (
	DefaultBaseURL = hakollm.DefaultBaseURL
	DefaultModel   = "deepseek-v4.1-flash-fast"

	testConnectionTimeout = 15 * time.Second
)

var (
	ErrMissingKey = hakollm.ErrMissingKey
	ErrInvalidKey = hakollm.ErrInvalidKey
)

type Message = hakollm.Message
type Request = hakollm.Request

func SessionID() string           { return hakollm.SessionID() }
func Endpoint(base string) string { return hakollm.Endpoint(base) }
func IsLocalURL(raw string) bool  { return hakollm.IsLocalURL(raw) }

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
		HTTP: &http.Client{Transport: tr},
	}
}

// Stream sends req and calls onDelta for each streamed token chunk.
func (c *Client) Stream(ctx context.Context, req Request, onDelta func(string)) (string, int, error) {
	return (&hakollm.Client{HTTP: c.streamHTTP()}).Stream(ctx, req, onDelta)
}

// TestConnection performs a minimal request to verify credentials and model access.
func (c *Client) TestConnection(ctx context.Context, baseURL, apiKey, model string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, testConnectionTimeout)
	defer cancel()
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

func (c *Client) streamHTTP() *http.Client {
	base := c.HTTP
	if base == nil {
		base = http.DefaultClient
	}
	clone := *base
	transport := base.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	clone.Transport = &terminalTransport{base: transport}
	return &clone
}

// terminalTransport fails an SSE body that ends without [DONE] or a finish reason.
type terminalTransport struct{ base http.RoundTripper }

func (t *terminalTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp, err
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/json") || (ct != "" && !strings.Contains(ct, "text/event-stream")) {
		return resp, nil
	}
	resp.Body = &terminalBody{ReadCloser: resp.Body}
	return resp, nil
}

type terminalBody struct {
	io.ReadCloser
	buf  []byte
	done bool
}

func (b *terminalBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.scan(p[:n])
	}
	if err == io.EOF {
		if len(b.buf) > 0 {
			b.check(b.buf)
			b.buf = nil
		}
		if !b.done {
			return n, io.ErrUnexpectedEOF
		}
	}
	return n, err
}

func (b *terminalBody) scan(p []byte) {
	b.buf = append(b.buf, p...)
	for {
		i := bytes.IndexByte(b.buf, '\n')
		if i < 0 {
			return
		}
		b.check(b.buf[:i])
		b.buf = b.buf[i+1:]
	}
}

func (b *terminalBody) check(line []byte) {
	line = bytes.TrimSpace(line)
	if !bytes.HasPrefix(line, []byte("data:")) {
		return
	}
	data := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
	if bytes.Equal(data, []byte("[DONE]")) {
		b.done = true
		return
	}
	if !bytes.Contains(data, []byte(`"finish_reason"`)) {
		return
	}
	var chunk struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if json.Unmarshal(data, &chunk) != nil {
		return
	}
	for _, choice := range chunk.Choices {
		if choice.FinishReason != "" {
			b.done = true
			return
		}
	}
}

package llm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEndpointNormalization(t *testing.T) {
	if got := Endpoint(""); got != "https://opencode.ai/zen/go/v1/chat/completions" {
		t.Fatalf("Endpoint(\"\") = %q", got)
	}
	if got := Endpoint("https://example.com/v1/"); got != "https://example.com/v1/chat/completions" {
		t.Fatalf("Endpoint with trailing slash = %q", got)
	}
	if got := Endpoint("https://example.com/v1/chat/completions"); got != "https://example.com/v1/chat/completions" {
		t.Fatalf("Endpoint already full = %q", got)
	}
}

func TestStreamSSEAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer bad-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"bad key"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"Hello "}}]}`)
		_, _ = fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"Koto!"}}]}`)
		_, _ = fmt.Fprintln(w, `data: [DONE]`)
	}))
	defer srv.Close()

	client := NewClient()
	var chunks []string
	full, _, err := client.Stream(context.Background(), Request{
		BaseURL:  srv.URL,
		APIKey:   "good-key",
		Model:    DefaultModel,
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, func(d string) {
		chunks = append(chunks, d)
	})
	if err != nil {
		t.Fatalf("Stream error: %v", err)
	}
	if full != "Hello Koto!" || strings.Join(chunks, "") != "Hello Koto!" {
		t.Fatalf("got full=%q chunks=%v", full, chunks)
	}

	_, _, err = client.Stream(context.Background(), Request{
		BaseURL:  srv.URL,
		APIKey:   "bad-key",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("expected ErrInvalidKey, got %v", err)
	}

	_, _, err = client.Stream(context.Background(), Request{
		BaseURL:  "https://example.com/v1",
		APIKey:   "",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if !errors.Is(err, ErrMissingKey) {
		t.Fatalf("expected ErrMissingKey, got %v", err)
	}
}

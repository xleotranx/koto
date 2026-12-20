package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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
		if r.Header.Get("x-opencode-session") == "" {
			t.Error("missing x-opencode-session header")
		}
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

func TestStreamRejectsOtherResponses(t *testing.T) {
	for _, tc := range []struct{ contentType, body string }{
		{"text/html", "<html>Log in to the network</html>"},
		{"application/json", `{"status":"ok"}`},
		{"text/event-stream", ""},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", tc.contentType)
			_, _ = w.Write([]byte(tc.body))
		}))
		if out, _, err := NewClient().Stream(context.Background(), Request{BaseURL: srv.URL}, nil); err == nil {
			t.Errorf("%s: Stream = %q, want an error", tc.contentType, out)
		}
		if _, err := NewClient().TestConnection(context.Background(), srv.URL, "", "m"); err == nil {
			t.Errorf("%s: TestConnection passed", tc.contentType)
		}
		srv.Close()
	}
}

func TestStreamRequiresTerminalEvent(t *testing.T) {
	for _, tc := range []struct {
		name, tail string
		wantErr    error
	}{
		{name: "interrupted", wantErr: io.ErrUnexpectedEOF},
		{name: "done", tail: "data: [DONE]\n\n"},
		{name: "finish reason", tail: "data: {\"choices\":[{\"finish_reason\":\"stop\"}]}\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"Hello"},"finish_reason":null}]}`)
				fmt.Fprintln(w)
				fmt.Fprint(w, tc.tail)
			}))
			defer srv.Close()
			out, _, err := NewClient().Stream(context.Background(), Request{BaseURL: srv.URL}, nil)
			if out != "Hello" || !errors.Is(err, tc.wantErr) {
				t.Fatalf("Stream = %q, %v", out, err)
			}
		})
	}
}

func TestTestConnectionHonorsContextDeadline(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-release
	}))
	defer func() {
		close(release)
		srv.Close()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := NewClient().TestConnection(ctx, srv.URL, "", "m"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("TestConnection error = %v, want deadline exceeded", err)
	}
}

func TestIsLocalURL(t *testing.T) {
	for raw, want := range map[string]bool{
		"http://localhost:11434/v1": true, "http://127.0.0.1/v1": true, "http://[::1]:8080": true,
		"https://opencode.ai/zen": false, "http://localhost.example.com/v1": false, "": false,
	} {
		if got := IsLocalURL(raw); got != want {
			t.Errorf("IsLocalURL(%q) = %v, want %v", raw, got, want)
		}
	}
}

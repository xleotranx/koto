package detect

import (
	"context"
	"strings"
	"testing"

	"koto/internal/contract/proactive"
)

func TestProactiveDetectors(t *testing.T) {
	// 1. JSON
	sugs := Suggest(proactive.SelectionContext{Text: `{"b":2,"a":1}`, Writable: true})
	if len(sugs) == 0 || sugs[0].ActionID != "local-json-format" {
		t.Fatalf("expected local-json-format first, got %+v", sugs)
	}
	out, err := sugs[0].RunLocal(context.Background(), proactive.SelectionContext{})
	if err != nil || !strings.Contains(out, "\n  \"a\": 1") {
		t.Fatalf("unexpected formatted json: %q, err=%v", out, err)
	}

	// 2. Tracking URL
	sugs = Suggest(proactive.SelectionContext{Text: "https://example.com/post?id=42&utm_source=x&fbclid=123"})
	if len(sugs) == 0 || sugs[0].ActionID != "local-clean-url" {
		t.Fatalf("expected local-clean-url, got %+v", sugs)
	}
	cleaned, _ := sugs[0].RunLocal(context.Background(), proactive.SelectionContext{})
	if cleaned != "https://example.com/post?id=42" {
		t.Fatalf("cleaned url = %q", cleaned)
	}

	// 3. JWT
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NSJ9.sig"
	sugs = Suggest(proactive.SelectionContext{Text: jwt})
	if len(sugs) == 0 || sugs[0].ActionID != "local-decode-token" {
		t.Fatalf("expected JWT decode, got %+v", sugs)
	}

	// 4. Calendar meeting text + Slack reply boost
	sugs = Suggest(proactive.SelectionContext{Text: "Let's sync tomorrow 3pm about Q4 launch", AppName: "Slack"})
	foundCal := false
	foundReply := false
	for _, s := range sugs {
		if s.ActionID == "calendar-event" {
			foundCal = true
		}
		if s.ActionID == "reply-draft" {
			foundReply = true
		}
	}
	if !foundCal || !foundReply {
		t.Fatalf("expected calendar-event and reply-draft in Slack, got %+v", sugs)
	}
}

func TestWordDiff(t *testing.T) {
	spans := WordDiff("The quick brown fox", "The fast brown dog")
	var addCount, delCount int
	for _, sp := range spans {
		switch sp.Kind {
		case DiffAdd:
			addCount++
		case DiffDel:
			delCount++
		case DiffEqual:
		}
	}
	if addCount == 0 || delCount == 0 {
		t.Fatalf("expected additions and deletions, got %+v", spans)
	}
}

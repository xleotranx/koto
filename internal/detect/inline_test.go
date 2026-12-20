package detect

import (
	"context"
	"strings"
	"testing"

	"koto/internal/contract/proactive"
)

func findSug(sugs []proactive.Suggestion, id string) (proactive.Suggestion, bool) {
	for _, s := range sugs {
		if s.ActionID == id {
			return s, true
		}
	}
	return proactive.Suggestion{}, false
}

func TestInlineDetectors(t *testing.T) {
	ctx := context.Background()

	// Unix timestamp (seconds & millis)
	for _, ts := range []string{"1700000000", "1700000000000"} {
		s, ok := findSug(Suggest(proactive.SelectionContext{Text: ts}), "local-timestamp")
		if !ok || s.InlinePreview == "" || s.RunLocal == nil {
			t.Fatalf("timestamp %q: ok=%v sug=%+v", ts, ok, s)
		}
		if res, err := s.RunLocal(ctx, proactive.SelectionContext{Text: ts}); err != nil || !strings.Contains(res, "2023") {
			t.Fatalf("timestamp %q run = %q, %v", ts, res, err)
		}
	}

	// Timezone conversion
	for _, tz := range []string{"3pm PST", "14:30 UTC", "9:15 AM EST"} {
		s, ok := findSug(Suggest(proactive.SelectionContext{Text: tz}), "local-timezone")
		if !ok || s.InlinePreview == "" || s.RunLocal == nil {
			t.Fatalf("timezone %q: ok=%v sug=%+v", tz, ok, s)
		}
	}

	// Units & temperature
	unitCases := map[string]string{
		"72°F":   "22.22 °C",
		"25 C":   "77 °F",
		"10 km":  "6.21 mi",
		"5 mi":   "8.05 km",
		"100 lb": "45.36 kg",
		"70 kg":  "154.32 lb",
		"6 ft":   "1.83 m",
		"10 in":  "25.4 cm",
		"2 gal":  "7.57 L",
	}
	for in, want := range unitCases {
		s, ok := findSug(Suggest(proactive.SelectionContext{Text: in}), "local-unit")
		if !ok || s.InlinePreview != want {
			t.Fatalf("unit %q: ok=%v got=%q want=%q", in, ok, s.InlinePreview, want)
		}
	}

	// Hex colors
	s, ok := findSug(Suggest(proactive.SelectionContext{Text: "#ff8800"}), "local-color")
	if !ok || s.InlinePreview != "rgb(255, 136, 0)" {
		t.Fatalf("color #ff8800: ok=%v sug=%+v", ok, s)
	}
	s3, ok := findSug(Suggest(proactive.SelectionContext{Text: "#f0a"}), "local-color")
	if !ok || s3.InlinePreview != "rgb(255, 0, 170)" {
		t.Fatalf("color #f0a: ok=%v sug=%+v", ok, s3)
	}

	// Arithmetic
	mathCases := map[string]string{
		"48 * 1.15":       "55.2",
		"(10 + 2) * 3":    "36",
		"2^10":            "1024",
		"100 / 4 + 5 - 2": "28",
	}
	for expr, want := range mathCases {
		s, ok := findSug(Suggest(proactive.SelectionContext{Text: expr}), "local-math")
		if !ok || s.InlinePreview != "= "+want {
			t.Fatalf("math %q: ok=%v got=%q want=%q", expr, ok, s.InlinePreview, "= "+want)
		}
		if res, err := s.RunLocal(ctx, proactive.SelectionContext{Text: expr}); err != nil || res != want {
			t.Fatalf("math %q run = %q, %v", expr, res, err)
		}
	}

	// Negative tests: dates, division by zero, standalone numbers, plain words
	for _, neg := range []string{"2026-12-20", "1 / 0", "-42", "(-5)", "hello world", "12345", "1.2.3", "9999999999"} {
		sugs := Suggest(proactive.SelectionContext{Text: neg})
		for _, id := range []string{"local-math", "local-timestamp", "local-color", "local-unit", "local-timezone"} {
			if s, ok := findSug(sugs, id); ok {
				t.Errorf("negative %q unexpectedly matched %s (%+v)", neg, id, s)
			}
		}
	}
}

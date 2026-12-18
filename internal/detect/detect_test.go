package detect

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"koto/internal/contract/proactive"
)

func TestProactiveDetectors(t *testing.T) {
	// 1. JSON
	sugs := Suggest(proactive.SelectionContext{Text: `{"b":2,"a":1}`})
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

	// 4. Calendar meeting text
	sugs = Suggest(proactive.SelectionContext{Text: "Let's sync tomorrow 3pm about Q4 launch"})
	foundCal := false
	for _, s := range sugs {
		if s.ActionID == "calendar-event" {
			foundCal = true
		}
	}
	if !foundCal {
		t.Fatalf("expected calendar-event, got %+v", sugs)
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

func TestJSONTransformsKeepValues(t *testing.T) {
	const in = `{"z": 9007199254740993, "price": 0.10000000000000000555, "one": 1.0, "html": "<a&b>"}`
	if !isJSON(in) {
		t.Fatal("expected valid JSON")
	}
	pretty, _ := formatJSON(in)
	mini, _ := minifyJSON(in)
	if want := `{"z":9007199254740993,"price":0.10000000000000000555,"one":1.0,"html":"<a&b>"}`; mini != want {
		t.Errorf("minified = %s, want %s", mini, want)
	}
	want := "{\n  \"z\": 9007199254740993,\n  \"price\": 0.10000000000000000555,\n  \"one\": 1.0,\n  \"html\": \"<a&b>\"\n}"
	if pretty != want {
		t.Errorf("formatted = %s, want %s", pretty, want)
	}
	if isJSON(`{"a":1,}`) {
		t.Error("expected invalid JSON to be rejected")
	}
}

func TestFilePath(t *testing.T) {
	for in, want := range map[string]string{
		"/Users/x/foo.go:12":           "/Users/x/foo.go",
		"~/My Project/foo.go":          "~/My Project/foo.go",
		"./a b/foo.go:3:7":             "./a b/foo.go",
		"internal/foo.go":              "internal/foo.go",
		`C:\Users\x\foo.go:12`:         `C:\Users\x\foo.go`,
		`C:\My Project\foo.go:3:7`:     `C:\My Project\foo.go`,
		`C:/Users/x/foo.go:12`:         `C:/Users/x/foo.go`,
		`~\My Project\foo.go`:          `~\My Project\foo.go`,
		`.\a b\foo.go:3:7`:             `.\a b\foo.go`,
		`internal\foo.go`:              `internal\foo.go`,
		"see /Users/x/foo.go:12":       "",
		`see C:\Users\x\foo.go:12`:     "",
		`C:\a.go and D:\b.go`:          "",
		"either and/or etc.com":        "",
		"/Users/x/a.go and /b/c.go":    "",
		"-a/Applications/Calendar.app": "",
		"foo.go":                       "",
	} {
		if got, _, ok := FilePath(in); got != want || ok != (want != "") {
			t.Errorf("FilePath(%q) = %q, %v, want %q", in, got, ok, want)
		}
	}
}

func TestSuggestSkipsParsingHugeText(t *testing.T) {
	for name, text := range map[string]string{
		"json":   "[" + strings.Repeat("1,", maxParseBytes/2) + "1]",
		"base64": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("hello world ", maxParseBytes/12))),
	} {
		for _, s := range Suggest(proactive.SelectionContext{Text: text}) {
			if s.Kind == proactive.ActionLocal {
				t.Errorf("%s: got suggestion %s for %d bytes", name, s.ActionID, len(text))
			}
		}
	}
}

func BenchmarkSuggest(b *testing.B) {
	for name, text := range map[string]string{
		"json1MB":  "[" + strings.Repeat(`{"id":123456,"name":"hello"},`, 36000) + "1]",
		"json2MB":  "[" + strings.Repeat(`{"id":123456,"name":"hello"},`, 72000) + "1]",
		"prose2MB": strings.Repeat("plain prose words here. ", 90000),
	} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				Suggest(proactive.SelectionContext{Text: text})
			}
		})
	}
}

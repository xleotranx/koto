package detect

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"regexp"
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

func TestValidJSONStringMatchesStdlib(t *testing.T) {
	cases := []string{
		"", " ", "{}", "[]", `{"a":1}`, `{"a":1,"b":[true,false,null,-0,1.25e+3,1e-4,"hi\n\t\"\\\/\u0041"]}`,
		`{"a":1,}`, `[1,2,]`, `{"a":01}`, `{"a":1.}`, `{"a":.1}`, `{"a":1e}`, `{"a":1e+}`,
		`{"a":"bad\xescape"}`, `{"a":"bad` + "\n" + `"}`, `{"a":"\u123"}`, `{"a":"\u123g"}`,
		`{"a":1} trailing`, `{a:1}`, `[tru]`, `[fals]`, `[nul]`, `{"a":-}`, `{"a":+1}`,
		`  { "k" : [ 1 , 2 , { "x" : "y" } ] }  `, `{"nested":{"a":{"b":{"c":[]}}}}`,
		strings.Repeat("[", 100) + "1" + strings.Repeat("]", 100),
		strings.Repeat("[", 10001) + "1" + strings.Repeat("]", 10001),
	}
	for _, s := range cases {
		got := validJSONString(s)
		want := json.Valid([]byte(s))
		if got != want {
			t.Errorf("validJSONString(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestLooksCodeLikeMatchesRegex(t *testing.T) {
	reCodeLike := regexp.MustCompile(`(\bfunc\b|\bconst\b|\bimport\b|\breturn\b|\bSELECT\b|\bERROR\b|\bException\b|=>|\{\s*\n)`)
	cases := []string{
		"", "plain prose here", "function foo() {}", "constant value", "important note",
		"returned earlier", "selection", "ERRORS everywhere", "Exceptions happen",
		"func main() {}", "const x = 1", "import fmt", "return nil",
		"SELECT * FROM users", "ERROR: failed", "NullPointerException", "Exception thrown",
		"x => x + 1", "{\n  \"a\": 1\n}", "{   \t\r\n  x }", "{ inline }", "a_func_b", "func1",
		"myfunc", "const_", "1import", "return2", "SELECT_ALL", "ERROR1", "xException",
		"{\f\n}",
	}
	for _, s := range cases {
		got := looksCodeLike(s)
		want := reCodeLike.MatchString(s)
		if got != want {
			t.Errorf("looksCodeLike(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestWordDiffReconstruction(t *testing.T) {
	cases := []struct{ name, a, b string }{
		{"empty", "", ""},
		{"same", "hello world", "hello world"},
		{"insert_all", "", "new text here"},
		{"delete_all", "old text here", ""},
		{"small_edit", "The quick brown fox jumps over the lazy dog.", "The fast brown fox leaps over the sleepy dog."},
		{"utf8_emoji", "Hello 😀 world foo bar", "Hello 🚀 world baz bar"},
		{"prefix_suffix", "one two three four five", "one two THREE four five"},
		{"complete_replace", "alpha beta gamma", "one two three four"},
		{"whitespace", "a  b\nc", "a b\n\nc"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spans := WordDiff(tc.a, tc.b)
			var gotA, gotB strings.Builder
			for i, sp := range spans {
				if i > 0 && spans[i-1].Kind == sp.Kind {
					t.Fatalf("adjacent spans have same kind %v: %+v", sp.Kind, spans)
				}
				if sp.Kind == DiffEqual || sp.Kind == DiffDel {
					gotA.WriteString(sp.Text)
				}
				if sp.Kind == DiffEqual || sp.Kind == DiffAdd {
					gotB.WriteString(sp.Text)
				}
			}
			if gotA.String() != tc.a {
				t.Errorf("reconstructed before = %q, want %q", gotA.String(), tc.a)
			}
			if gotB.String() != tc.b {
				t.Errorf("reconstructed after = %q, want %q", gotB.String(), tc.b)
			}
		})
	}
	// Huge edit distance falls back safely while preserving reconstruction.
	hugeA := strings.Repeat("oldword ", 600)
	hugeB := strings.Repeat("newword ", 600)
	spans := WordDiff(hugeA, hugeB)
	var ga, gb strings.Builder
	for _, sp := range spans {
		if sp.Kind != DiffAdd {
			ga.WriteString(sp.Text)
		}
		if sp.Kind != DiffDel {
			gb.WriteString(sp.Text)
		}
	}
	if ga.String() != hugeA || gb.String() != hugeB {
		t.Fatal("huge fallback failed reconstruction")
	}
}

func BenchmarkWordDiff(b *testing.B) {
	smallA := "The quick brown fox jumps over the lazy dog."
	smallB := "The fast brown fox leaps over the sleepy dog."
	medA := strings.Repeat("We basically wanted to let everyone know about the Koto beta release. ", 25)
	medB := strings.Replace(medA, "basically wanted to let everyone know", "are pleased to announce", 1)
	largeA := strings.Repeat("Paragraph sentence with several ordinary words for diffing. ", 250)
	largeB := strings.Replace(largeA, "ordinary words", "refined phrasing", 2)
	for _, tc := range []struct{ name, a, b string }{
		{"small", smallA, smallB},
		{"med300w", medA, medB},
		{"large2000w", largeA, largeB},
	} {
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				WordDiff(tc.a, tc.b)
			}
		})
	}
}

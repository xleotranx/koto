package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pigagent "github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

func findTool(tools []pigagent.AgentTool, name string) pigagent.AgentTool {
	for _, tl := range tools {
		if tl.Name() == name {
			return tl
		}
	}
	return nil
}

func resultTextOf(res pigagent.AgentToolResult) string {
	var b strings.Builder
	for _, blk := range res.Content {
		if tc, ok := blk.(ai.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestStripHTMLTextHandlesMalformedInputAndRuneLimit(t *testing.T) {
	malformed := strings.Repeat("<", 128<<10)
	got := stripHTMLText([]byte(malformed), 12000)
	if len(got) > 12003 || !strings.HasSuffix(got, "...") {
		t.Fatalf("malformed output = len %d, suffix %q", len(got), got[max(0, len(got)-3):])
	}
	if got := stripHTMLText([]byte("aaaa😀"), 5); got != "aaaa..." {
		t.Fatalf("partial rune output = %q, want %q", got, "aaaa...")
	}
}

func TestReadFileToolOnlyAllowsReferencedPaths(t *testing.T) {
	dir := t.TempDir()
	allowedFile := filepath.Join(dir, "allowed.txt")
	otherFile := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(allowedFile, []byte("one\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherFile, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	if findTool(buildTools(&toolState{}, nil, nil), "read_local_file") != nil {
		t.Fatal("read_local_file must not be registered without a referenced path")
	}
	tool := findTool(buildTools(&toolState{}, []string{allowedFile}, nil), "read_local_file")
	if tool == nil {
		t.Fatal("expected read_local_file when a path is referenced")
	}

	mustArgs := func(p string) json.RawMessage {
		b, err := json.Marshal(map[string]string{"path": p})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	res, err := tool.Execute(context.Background(), "c1", mustArgs(allowedFile), nil)
	if err != nil {
		t.Fatalf("allowed file read failed: %v", err)
	}
	if got := resultTextOf(res); !strings.Contains(got, "1: one\n2: two") {
		t.Fatalf("unexpected output %q", got)
	}

	if _, err := tool.Execute(context.Background(), "c2", mustArgs(otherFile), nil); err == nil {
		t.Fatal("expected referenced path check to reject an unreferenced file")
	}
}

func TestReadFileToolRejectsNonRegularFile(t *testing.T) {
	dir := t.TempDir()
	tool := findTool(buildTools(&toolState{}, []string{dir}, nil), "read_local_file")
	if tool == nil {
		t.Fatal("expected read_local_file")
	}
	args, err := json.Marshal(map[string]string{"path": dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(context.Background(), "c1", args, nil); err == nil {
		t.Fatal("expected non-regular file to be rejected")
	}
}

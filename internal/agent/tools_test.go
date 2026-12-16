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

	res, err := tool.Execute(context.Background(), "c1", json.RawMessage(`{"path":"`+allowedFile+`"}`), nil)
	if err != nil {
		t.Fatalf("allowed file read failed: %v", err)
	}
	if got := resultTextOf(res); !strings.Contains(got, "1: one\n2: two") {
		t.Fatalf("unexpected output %q", got)
	}

	if _, err := tool.Execute(context.Background(), "c2", json.RawMessage(`{"path":"`+otherFile+`"}`), nil); err == nil {
		t.Fatal("expected referenced path check to reject an unreferenced file")
	}
}

func TestReadFileToolRejectsNonRegularFile(t *testing.T) {
	tool := findTool(buildTools(&toolState{}, []string{"/dev/zero"}, nil), "read_local_file")
	if tool == nil {
		t.Fatal("expected read_local_file")
	}
	if _, err := tool.Execute(context.Background(), "c1", json.RawMessage(`{"path":"/dev/zero"}`), nil); err == nil {
		t.Fatal("expected non-regular file to be rejected")
	}
}

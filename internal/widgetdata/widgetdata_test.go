package widgetdata

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFolderListSkipsHiddenDirsAndSymlinks(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	rows, err := FolderList(context.Background(), dir)
	if err != nil {
		t.Fatalf("FolderList: %v", err)
	}
	if len(rows) != 1 || rows[0]["name"] != "notes.txt" || rows[0]["extension"] != "txt" {
		t.Fatalf("rows = %#v", rows)
	}
}

func TestReadWriteTableFormatsAndConflict(t *testing.T) {
	dir := t.TempDir()

	// CSV round-trip + conflict detection
	csvPath := filepath.Join(dir, "items.csv")
	if _, err := WriteTable(csvPath, []map[string]any{
		{"sku": "A1", "qty": "3"},
		{"sku": "B2", "qty": "7"},
	}, []string{"sku", "qty"}, ""); err != nil {
		t.Fatalf("WriteTable CSV: %v", err)
	}
	rows, headers, rev, err := ReadTable(csvPath)
	if err != nil {
		t.Fatalf("ReadTable CSV: %v", err)
	}
	if len(rows) != 2 || len(headers) != 2 || rows[0]["sku"] != "A1" || rows[1]["qty"] != "7" {
		t.Fatalf("CSV rows=%#v headers=%#v", rows, headers)
	}
	if err := os.WriteFile(csvPath, []byte("sku,qty\nA1,99\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteTable(csvPath, rows, headers, rev); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}

	// TSV
	tsvPath := filepath.Join(dir, "items.tsv")
	if _, err := WriteTable(tsvPath, rows, headers, ""); err != nil {
		t.Fatalf("WriteTable TSV: %v", err)
	}
	tsvRows, _, _, err := ReadTable(tsvPath)
	if err != nil || len(tsvRows) != 2 || tsvRows[0]["sku"] != "A1" {
		t.Fatalf("TSV rows=%#v err=%v", tsvRows, err)
	}

	// JSON
	jsonPath := filepath.Join(dir, "items.json")
	if _, err := WriteTable(jsonPath, rows, nil, ""); err != nil {
		t.Fatalf("WriteTable JSON: %v", err)
	}
	jsonRows, _, _, err := ReadTable(jsonPath)
	if err != nil || len(jsonRows) != 2 || jsonRows[1]["sku"] != "B2" {
		t.Fatalf("JSON rows=%#v err=%v", jsonRows, err)
	}

	// Markdown checklist
	mdPath := filepath.Join(dir, "todo.md")
	markdown := "# Tasks\r\n\r\nNotes\r\n* [ ] Write docs\r\n  - [X] Ship v1  \r\n\r\n```md\r\n- [ ] Example\r\n```\r\n"
	if err := os.WriteFile(mdPath, []byte(markdown), 0o644); err != nil {
		t.Fatal(err)
	}
	mdRows, _, mdRev, err := ReadTable(mdPath)
	if err != nil || len(mdRows) != 2 || mdRows[0]["text"] != "Write docs" || mdRows[0]["done"] != false || mdRows[1]["done"] != true {
		t.Fatalf("MD rows=%#v err=%v", mdRows, err)
	}
	mdRows[0]["done"] = true
	if _, err := WriteTable(mdPath, mdRows, nil, mdRev); err != nil {
		t.Fatalf("WriteTable MD: %v", err)
	}
	if got, err := os.ReadFile(mdPath); err != nil || string(got) != strings.Replace(markdown, "* [ ]", "* [x]", 1) {
		t.Fatalf("Markdown after save = %q, err = %v", got, err)
	}
	mdRows2, _, _, err := ReadTable(mdPath)
	if err != nil || len(mdRows2) != 2 || mdRows2[0]["done"] != true {
		t.Fatalf("MD round-trip rows=%#v err=%v", mdRows2, err)
	}
}

func TestOversizeTableStaysIntact(t *testing.T) {
	for ext, input := range map[string]string{
		".csv":  "name\n" + strings.Repeat("row\n", MaxRows) + "last\n",
		".tsv":  "name\tqty\n" + strings.Repeat("row\t1\n", MaxRows) + "last\t2\n",
		".json": "[" + strings.Repeat(`{"name":"row"},`, MaxRows) + `{"name":"last"}]`,
		".md":   strings.Repeat("- [ ] row\n", MaxRows) + "- [ ] last\n",
	} {
		t.Run(ext, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "table"+ext)
			if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, _, _, err := ReadTable(path); err == nil {
				t.Fatal("oversize table was accepted for reading")
			}
			if _, err := WriteTable(path, nil, nil, HashBytes([]byte(input))); err == nil || errors.Is(err, ErrConflict) {
				t.Fatal("oversize table was accepted for replacement")
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != input {
				t.Fatalf("file changed after rejected write, err = %v", err)
			}
		})
	}
}

func TestConcurrentWritesRejectStaleRevision(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	rev, err := WriteTable(path, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := WriteTable(path, nil, nil, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("write without a revision returned %v, want conflict", err)
	}
	results := make(chan error, 2)
	start := make(chan struct{})
	for _, value := range []string{"first", "second"} {
		go func() {
			<-start
			_, err := WriteTable(path, []map[string]any{{"name": value}}, nil, rev)
			results <- err
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, ErrConflict) {
		t.Fatalf("writes returned %v and %v, want one success and one conflict", first, second)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteTable(path, nil, nil, rev); !errors.Is(err, ErrConflict) {
		t.Fatalf("write after deletion returned %v, want conflict", err)
	}
}

func TestDelimitedRejectsRaggedAndDuplicateColumns(t *testing.T) {
	dir := t.TempDir()
	for name, input := range map[string]string{
		"ragged.csv": "a,b\n1,2,3\n",
		"dup.csv":    "a,a\n1,2\n",
		"ragged.tsv": "a\tb\n1\t2\t3\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := ReadTable(path); err == nil {
			t.Errorf("%s: ragged or duplicate columns were accepted", name)
		}
	}
	path := filepath.Join(dir, "extra.csv")
	if _, err := WriteTable(path, []map[string]any{{"a": "1", "b": "2"}}, []string{"a"}, ""); err == nil {
		t.Fatal("WriteTable dropped a column not listed in headers")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("rejected write created a file")
	}
}

func TestJSONRowsRejectNumbersThatWouldRound(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "orders.json")
	input := `[{"id":9007199254740993}]`
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ReadTable(path); err == nil {
		t.Fatal("large integer was accepted and would be rounded")
	}
	if _, err := WriteTable(path, []map[string]any{{"id": 1}}, nil, HashBytes([]byte(input))); err == nil {
		t.Fatal("WriteTable replaced a file with a number it cannot preserve")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != input {
		t.Fatalf("file changed after rejected write: %q, %v", got, err)
	}
	okPath := filepath.Join(dir, "ok.json")
	if err := os.WriteFile(okPath, []byte(`[{"price":0.1,"id":9007199254740992}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	rows, _, _, err := ReadTable(okPath)
	if err != nil || rows[0]["price"] != 0.1 {
		t.Fatalf("exact numbers were rejected: %#v, %v", rows, err)
	}
}

func TestFingerprintCachedSharesRecentResult(t *testing.T) {
	oldTTL := fingerprintCacheTTL
	fingerprintCacheTTL = 50 * time.Millisecond
	defer func() { fingerprintCacheTTL = oldTTL }()
	fingerprintCacheMu.Lock()
	clear(fingerprintCache)
	fingerprintCacheMu.Unlock()

	dir := t.TempDir()
	b := Binding{Folder: dir}
	fp0, err := FingerprintCached(b)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(p, []byte("alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fp, err := FingerprintCached(b); err != nil || fp != fp0 {
		t.Fatalf("recent fingerprint was not reused: %q vs %q, %v", fp, fp0, err)
	}
	time.Sleep(70 * time.Millisecond)
	if fp, err := FingerprintCached(b); err != nil || fp == fp0 {
		t.Fatalf("fingerprint stayed stale after TTL: %q vs %q, %v", fp, fp0, err)
	}
}

func TestReadTextAndFingerprint(t *testing.T) {
	dir := t.TempDir()
	fp0, err := Fingerprint(Binding{Folder: dir})
	if err != nil || fp0 == "" {
		t.Fatalf("Fingerprint empty dir: %q, %v", fp0, err)
	}
	p := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(p, []byte("alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	text, rev, err := ReadText(p)
	if err != nil || text != "alpha" || rev == "" {
		t.Fatalf("ReadText = %q, %q, %v", text, rev, err)
	}
	fp1, err := Fingerprint(Binding{Folder: dir, DataFile: p})
	if err != nil || fp1 == fp0 {
		t.Fatalf("Fingerprint did not change: %q vs %q, err=%v", fp0, fp1, err)
	}
}

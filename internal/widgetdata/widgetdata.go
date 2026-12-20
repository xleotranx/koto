// Package widgetdata provides local folder listing, structured file reading and
// writing (CSV, TSV, JSON, Markdown checklists), and change fingerprinting for
// Koto desktop widgets.
package widgetdata

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	// MaxFolderEntries caps directory scans to keep widget refreshes fast.
	MaxFolderEntries = 5000
	// MaxFileBytes caps structured file reads and writes at 4 MiB.
	MaxFileBytes = 4 << 20
	// MaxTextBytes caps raw text reads at 256 KiB.
	MaxTextBytes = 256 << 10
	// MaxRows caps parsed table rows.
	MaxRows = 5000
	// MaxColumns caps parsed table columns.
	MaxColumns = 64
)

// ErrConflict is returned when a file on disk changed since the caller last read it.
var ErrConflict = errors.New("file changed externally; reload before saving")

// Binding names the optional local folder and data file attached to a widget.
type Binding struct {
	Folder   string
	DataFile string
}

// HashBytes returns the hex-encoded SHA-256 digest of b.
func HashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// FolderList returns visible regular files directly inside dir (no dotfiles,
// subdirectories, or symlinks), capped at MaxFolderEntries.
func FolderList(ctx context.Context, dir string) ([]map[string]any, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("no folder is bound to this widget")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, min(len(entries), 64))
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		typ := entry.Type()
		if typ&os.ModeSymlink != 0 || !typ.IsRegular() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
		out = append(out, map[string]any{
			"name":      name,
			"size":      info.Size(),
			"extension": ext,
			"modified":  info.ModTime().UTC().Format(time.RFC3339),
		})
		if len(out) >= MaxFolderEntries {
			break
		}
	}
	return out, nil
}

// ReadTable parses a .csv, .tsv, .json, or .md checklist file into flat row maps.
func ReadTable(path string) (rows []map[string]any, headers []string, rev string, err error) {
	raw, err := readLimited(path, MaxFileBytes)
	if err != nil {
		return nil, nil, "", err
	}
	rev = HashBytes(raw)
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".csv":
		rows, headers, err = parseDelimited(raw, ',')
	case ".tsv":
		rows, headers, err = parseDelimited(raw, '\t')
	case ".json":
		rows, headers, err = parseJSONRows(raw)
	case ".md", ".markdown":
		rows, headers = parseMarkdownTasks(raw)
	default:
		return nil, nil, "", fmt.Errorf("unsupported table format %q (use .csv, .tsv, .json, or .md)", ext)
	}
	if err != nil {
		return nil, nil, "", err
	}
	return rows, headers, rev, nil
}

// WriteTable writes rows back to path atomically, checking expectedRev when provided.
func WriteTable(path string, rows []map[string]any, headers []string, expectedRev string) (string, error) {
	if len(rows) > MaxRows {
		return "", fmt.Errorf("too many rows (%d > %d)", len(rows), MaxRows)
	}
	if existing, err := readLimited(path, MaxFileBytes); err == nil {
		if expectedRev != "" && HashBytes(existing) != expectedRev {
			return "", ErrConflict
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	cols := normalizeHeaders(rows, headers)
	if len(cols) > MaxColumns {
		return "", fmt.Errorf("too many columns (%d > %d)", len(cols), MaxColumns)
	}

	ext := strings.ToLower(filepath.Ext(path))
	var (
		data []byte
		err  error
	)
	switch ext {
	case ".csv":
		data, err = encodeDelimited(rows, cols, ',')
	case ".tsv":
		data, err = encodeDelimited(rows, cols, '\t')
	case ".json":
		data, err = encodeJSONRows(rows)
	case ".md", ".markdown":
		data = encodeMarkdownTasks(rows)
	default:
		return "", fmt.Errorf("unsupported table format %q (use .csv, .tsv, .json, or .md)", ext)
	}
	if err != nil {
		return "", err
	}
	if len(data) > MaxFileBytes {
		return "", errors.New("output exceeds 4 MiB limit")
	}
	if err := writeAtomic(path, data); err != nil {
		return "", err
	}
	return HashBytes(data), nil
}

// ReadText reads up to MaxTextBytes of a bound file and returns its content and revision hash.
func ReadText(path string) (string, string, error) {
	raw, err := readLimited(path, MaxTextBytes)
	if err != nil {
		return "", "", err
	}
	return string(raw), HashBytes(raw), nil
}

// Fingerprint computes a deterministic SHA-256 digest of the bound folder's
// direct entry metadata and/or DataFile size and modification time.
func Fingerprint(b Binding) (string, error) {
	h := sha256.New()
	wrote := false
	if dir := strings.TrimSpace(b.Folder); dir != "" {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return "", err
		}
		type item struct {
			name string
			size int64
			mod  int64
		}
		items := make([]item, 0, min(len(entries), 64))
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			typ := entry.Type()
			if typ&os.ModeSymlink != 0 || !typ.IsRegular() {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			items = append(items, item{name: name, size: info.Size(), mod: info.ModTime().UnixNano()})
			if len(items) >= MaxFolderEntries {
				break
			}
		}
		sort.Slice(items, func(i, j int) bool { return items[i].name < items[j].name })
		_, _ = fmt.Fprintf(h, "folder:%s\n", dir)
		for _, it := range items {
			_, _ = fmt.Fprintf(h, "%s|%d|%d\n", it.name, it.size, it.mod)
		}
		wrote = true
	}
	if file := strings.TrimSpace(b.DataFile); file != "" {
		info, err := os.Stat(file)
		if err != nil {
			return "", err
		}
		_, _ = fmt.Fprintf(h, "file:%s|%d|%d\n", file, info.Size(), info.ModTime().UnixNano())
		wrote = true
	}
	if !wrote {
		return "", nil
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func readLimited(path string, maxBytes int64) ([]byte, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New("no file is bound to this widget")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("only regular files can be read")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("file exceeds %d byte limit", maxBytes)
	}
	return data, nil
}

func parseDelimited(raw []byte, comma rune) ([]map[string]any, []string, error) {
	r := csv.NewReader(bytes.NewReader(raw))
	r.Comma = comma
	r.FieldsPerRecord = -1
	recs, err := r.ReadAll()
	if err != nil {
		return nil, nil, err
	}
	if len(recs) == 0 {
		return []map[string]any{}, []string{}, nil
	}
	headers := recs[0]
	if len(headers) > MaxColumns {
		return nil, nil, fmt.Errorf("too many columns (%d > %d)", len(headers), MaxColumns)
	}
	rows := make([]map[string]any, 0, min(len(recs)-1, MaxRows))
	for _, rec := range recs[1:] {
		if len(rows) >= MaxRows {
			break
		}
		row := make(map[string]any, len(headers))
		for i, h := range headers {
			if i < len(rec) {
				row[h] = rec[i]
			} else {
				row[h] = ""
			}
		}
		rows = append(rows, row)
	}
	return rows, headers, nil
}

func encodeDelimited(rows []map[string]any, headers []string, comma rune) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.Comma = comma
	if len(headers) > 0 {
		if err := w.Write(headers); err != nil {
			return nil, err
		}
	}
	for _, row := range rows {
		rec := make([]string, len(headers))
		for i, h := range headers {
			if v, ok := row[h]; ok && v != nil {
				rec[i] = fmt.Sprint(v)
			}
		}
		if err := w.Write(rec); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

func parseJSONRows(raw []byte) ([]map[string]any, []string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return []map[string]any{}, []string{}, nil
	}
	var rows []map[string]any
	if err := json.Unmarshal(trimmed, &rows); err != nil {
		return nil, nil, fmt.Errorf("expected a JSON array of objects: %w", err)
	}
	if len(rows) > MaxRows {
		rows = rows[:MaxRows]
	}
	headers := normalizeHeaders(rows, nil)
	if len(headers) > MaxColumns {
		return nil, nil, fmt.Errorf("too many columns (%d > %d)", len(headers), MaxColumns)
	}
	return rows, headers, nil
}

func encodeJSONRows(rows []map[string]any) ([]byte, error) {
	if rows == nil {
		rows = []map[string]any{}
	}
	data, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func parseMarkdownTasks(raw []byte) ([]map[string]any, []string) {
	headers := []string{"text", "done"}
	rows := []map[string]any{}
	for line := range strings.Lines(string(raw)) {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "- [ ] ") || strings.HasPrefix(t, "* [ ] "):
			rows = append(rows, map[string]any{"text": strings.TrimSpace(t[6:]), "done": false})
		case strings.HasPrefix(t, "- [x] ") || strings.HasPrefix(t, "- [X] ") ||
			strings.HasPrefix(t, "* [x] ") || strings.HasPrefix(t, "* [X] "):
			rows = append(rows, map[string]any{"text": strings.TrimSpace(t[6:]), "done": true})
		}
		if len(rows) >= MaxRows {
			break
		}
	}
	return rows, headers
}

func encodeMarkdownTasks(rows []map[string]any) []byte {
	var b strings.Builder
	for _, row := range rows {
		done := false
		switch v := row["done"].(type) {
		case bool:
			done = v
		case string:
			lv := strings.ToLower(strings.TrimSpace(v))
			done = lv == "true" || lv == "x" || lv == "1" || lv == "yes"
		}
		mark := " "
		if done {
			mark = "x"
		}
		text := ""
		if v, ok := row["text"]; ok && v != nil {
			text = strings.TrimSpace(fmt.Sprint(v))
		}
		b.WriteString("- [")
		b.WriteString(mark)
		b.WriteString("] ")
		b.WriteString(text)
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

func normalizeHeaders(rows []map[string]any, headers []string) []string {
	if len(headers) > 0 {
		return slices.Clone(headers)
	}
	seen := map[string]bool{}
	var out []string
	for _, row := range rows {
		keys := slices.Sorted(maps.Keys(row))
		for _, k := range keys {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".koto-widget-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

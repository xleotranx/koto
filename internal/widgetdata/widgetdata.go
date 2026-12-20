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
	"iter"
	"maps"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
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

// Serialize revision checks and replacements across widget writes, including
// when several widgets refer to a file through differently spelled paths.
var tableWriteMu sync.Mutex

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
	path = strings.TrimSpace(path)
	raw, err := readLimited(path, MaxFileBytes)
	if err != nil {
		return nil, nil, "", err
	}
	rows, headers, err = parseTable(raw, strings.ToLower(filepath.Ext(path)))
	if err != nil {
		return nil, nil, "", err
	}
	return rows, headers, HashBytes(raw), nil
}

func parseTable(raw []byte, ext string) (rows []map[string]any, headers []string, err error) {
	switch ext {
	case ".csv":
		rows, headers, err = parseDelimited(raw, ',')
	case ".tsv":
		rows, headers, err = parseDelimited(raw, '\t')
	case ".json":
		rows, headers, err = parseJSONRows(raw)
	case ".md", ".markdown":
		rows, headers, err = parseMarkdownTasks(raw)
	default:
		return nil, nil, fmt.Errorf("unsupported table format %q (use .csv, .tsv, .json, or .md)", ext)
	}
	return rows, headers, err
}

// WriteTable replaces a table only if expectedRev matches its current contents.
// An empty revision can create a new file.
func WriteTable(path string, rows []map[string]any, headers []string, expectedRev string) (string, error) {
	if len(rows) > MaxRows {
		return "", fmt.Errorf("too many rows (%d > %d)", len(rows), MaxRows)
	}
	cols := normalizeHeaders(rows, headers)
	if len(cols) > MaxColumns {
		return "", fmt.Errorf("too many columns (%d > %d)", len(cols), MaxColumns)
	}
	seenCols := make(map[string]bool, len(cols))
	for _, col := range cols {
		if seenCols[col] {
			return "", fmt.Errorf("duplicate column %q", col)
		}
		seenCols[col] = true
	}
	if len(headers) > 0 {
		for i, row := range rows {
			for col := range row {
				if !seenCols[col] {
					return "", fmt.Errorf("row %d has column %q not in headers", i+1, col)
				}
			}
		}
	}

	path = strings.TrimSpace(path)
	ext := strings.ToLower(filepath.Ext(path))
	tableWriteMu.Lock()
	defer tableWriteMu.Unlock()
	existing, err := readLimited(path, MaxFileBytes)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err == nil {
		if HashBytes(existing) != expectedRev {
			return "", ErrConflict
		}
		if _, _, err := parseTable(existing, ext); err != nil {
			return "", err
		}
	} else if expectedRev != "" {
		return "", ErrConflict
	}

	var data []byte
	switch ext {
	case ".csv":
		data, err = encodeDelimited(rows, cols, ',')
	case ".tsv":
		data, err = encodeDelimited(rows, cols, '\t')
	case ".json":
		data, err = encodeJSONRows(rows)
	case ".md", ".markdown":
		data, err = updateMarkdownTasks(existing, rows)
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

const maxFingerprintCacheEntries = 64

var fingerprintCacheTTL = 5 * time.Second

type fingerprintCacheKey struct{ folder, file string }
type fingerprintCacheEntry struct {
	fp string
	at time.Time
}

var (
	fingerprintCacheMu sync.Mutex
	fingerprintCache   = map[fingerprintCacheKey]fingerprintCacheEntry{}
)

// FingerprintCached shares a recent Fingerprint result between watchers that
// watch the same folder or file.
func FingerprintCached(b Binding) (string, error) {
	key := fingerprintCacheKey{strings.TrimSpace(b.Folder), strings.TrimSpace(b.DataFile)}
	fingerprintCacheMu.Lock()
	if entry, ok := fingerprintCache[key]; ok && time.Since(entry.at) < fingerprintCacheTTL {
		fingerprintCacheMu.Unlock()
		return entry.fp, nil
	}
	fingerprintCacheMu.Unlock()
	fp, err := Fingerprint(b)
	if err != nil {
		return "", err
	}
	fingerprintCacheMu.Lock()
	if len(fingerprintCache) >= maxFingerprintCacheEntries {
		clear(fingerprintCache)
	}
	fingerprintCache[key] = fingerprintCacheEntry{fp: fp, at: time.Now()}
	fingerprintCacheMu.Unlock()
	return fp, nil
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
	seen := make(map[string]bool, len(headers))
	for _, h := range headers {
		if seen[h] {
			return nil, nil, fmt.Errorf("duplicate column %q", h)
		}
		seen[h] = true
	}
	if len(recs)-1 > MaxRows {
		return nil, nil, fmt.Errorf("too many rows (%d > %d)", len(recs)-1, MaxRows)
	}
	rows := make([]map[string]any, 0, len(recs)-1)
	for rowIndex, rec := range recs[1:] {
		if len(rec) > len(headers) {
			return nil, nil, fmt.Errorf("row %d has %d fields, header has %d", rowIndex+2, len(rec), len(headers))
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
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var rows []map[string]any
	if err := dec.Decode(&rows); err != nil {
		return nil, nil, fmt.Errorf("expected a JSON array of objects: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, nil, fmt.Errorf("expected a JSON array of objects: trailing data")
	}
	for i, row := range rows {
		exact, err := exactJSONValue(row)
		if err != nil {
			return nil, nil, fmt.Errorf("row %d: %w", i+1, err)
		}
		rows[i] = exact.(map[string]any)
	}
	if len(rows) > MaxRows {
		return nil, nil, fmt.Errorf("too many rows (%d > %d)", len(rows), MaxRows)
	}
	headers := normalizeHeaders(rows, nil)
	if len(headers) > MaxColumns {
		return nil, nil, fmt.Errorf("too many columns (%d > %d)", len(headers), MaxColumns)
	}
	return rows, headers, nil
}

// exactJSONValue turns decoded JSON numbers into float64 only when writing
// them back produces the same value. Other numbers would be silently rounded.
func exactJSONValue(v any) (any, error) {
	switch v := v.(type) {
	case json.Number:
		raw := string(v)
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("number %s is out of range", raw)
		}
		written, err := json.Marshal(f)
		if err != nil {
			return nil, err
		}
		original, ok1 := new(big.Rat).SetString(raw)
		roundTrip, ok2 := new(big.Rat).SetString(string(written))
		if !ok1 || !ok2 || original.Cmp(roundTrip) != 0 {
			return nil, fmt.Errorf("number %s cannot be represented exactly; store it as a string", raw)
		}
		return f, nil
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			exact, err := exactJSONValue(item)
			if err != nil {
				return nil, err
			}
			out[i] = exact
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			exact, err := exactJSONValue(item)
			if err != nil {
				return nil, err
			}
			out[k] = exact
		}
		return out, nil
	default:
		return v, nil
	}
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

func parseMarkdownTasks(raw []byte) ([]map[string]any, []string, error) {
	headers := []string{"text", "done"}
	rows := []map[string]any{}
	for line, mark := range markdownLines(raw) {
		if mark < 0 {
			continue
		}
		if len(rows) >= MaxRows {
			return nil, nil, fmt.Errorf("too many rows (limit %d)", MaxRows)
		}
		rows = append(rows, map[string]any{"text": strings.TrimSpace(line[mark+3:]), "done": line[mark] != ' '})
	}
	return rows, headers, nil
}

// markdownLines also reports the position of a task's checkbox, if any.
func markdownLines(raw []byte) iter.Seq2[string, int] {
	return func(yield func(string, int) bool) {
		var fence byte
		var fenceLen int
		for line := range strings.Lines(string(raw)) {
			content := strings.TrimLeftFunc(line, unicode.IsSpace)
			mark := -1
			if strings.HasPrefix(content, "```") || strings.HasPrefix(content, "~~~") {
				n := 3
				for n < len(content) && content[n] == content[0] {
					n++
				}
				if fence == 0 {
					fence, fenceLen = content[0], n
				} else if content[0] == fence && n >= fenceLen && strings.TrimSpace(content[n:]) == "" {
					fence = 0
				}
			} else if fence == 0 && len(content) >= 6 && (content[0] == '-' || content[0] == '*') &&
				content[1:3] == " [" && content[4:6] == "] " && strings.ContainsRune(" xX", rune(content[3])) {
				mark = len(line) - len(content) + 3
			}
			if !yield(line, mark) {
				return
			}
		}
	}
}

func updateMarkdownTasks(raw []byte, rows []map[string]any) ([]byte, error) {
	// Reuse the document's task positions, indentation, bullets, and spacing.
	// Keep its non-task lines byte-for-byte.
	var b strings.Builder
	index := 0
	for line, mark := range markdownLines(raw) {
		if mark < 0 {
			b.WriteString(line)
			continue
		}
		if index >= len(rows) {
			continue
		}
		text, checked, err := markdownRow(rows[index])
		if err != nil {
			return nil, err
		}
		index++
		if checked == 'x' && line[mark] == 'X' {
			checked = 'X'
		}
		b.WriteString(line[:mark])
		b.WriteByte(checked)
		tail := line[mark+3:]
		if text == strings.TrimSpace(tail) {
			b.WriteString(line[mark+1:])
			continue
		}
		b.WriteString(line[mark+1 : mark+3])
		body := strings.TrimLeftFunc(tail, unicode.IsSpace)
		if body == "" {
			b.WriteString(text)
			b.WriteString(tail)
			continue
		}
		b.WriteString(tail[:len(tail)-len(body)])
		b.WriteString(text)
		b.WriteString(body[len(strings.TrimRightFunc(body, unicode.IsSpace)):])
	}
	newline := "\n"
	if bytes.Contains(raw, []byte("\r\n")) {
		newline = "\r\n"
	}
	for _, row := range rows[index:] {
		text, checked, err := markdownRow(row)
		if err != nil {
			return nil, err
		}
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteString(newline)
		}
		fmt.Fprintf(&b, "- [%c] %s%s", checked, text, newline)
	}
	return []byte(b.String()), nil
}

func markdownRow(row map[string]any) (text string, mark byte, err error) {
	if v := row["text"]; v != nil {
		text = strings.TrimSpace(fmt.Sprint(v))
	}
	if strings.ContainsAny(text, "\r\n") {
		return "", 0, errors.New("task text must fit on one line in Markdown")
	}
	mark = ' '
	switch v := row["done"].(type) {
	case bool:
		if v {
			mark = 'x'
		}
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "x", "1", "yes":
			mark = 'x'
		}
	}
	return text, mark, nil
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

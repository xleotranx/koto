// Package store persists Koto actions and FTS5-searchable run history in SQLite.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"koto/internal/contract/proactive"

	_ "modernc.org/sqlite"
)

const currentSchemaVersion = 4

// HistoryEntry records one completed proactive action run.
type HistoryEntry struct {
	ID         string               `json:"id"`
	CreatedAt  int64                `json:"created_at"`
	ActionID   string               `json:"action_id"`
	ActionName string               `json:"action_name"`
	Kind       proactive.ActionKind `json:"kind"`
	SourceApp  string               `json:"source_app"`
	InputText  string               `json:"input_text"`
	OutputText string               `json:"output_text"`
	Model      string               `json:"model"`
	ElapsedMs  int                  `json:"elapsed_ms"`
	Starred    bool                 `json:"starred"`
}

// Store wraps a pure-Go SQLite database for Koto actions and history.
type Store struct {
	db *sql.DB
}

// Open opens or initializes the SQLite database at path (":memory:" for tests).
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		path = ":memory:"
	}
	// Each pooled connection needs these, so they go in the DSN.
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-16000)")
	if err != nil {
		return nil, fmt.Errorf("store open: %w", err)
	}
	if path == ":memory:" {
		db.SetMaxOpenConns(1)
	}
	s := &Store{db: db}
	if err := s.init(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying database.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) init() error {
	if _, err := s.db.Exec(`PRAGMA journal_mode = WAL`); err != nil {
		return fmt.Errorf("store journal mode: %w", err)
	}

	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("store user_version: %w", err)
	}
	if version > currentSchemaVersion {
		return fmt.Errorf("unsupported schema version %d (max %d)", version, currentSchemaVersion)
	}
	if version < 1 {
		if err := s.migrateV1(); err != nil {
			return err
		}
	}
	if version < 2 {
		if err := s.migrateV2(); err != nil {
			return err
		}
	}
	if version < 3 {
		if err := s.migrateV3(); err != nil {
			return err
		}
	}
	if version < 4 {
		if err := s.migrateV4(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) migrateV3() error {
	stmts := []string{
		`CREATE INDEX IF NOT EXISTS idx_history_action_created ON history(action_id, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_history_starred_created ON history(starred, created_at DESC)`,
		`PRAGMA user_version = 3`,
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v3: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Store) migrateV1() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS actions (
			id TEXT PRIMARY KEY,
			preset_id TEXT NOT NULL DEFAULT '',
			sort_order INTEGER NOT NULL DEFAULT 0,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			category TEXT NOT NULL DEFAULT 'Custom',
			icon TEXT NOT NULL DEFAULT 'sparkles',
			kind TEXT NOT NULL DEFAULT 'ai',
			prompt TEXT NOT NULL DEFAULT '',
			output_mode TEXT NOT NULL DEFAULT 'show',
			pinned INTEGER NOT NULL DEFAULT 0,
			shortcut INTEGER NOT NULL DEFAULT 0,
			model_override TEXT NOT NULL DEFAULT '',
			app_boost TEXT NOT NULL DEFAULT '[]',
			usage_count INTEGER NOT NULL DEFAULT 0,
			last_used_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS history (
			id TEXT PRIMARY KEY,
			created_at INTEGER NOT NULL,
			action_id TEXT NOT NULL DEFAULT '',
			action_name TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL DEFAULT 'ai',
			source_app TEXT NOT NULL DEFAULT '',
			input_text TEXT NOT NULL DEFAULT '',
			output_text TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			elapsed_ms INTEGER NOT NULL DEFAULT 0,
			starred INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS idx_history_created ON history(created_at DESC)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS history_fts USING fts5(
			action_name, input_text, output_text,
			content='history', content_rowid='rowid'
		)`,
		`CREATE TRIGGER IF NOT EXISTS history_ai AFTER INSERT ON history BEGIN
			INSERT INTO history_fts(rowid, action_name, input_text, output_text)
			VALUES (new.rowid, new.action_name, new.input_text, new.output_text);
		END`,
		`CREATE TRIGGER IF NOT EXISTS history_ad AFTER DELETE ON history BEGIN
			INSERT INTO history_fts(history_fts, rowid, action_name, input_text, output_text)
			VALUES ('delete', old.rowid, old.action_name, old.input_text, old.output_text);
		END`,
		`CREATE TRIGGER IF NOT EXISTS history_au AFTER UPDATE ON history BEGIN
			INSERT INTO history_fts(history_fts, rowid, action_name, input_text, output_text)
			VALUES ('delete', old.rowid, old.action_name, old.input_text, old.output_text);
			INSERT INTO history_fts(rowid, action_name, input_text, output_text)
			VALUES (new.rowid, new.action_name, new.input_text, new.output_text);
		END`,
		`PRAGMA user_version = 1`,
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v1: %w", err)
		}
	}
	return tx.Commit()
}

// SeedPresets inserts any preset IDs not yet present without overwriting existing rows.
func (s *Store) SeedPresets(presets []proactive.Action) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	existing := make(map[string]struct{}, len(presets))
	rows, err := tx.Query(`SELECT id FROM actions`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		existing[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	var maxOrder sql.NullInt64
	if err := tx.QueryRow(`SELECT MAX(sort_order) FROM actions`).Scan(&maxOrder); err != nil {
		return err
	}
	nextOrder := int(maxOrder.Int64) + 1
	if !maxOrder.Valid {
		nextOrder = 0
	}

	var stmt *sql.Stmt
	for _, a := range presets {
		if _, ok := existing[a.ID]; ok {
			continue
		}
		if stmt == nil {
			stmt, err = tx.Prepare(`
				INSERT INTO actions (
					id, preset_id, sort_order, name, description, category, icon, kind, prompt,
					output_mode, pinned,
					model_override, usage_count, last_used_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(id) DO UPDATE SET
					preset_id = excluded.preset_id,
					name = excluded.name,
					description = excluded.description,
					category = excluded.category,
					icon = excluded.icon,
					kind = excluded.kind,
					prompt = excluded.prompt,
					output_mode = excluded.output_mode,
					pinned = excluded.pinned,
					model_override = excluded.model_override`)
			if err != nil {
				return err
			}
			defer func() { _ = stmt.Close() }()
		}
		kind := a.Kind
		if kind == "" {
			kind = proactive.ActionAI
		}
		mode := a.OutputMode
		if mode == "" {
			mode = proactive.OutputShow
		}
		cat := a.Category
		if cat == "" {
			cat = "Custom"
		}
		icon := a.Icon
		if icon == "" {
			icon = "sparkles"
		}
		if _, err := stmt.Exec(
			a.ID, a.PresetID, nextOrder, a.Name, a.Description, cat, icon, string(kind), a.Prompt,
			string(mode), boolInt(a.Pinned),
			a.ModelOverride, a.UsageCount, a.LastUsedAt,
		); err != nil {
			return err
		}
		nextOrder++
	}
	return tx.Commit()
}

// ListActions returns all saved actions ordered by sort_order, then name.
func (s *Store) ListActions() ([]proactive.Action, error) {
	rows, err := s.db.Query(`
		SELECT id, preset_id, name, description, category, icon, kind, prompt,
		       output_mode, pinned,
		       model_override, usage_count, last_used_at
		FROM actions
		ORDER BY sort_order ASC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []proactive.Action
	for rows.Next() {
		var (
			a          proactive.Action
			kind       string
			outputMode string
			pinned     int
		)
		if err := rows.Scan(
			&a.ID, &a.PresetID, &a.Name, &a.Description, &a.Category, &a.Icon, &kind, &a.Prompt,
			&outputMode, &pinned,
			&a.ModelOverride, &a.UsageCount, &a.LastUsedAt,
		); err != nil {
			return nil, err
		}
		a.Kind = proactive.ActionKind(kind)
		a.OutputMode = proactive.OutputMode(outputMode)
		a.Pinned = pinned != 0
		out = append(out, a)
	}
	return out, rows.Err()
}

// SaveAction inserts or updates an action, preserving its sort_order if it already exists.
func (s *Store) SaveAction(a proactive.Action) error {
	if strings.TrimSpace(a.ID) == "" || strings.TrimSpace(a.Name) == "" {
		return errors.New("action ID and name are required")
	}
	var order int
	err := s.db.QueryRow(`SELECT sort_order FROM actions WHERE id = ?`, a.ID).Scan(&order)
	if errors.Is(err, sql.ErrNoRows) {
		var maxOrder sql.NullInt64
		if err := s.db.QueryRow(`SELECT MAX(sort_order) FROM actions`).Scan(&maxOrder); err != nil {
			return err
		}
		if maxOrder.Valid {
			order = int(maxOrder.Int64) + 1
		}
	} else if err != nil {
		return err
	}
	return s.upsertAction(a, order)
}

func (s *Store) upsertAction(a proactive.Action, order int) error {
	if a.Kind == "" {
		a.Kind = proactive.ActionAI
	}
	if a.OutputMode == "" {
		a.OutputMode = proactive.OutputShow
	}
	if a.Category == "" {
		a.Category = "Custom"
	}
	if a.Icon == "" {
		a.Icon = "sparkles"
	}
	_, err := s.db.Exec(`
		INSERT INTO actions (
			id, preset_id, sort_order, name, description, category, icon, kind, prompt,
			output_mode, pinned,
			model_override, usage_count, last_used_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			preset_id = excluded.preset_id,
			name = excluded.name,
			description = excluded.description,
			category = excluded.category,
			icon = excluded.icon,
			kind = excluded.kind,
			prompt = excluded.prompt,
			output_mode = excluded.output_mode,
			pinned = excluded.pinned,
			model_override = excluded.model_override`,
		a.ID, a.PresetID, order, a.Name, a.Description, a.Category, a.Icon, string(a.Kind), a.Prompt,
		string(a.OutputMode), boolInt(a.Pinned),
		a.ModelOverride, a.UsageCount, a.LastUsedAt,
	)
	return err
}

// DeleteAction removes an action by ID.
func (s *Store) DeleteAction(id string) error {
	_, err := s.db.Exec(`DELETE FROM actions WHERE id = ?`, id)
	return err
}

// ReorderActions updates sort_order for each action ID in orderedIDs.
func (s *Store) ReorderActions(orderedIDs []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for i, id := range orderedIDs {
		if _, err := tx.Exec(`UPDATE actions SET sort_order = ? WHERE id = ?`, i, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RecordUsage increments usage_count and updates last_used_at for an action.
func (s *Store) RecordUsage(id string) error {
	_, err := s.db.Exec(`UPDATE actions SET usage_count = usage_count + 1, last_used_at = ? WHERE id = ?`, time.Now().Unix(), id)
	return err
}

// ResetPreset restores a preset action to its factory definition while keeping its sort_order.
func (s *Store) ResetPreset(def proactive.Action) error {
	return s.SaveAction(def)
}

var historySeq atomic.Uint64

// AddHistory inserts a history entry and trims history beyond 1000 unstarred entries.
func (s *Store) AddHistory(e HistoryEntry) error {
	if e.ID == "" {
		e.ID = fmt.Sprintf("h-%d-%d", time.Now().UnixNano(), historySeq.Add(1))
	}
	if e.CreatedAt == 0 {
		e.CreatedAt = time.Now().UnixMilli()
	}
	if e.Kind == "" {
		e.Kind = proactive.ActionAI
	}
	_, err := s.db.Exec(`
		INSERT INTO history (
			id, created_at, action_id, action_name, kind, source_app,
			input_text, output_text, model, elapsed_ms, starred
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.CreatedAt, e.ActionID, e.ActionName, string(e.Kind), e.SourceApp,
		e.InputText, e.OutputText, e.Model, e.ElapsedMs, boolInt(e.Starred),
	)
	if err != nil {
		return err
	}
	// Fast indexed check: only run the prune DELETE when there are > 1000 unstarred rows.
	var one int
	if err := s.db.QueryRow(`SELECT 1 FROM history WHERE starred = 0 ORDER BY created_at DESC, rowid DESC LIMIT 1 OFFSET 1000`).Scan(&one); err == nil {
		_, _ = s.db.Exec(`
			DELETE FROM history WHERE starred = 0 AND id NOT IN (
				SELECT id FROM history WHERE starred = 0 ORDER BY created_at DESC, rowid DESC LIMIT 1000
			)`)
	}
	return nil
}

// SearchHistory queries history entries with optional FTS5 query, action ID, and starred filter.
func (s *Store) SearchHistory(query, actionID string, starredOnly bool, limit int) ([]HistoryEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	q := strings.TrimSpace(query)
	var (
		args  []any
		where []string
	)
	from := `history h`
	if q != "" {
		ftsQuery := buildFTSQuery(q)
		if ftsQuery != "" {
			from = `history h JOIN history_fts f ON h.rowid = f.rowid`
			where = append(where, `history_fts MATCH ?`)
			args = append(args, ftsQuery)
		}
	}
	if actionID != "" {
		where = append(where, `h.action_id = ?`)
		args = append(args, actionID)
	}
	if starredOnly {
		where = append(where, `h.starred = 1`)
	}
	sqlStr := `SELECT h.id, h.created_at, h.action_id, h.action_name, h.kind, h.source_app,
		h.input_text, h.output_text, h.model, h.elapsed_ms, h.starred
		FROM ` + from
	if len(where) > 0 {
		sqlStr += ` WHERE ` + strings.Join(where, ` AND `)
	}
	sqlStr += ` ORDER BY h.created_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []HistoryEntry
	for rows.Next() {
		var (
			e       HistoryEntry
			kind    string
			starred int
		)
		if err := rows.Scan(
			&e.ID, &e.CreatedAt, &e.ActionID, &e.ActionName, &kind, &e.SourceApp,
			&e.InputText, &e.OutputText, &e.Model, &e.ElapsedMs, &starred,
		); err != nil {
			return nil, err
		}
		e.Kind = proactive.ActionKind(kind)
		e.Starred = starred != 0
		out = append(out, e)
	}
	return out, rows.Err()
}

// HistoryAction is an action with entries in the history.
type HistoryAction struct {
	ID   string
	Name string // as of its latest run
}

// HistoryActions returns the actions the history holds entries of.
func (s *Store) HistoryActions() ([]HistoryAction, error) {
	rows, err := s.db.Query(`
		SELECT action_id, action_name, MAX(created_at) FROM history
		WHERE action_id != '' GROUP BY action_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []HistoryAction
	for rows.Next() {
		var (
			a      HistoryAction
			latest int64
		)
		if err := rows.Scan(&a.ID, &a.Name, &latest); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ToggleStar toggles the starred flag for a history entry.
func (s *Store) ToggleStar(id string) (bool, error) {
	var starred int
	if err := s.db.QueryRow(`UPDATE history SET starred = 1 - starred WHERE id = ? RETURNING starred`, id).Scan(&starred); err != nil {
		return false, err
	}
	return starred != 0, nil
}

// DeleteHistory deletes one history entry.
func (s *Store) DeleteHistory(id string) error {
	_, err := s.db.Exec(`DELETE FROM history WHERE id = ?`, id)
	return err
}

// ClearHistory deletes all unstarred history entries (or all entries if includeStarred is true).
func (s *Store) ClearHistory(includeStarred bool) error {
	if includeStarred {
		_, err := s.db.Exec(`DELETE FROM history`)
		return err
	}
	_, err := s.db.Exec(`DELETE FROM history WHERE starred = 0`)
	return err
}

func buildFTSQuery(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	var parts []string
	for _, f := range fields {
		clean := strings.ReplaceAll(f, `"`, `""`)
		if clean != "" {
			parts = append(parts, `"`+clean+`"*`)
		}
	}
	return strings.Join(parts, " ")
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

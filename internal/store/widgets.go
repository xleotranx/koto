package store

import (
	"fmt"

	"koto/internal/contract/proactive"
)

// Widget is a Magic Ink widget the user pinned to the desktop.
type Widget struct {
	ID       string
	Title    string
	Source   string // the widget as the model wrote it
	Input    string // the text it was made from
	State    string // what it keeps in localStorage or OpenUI state, as a JSON object, or ""
	Format   string // "openui" or "html"; "" is treated as "html" for legacy rows
	Folder   string // optional bound local folder path
	DataFile string // optional bound CSV/TSV/JSON/Markdown file path
	Watch    bool   // auto-refresh when bound folder or data file changes
	Bounds   proactive.DesktopBounds
	Floating bool // above other windows instead of behind them
}

func (s *Store) migrateV2() error {
	_, err := s.db.Exec(`
		BEGIN;
		CREATE TABLE IF NOT EXISTS widgets (
			seq INTEGER PRIMARY KEY,
			id TEXT NOT NULL UNIQUE,
			title TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL,
			input_text TEXT NOT NULL DEFAULT '',
			state TEXT NOT NULL DEFAULT '',
			x INTEGER NOT NULL, y INTEGER NOT NULL,
			w INTEGER NOT NULL, h INTEGER NOT NULL,
			floating INTEGER NOT NULL DEFAULT 0
		);
		PRAGMA user_version = 2;
		COMMIT`)
	if err != nil {
		return fmt.Errorf("migrate v2: %w", err)
	}
	return nil
}

func (s *Store) migrateV4() error {
	stmts := []string{
		`ALTER TABLE widgets ADD COLUMN format TEXT NOT NULL DEFAULT 'html'`,
		`ALTER TABLE widgets ADD COLUMN folder TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE widgets ADD COLUMN data_file TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE widgets ADD COLUMN watch INTEGER NOT NULL DEFAULT 0`,
		`PRAGMA user_version = 4`,
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v4: %w", err)
		}
	}
	return tx.Commit()
}

// ListWidgets returns the pinned widgets, the first pinned first.
func (s *Store) ListWidgets() ([]Widget, error) {
	rows, err := s.db.Query(`SELECT id, title, source, input_text, state, format, folder, data_file, watch, x, y, w, h, floating FROM widgets ORDER BY seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Widget
	for rows.Next() {
		var w Widget
		b := &w.Bounds
		if err := rows.Scan(&w.ID, &w.Title, &w.Source, &w.Input, &w.State, &w.Format, &w.Folder, &w.DataFile, &w.Watch, &b.X, &b.Y, &b.W, &b.H, &w.Floating); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// SaveWidget adds w, or replaces the widget with its ID.
func (s *Store) SaveWidget(w Widget) error {
	format := w.Format
	if format == "" {
		format = "html"
	}
	_, err := s.db.Exec(`
		INSERT INTO widgets (id, title, source, input_text, state, format, folder, data_file, watch, x, y, w, h, floating)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET title = excluded.title, source = excluded.source,
			input_text = excluded.input_text, state = excluded.state,
			format = excluded.format, folder = excluded.folder, data_file = excluded.data_file, watch = excluded.watch,
			x = excluded.x, y = excluded.y, w = excluded.w, h = excluded.h, floating = excluded.floating`,
		w.ID, w.Title, w.Source, w.Input, w.State, format, w.Folder, w.DataFile, boolInt(w.Watch), w.Bounds.X, w.Bounds.Y, w.Bounds.W, w.Bounds.H, boolInt(w.Floating))
	return err
}

// DeleteWidget deletes the widget with id.
func (s *Store) DeleteWidget(id string) error {
	_, err := s.db.Exec(`DELETE FROM widgets WHERE id = ?`, id)
	return err
}

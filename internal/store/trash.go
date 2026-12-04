// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"
)

// Papierkorb: Gelöschte Einträge bleiben mit gesetztem deleted_at stehen und
// lassen sich wiederherstellen oder endgültig löschen.
//
// Endgültig löschen entfernt die Zeile. Ausnahme: Einträge, deren Löschung
// noch zu Google übertragen werden muss (dirty = 1 und remote_id gesetzt).
// Sie bekommen in deleted_at die Vorsilbe "purged:", verschwinden damit aus
// dem Papierkorb und werden entfernt, sobald der Abgleich die Löschung
// übertragen hat (dirty = 0).

const purgedPrefix = "purged:"

// TrashKinds sind die Arten im Papierkorb.
var TrashKinds = []string{"calendar", "todo", "addresses", "notes", "planner", "anniversaries", "calls", "register"}

var trashTables = map[string]string{
	"calendar": "events", "todo": "tasks", "addresses": "contacts", "notes": "notes",
	"planner": "planner_entries", "anniversaries": "anniversaries", "calls": "calls",
}

// syncTables werden mit Google abgeglichen.
var syncTables = map[string]bool{"events": true, "tasks": true, "contacts": true}

// TrashItem ist ein Eintrag im Papierkorb.
type TrashItem struct {
	Kind         string    `json:"kind"`
	ID           int64     `json:"id"`
	Title        string    `json:"title"`
	Detail       string    `json:"detail,omitempty"` // Datum, Firma, Anzahl …
	DeletedAt    time.Time `json:"deletedAt"`
	RegisterID   int64     `json:"registerId,omitempty"`
	RegisterName string    `json:"registerName,omitempty"`
	Synced       bool      `json:"synced"` // war bei Google; Wiederherstellen legt ihn dort wieder an
}

// trashSelect liefert je Art: Titel, Detail, Synced.
var trashSelect = map[string]string{
	"calendar":      `t.title, t.starts_at, t.remote_id <> ''`,
	"todo":          `t.title, COALESCE(t.due_date, ''), t.remote_id <> ''`,
	"addresses":     `CASE WHEN t.display_name <> '' THEN t.display_name ELSE TRIM(t.given_name || ' ' || t.family_name) END, t.organization, t.remote_id <> ''`,
	"notes":         `t.title, '', 0`,
	"planner":       `t.title, t.first_day, 0`,
	"anniversaries": `t.title, printf('%02d-%02d', t.month, t.day), 0`,
	"calls":         `CASE WHEN t.person <> '' THEN t.person ELSE t.phone END, t.call_at, 0`,
}

// ListTrash liefert den Inhalt des Papierkorbs, zuletzt Gelöschtes zuerst.
// Einträge eines gelöschten Registers erscheinen nicht einzeln, sondern über
// das Register.
func (s *Store) ListTrash(ctx context.Context, userID int64, limit int) ([]TrashItem, error) {
	if err := s.cleanupPurged(ctx, userID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	var out []TrashItem
	for _, kind := range TrashKinds {
		var q string
		if kind == "register" {
			q = `SELECT r.id, r.name, (SELECT COUNT(*) FROM (` + registerItemsCount + `)), 0, r.deleted_at, 0, ''
			       FROM registers r WHERE r.user_id = ? AND r.deleted_at IS NOT NULL`
		} else {
			table := trashTables[kind]
			reg := `0, ''`
			join := ""
			if kind != "calendar" {
				reg = `COALESCE(t.register_id, 0), COALESCE(r.name, '')`
				join = ` LEFT JOIN registers r ON r.id = t.register_id`
			}
			q = `SELECT t.id, ` + trashSelect[kind] + `, t.deleted_at, ` + reg + `
			       FROM ` + table + ` t` + join + `
			      WHERE t.user_id = ? AND t.deleted_at IS NOT NULL AND t.deleted_at NOT LIKE 'purged:%'`
			if kind == "calendar" {
				q += ` AND t.series_remote_id = ''` // abgesagte Einzeltermine einer Serie gehören zur Serie
			} else {
				q += ` AND (t.register_id IS NULL OR r.deleted_at IS NULL)`
			}
		}
		q += ` ORDER BY 5 DESC LIMIT ?`
		rows, err := s.DB.QueryContext(ctx, q, userID, limit)
		if err != nil {
			return nil, fmt.Errorf("Papierkorb lesen (%s): %w", kind, err)
		}
		for rows.Next() {
			it := TrashItem{Kind: kind}
			var deleted string
			var detail any
			if err := rows.Scan(&it.ID, &it.Title, &detail, &it.Synced, &deleted, &it.RegisterID, &it.RegisterName); err != nil {
				rows.Close()
				return nil, err
			}
			it.Detail = fmt.Sprint(detail)
			if kind == "register" && it.Detail == "0" {
				it.Detail = ""
			}
			it.DeletedAt, _ = parseTime(deleted)
			out = append(out, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	// Alle Arten zusammen: zuletzt Gelöschtes zuerst.
	sortTrash(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// registerItemsCount zählt die Einträge, die mit dem Register gelöscht wurden.
const registerItemsCount = `
	SELECT id FROM tasks WHERE register_id = r.id AND deleted_at = r.deleted_at
	UNION ALL SELECT id FROM contacts WHERE register_id = r.id AND deleted_at = r.deleted_at
	UNION ALL SELECT id FROM notes WHERE register_id = r.id AND deleted_at = r.deleted_at
	UNION ALL SELECT id FROM planner_entries WHERE register_id = r.id AND deleted_at = r.deleted_at
	UNION ALL SELECT id FROM anniversaries WHERE register_id = r.id AND deleted_at = r.deleted_at
	UNION ALL SELECT id FROM calls WHERE register_id = r.id AND deleted_at = r.deleted_at`

func sortTrash(items []TrashItem) {
	sort.SliceStable(items, func(i, j int) bool { return items[i].DeletedAt.After(items[j].DeletedAt) })
}

// cleanupPurged entfernt endgültig gelöschte Einträge, deren Löschung bei
// Google inzwischen übertragen ist.
func (s *Store) cleanupPurged(ctx context.Context, userID int64) error {
	for t := range syncTables {
		if _, err := s.DB.ExecContext(ctx,
			`DELETE FROM `+t+` WHERE user_id = ? AND deleted_at LIKE 'purged:%' AND dirty = 0`, userID); err != nil {
			return err
		}
	}
	return nil
}

// RestoreTrash holt einen Eintrag (oder ein Register samt seiner mitgelöschten
// Einträge) aus dem Papierkorb zurück.
func (s *Store) RestoreTrash(ctx context.Context, userID int64, kind string, id int64) error {
	now := formatTime(time.Now())
	if kind == "register" {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var deleted, rkind string
		if err := tx.QueryRowContext(ctx, `SELECT deleted_at, kind FROM registers WHERE id = ? AND user_id = ? AND deleted_at IS NOT NULL`,
			id, userID).Scan(&deleted, &rkind); err != nil {
			return notFound(err)
		}
		if t := registerTables[rkind]; t != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE `+t+` SET deleted_at = NULL, updated_at = ? WHERE register_id = ? AND deleted_at = ?`,
				now, id, deleted); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE registers SET deleted_at = NULL WHERE id = ?`, id); err != nil {
			return err
		}
		return tx.Commit()
	}
	table, ok := trashTables[kind]
	if !ok {
		return &ValidationError{"kind", "unbekannte Art"}
	}
	if kind == "calendar" {
		var cal string
		if err := s.DB.QueryRowContext(ctx, `SELECT calendar_id FROM events WHERE id = ? AND user_id = ?`, id, userID).Scan(&cal); err != nil {
			return notFound(err)
		}
		if err := s.checkCalendarWritable(ctx, userID, cal); err != nil {
			return err
		}
	}
	set := `deleted_at = NULL, updated_at = ?`
	if syncTables[table] {
		// Schon bei Google gelöscht → dort neu anlegen; sonst einfach weiter abgleichen.
		set += `, remote_id = CASE WHEN dirty = 0 THEN '' ELSE remote_id END,
		          remote_etag = CASE WHEN dirty = 0 THEN '' ELSE remote_etag END, dirty = 1`
	}
	q := `UPDATE ` + table + ` SET ` + set + ` WHERE id = ? AND user_id = ? AND deleted_at IS NOT NULL AND deleted_at NOT LIKE 'purged:%'`
	if kind != "calendar" {
		// Einträge eines gelöschten Registers kommen nur mit dem Register zurück.
		q += ` AND (register_id IS NULL OR register_id IN (SELECT id FROM registers WHERE deleted_at IS NULL))`
	}
	res, err := s.DB.ExecContext(ctx, q, now, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PurgeTrash löscht einen Eintrag aus dem Papierkorb endgültig.
func (s *Store) PurgeTrash(ctx context.Context, userID int64, kind string, id int64) error {
	if kind == "register" {
		res, err := s.DB.ExecContext(ctx, `DELETE FROM registers WHERE id = ? AND user_id = ? AND deleted_at IS NOT NULL AND is_default = 0`, id, userID)
		return affected(res, err)
	}
	table, ok := trashTables[kind]
	if !ok {
		return &ValidationError{"kind", "unbekannte Art"}
	}
	where := ` WHERE id = ? AND user_id = ? AND deleted_at IS NOT NULL AND deleted_at NOT LIKE 'purged:%'`
	if syncTables[table] {
		res, err := s.DB.ExecContext(ctx, `UPDATE `+table+` SET deleted_at = 'purged:' || deleted_at`+where+` AND dirty = 1 AND remote_id <> ''`, id, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return nil
		}
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM `+table+where, id, userID)
	return affected(res, err)
}

// EmptyTrash leert den Papierkorb und liefert die Zahl der entfernten Einträge
// (Register zählen einzeln, ihre Einträge nicht).
func (s *Store) EmptyTrash(ctx context.Context, userID int64) (int, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	total := 0
	count := func(q string, args ...any) error {
		res, err := tx.ExecContext(ctx, q, args...)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		total += int(n)
		return nil
	}
	// Zuerst gelöschte Register samt Inhalt (über ON DELETE CASCADE).
	if err := count(`DELETE FROM registers WHERE user_id = ? AND deleted_at IS NOT NULL AND is_default = 0`, userID); err != nil {
		return 0, err
	}
	for _, kind := range TrashKinds {
		table := trashTables[kind]
		if table == "" {
			continue
		}
		base := ` WHERE user_id = ? AND deleted_at IS NOT NULL AND deleted_at NOT LIKE 'purged:%'`
		if kind == "calendar" {
			base += ` AND series_remote_id = ''`
		}
		if syncTables[table] {
			if err := count(`UPDATE `+table+` SET deleted_at = 'purged:' || deleted_at`+base+` AND dirty = 1 AND remote_id <> ''`, userID); err != nil {
				return 0, err
			}
		}
		if err := count(`DELETE FROM `+table+base, userID); err != nil {
			return 0, err
		}
	}
	return total, tx.Commit()
}

func affected(res interface{ RowsAffected() (int64, error) }, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

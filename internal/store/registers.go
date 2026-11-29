// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Registertypen in der Standardreihenfolge.
var RegisterKinds = []string{"calendar", "todo", "addresses", "notes", "planner", "anniversaries", "calls"}

// Typen, von denen der Benutzer weitere Register anlegen kann. Der Kalender
// bleibt einmalig; mehrere Kalender kommen über Google.
var customKinds = map[string]bool{"todo": true, "addresses": true, "notes": true, "planner": true, "anniversaries": true, "calls": true}

// Register ist eine Lasche im Ringbuch.
type Register struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`  // leer: Name aus der Sprachdatei
	Color    string `json:"color"` // leer, Planerfarbe (red, orange, …) oder #rrggbb
	Position int    `json:"position"`
	Default  bool   `json:"default"`
}

func validColor(c string) bool {
	if c == "" || reHexColor.MatchString(c) {
		return true
	}
	for _, p := range PlannerColors {
		if c == p {
			return true
		}
	}
	return false
}

func (r *Register) normalize() error {
	r.Name = strings.TrimSpace(r.Name)
	if utf8.RuneCountInString(r.Name) > 60 {
		return &ValidationError{"name", "höchstens 60 Zeichen"}
	}
	if !validColor(r.Color) {
		return &ValidationError{"color", "unbekannte Farbe"}
	}
	return nil
}

const registerColumns = `id, kind, name, color, position, is_default`

func scanRegister(row interface{ Scan(...any) error }) (*Register, error) {
	var r Register
	if err := row.Scan(&r.ID, &r.Kind, &r.Name, &r.Color, &r.Position, &r.Default); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &r, nil
}

// EnsureDefaultRegisters legt fehlende Standardregister an (einmal je Typ).
func (s *Store) EnsureDefaultRegisters(ctx context.Context, userID int64) error {
	for i, k := range RegisterKinds {
		if _, err := s.DB.ExecContext(ctx,
			`INSERT INTO registers (user_id, kind, position, is_default) VALUES (?, ?, ?, 1)
			 ON CONFLICT DO NOTHING`, userID, k, i*10); err != nil {
			return fmt.Errorf("Standardregister %s: %w", k, err)
		}
	}
	return nil
}

// ListRegisters liefert die Register des Benutzers in ihrer Reihenfolge.
func (s *Store) ListRegisters(ctx context.Context, userID int64) ([]Register, error) {
	if err := s.EnsureDefaultRegisters(ctx, userID); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx,
		`SELECT `+registerColumns+` FROM registers WHERE user_id = ? AND deleted_at IS NULL ORDER BY position, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Register{}
	for rows.Next() {
		r, err := scanRegister(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// GetRegister liefert ein Register des Benutzers.
func (s *Store) GetRegister(ctx context.Context, userID, id int64) (*Register, error) {
	return scanRegister(s.DB.QueryRowContext(ctx,
		`SELECT `+registerColumns+` FROM registers WHERE id = ? AND user_id = ? AND deleted_at IS NULL`, id, userID))
}

// CreateRegister legt ein eigenes Register an; es kommt ans Ende.
func (s *Store) CreateRegister(ctx context.Context, userID int64, r Register) (*Register, error) {
	if err := r.normalize(); err != nil {
		return nil, err
	}
	if !customKinds[r.Kind] {
		return nil, &ValidationError{"kind", "von diesem Typ lassen sich keine weiteren Register anlegen"}
	}
	if r.Name == "" {
		return nil, &ValidationError{"name", "fehlt"}
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM registers WHERE user_id = ? AND deleted_at IS NULL`, userID).Scan(&n); err != nil {
		return nil, err
	}
	if n >= 40 {
		return nil, &ValidationError{"kind", "höchstens 40 Register"}
	}
	var pos int
	s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(position), 0) + 10 FROM registers WHERE user_id = ?`, userID).Scan(&pos)
	res, err := s.DB.ExecContext(ctx,
		`INSERT INTO registers (user_id, kind, name, color, position) VALUES (?, ?, ?, ?, ?)`,
		userID, r.Kind, r.Name, r.Color, pos)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetRegister(ctx, userID, id)
}

// UpdateRegister ändert Name und Farbe. Der Typ bleibt.
func (s *Store) UpdateRegister(ctx context.Context, userID int64, r Register) (*Register, error) {
	if err := r.normalize(); err != nil {
		return nil, err
	}
	cur, err := s.GetRegister(ctx, userID, r.ID)
	if err != nil {
		return nil, err
	}
	if !cur.Default && r.Name == "" {
		return nil, &ValidationError{"name", "fehlt"}
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE registers SET name = ?, color = ? WHERE id = ?`, r.Name, r.Color, r.ID); err != nil {
		return nil, err
	}
	return s.GetRegister(ctx, userID, r.ID)
}

// ReorderRegisters setzt die Reihenfolge der Laschen. ids muss alle Register enthalten.
func (s *Store) ReorderRegisters(ctx context.Context, userID int64, ids []int64) error {
	cur, err := s.ListRegisters(ctx, userID)
	if err != nil {
		return err
	}
	known := map[int64]bool{}
	for _, r := range cur {
		known[r.ID] = true
	}
	if len(ids) != len(cur) {
		return &ValidationError{"ids", "alle Register angeben"}
	}
	seen := map[int64]bool{}
	for _, id := range ids {
		if !known[id] || seen[id] {
			return &ValidationError{"ids", "unbekanntes oder doppeltes Register"}
		}
		seen[id] = true
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE registers SET position = ? WHERE id = ? AND user_id = ?`, i*10, id, userID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// registerTables sind die Tabellen der Einträge je Registertyp.
var registerTables = map[string]string{
	"todo": "tasks", "addresses": "contacts", "notes": "notes", "planner": "planner_entries",
	"anniversaries": "anniversaries", "calls": "calls",
}

// DeleteRegister löscht ein eigenes Register samt seiner Einträge (weich).
// Standardregister lassen sich nicht löschen.
func (s *Store) DeleteRegister(ctx context.Context, userID, id int64) error {
	r, err := s.GetRegister(ctx, userID, id)
	if err != nil {
		return err
	}
	if r.Default {
		return &ValidationError{"id", "Standardregister lassen sich nicht löschen"}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := formatTime(time.Now())
	if t := registerTables[r.Kind]; t != "" {
		if _, err := tx.ExecContext(ctx,
			`UPDATE `+t+` SET deleted_at = COALESCE(deleted_at, ?) WHERE user_id = ? AND register_id = ?`, now, userID, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE registers SET deleted_at = ? WHERE id = ?`, now, id); err != nil {
		return err
	}
	return tx.Commit()
}

// registerValue prüft, dass id ein Register des Benutzers vom Typ kind ist,
// und liefert den Wert für die Spalte register_id: NULL für das Standardregister.
func (s *Store) registerValue(ctx context.Context, userID int64, kind string, id int64) (any, error) {
	if id == 0 {
		return nil, nil
	}
	r, err := s.GetRegister(ctx, userID, id)
	if errors.Is(err, ErrNotFound) {
		return nil, &ValidationError{"registerId", "unbekanntes Register"}
	}
	if err != nil {
		return nil, err
	}
	if r.Kind != kind {
		return nil, &ValidationError{"registerId", "das Register hat einen anderen Typ"}
	}
	if r.Default {
		return nil, nil
	}
	return r.ID, nil
}

// registerClause liefert die Bedingung für Einträge eines Registers.
func (s *Store) registerClause(ctx context.Context, userID int64, kind string, id int64) (string, []any, error) {
	v, err := s.registerValue(ctx, userID, kind, id)
	if err != nil {
		return "", nil, err
	}
	if v == nil {
		return ` AND register_id IS NULL`, nil, nil
	}
	return ` AND register_id = ?`, []any{v}, nil
}

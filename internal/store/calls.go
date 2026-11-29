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

// Call ist ein Eintrag im Register „Anrufe“.
type Call struct {
	ID         int64     `json:"id"`
	At         time.Time `json:"at"`
	Person     string    `json:"person"`              // Name und/oder Firma
	ContactID  *int64    `json:"contactId,omitempty"` // Verknüpfung ins Adressbuch
	Phone      string    `json:"phone"`
	Status     string    `json:"status"` // planned, callback, done
	Notes      string    `json:"notes"`
	RegisterID int64     `json:"registerId,omitempty"` // 0 = Standardregister; nur beim Anlegen wirksam
	UpdatedAt  time.Time `json:"updatedAt"`
}

var callStatus = map[string]bool{"planned": true, "callback": true, "done": true}

func (c *Call) normalize() error {
	c.Person, c.Phone = strings.TrimSpace(c.Person), strings.TrimSpace(c.Phone)
	switch {
	case c.Person == "" && c.Phone == "" && strings.TrimSpace(c.Notes) == "":
		return &ValidationError{"person", "Name, Nummer oder Notiz fehlt"}
	case utf8.RuneCountInString(c.Person) > maxTitle:
		return &ValidationError{"person", "zu lang"}
	case utf8.RuneCountInString(c.Phone) > 100:
		return &ValidationError{"phone", "zu lang"}
	case utf8.RuneCountInString(c.Notes) > maxText:
		return &ValidationError{"notes", "zu lang"}
	case c.At.IsZero():
		return &ValidationError{"at", "Zeitpunkt fehlt"}
	}
	if c.Status == "" {
		c.Status = "planned"
	}
	if !callStatus[c.Status] {
		return &ValidationError{"status", "unbekannter Status"}
	}
	c.At = c.At.UTC().Truncate(time.Second)
	return nil
}

const callColumns = `id, call_at, person, contact_id, phone, status, notes, updated_at`

func scanCall(row interface{ Scan(...any) error }) (*Call, error) {
	var c Call
	var at, updated string
	var contact sql.NullInt64
	if err := row.Scan(&c.ID, &at, &c.Person, &contact, &c.Phone, &c.Status, &c.Notes, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	c.At, _ = parseTime(at)
	c.UpdatedAt, _ = parseTime(updated)
	if contact.Valid {
		v := contact.Int64
		c.ContactID = &v
	}
	return &c, nil
}

func (s *Store) checkContact(ctx context.Context, userID int64, id *int64) error {
	if id == nil {
		return nil
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM contacts WHERE id = ? AND user_id = ? AND deleted_at IS NULL`, *id, userID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return &ValidationError{"contactId", "unbekannter Kontakt"}
	}
	return nil
}

// ListCalls liefert die Anrufe eines Registers: offene (geplant, Rückruf)
// zuerst nach Zeitpunkt, dann erledigte, neueste zuerst.
func (s *Store) ListCalls(ctx context.Context, userID, registerID int64) ([]Call, error) {
	reg, regArgs, err := s.registerClause(ctx, userID, "calls", registerID)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx,
		`SELECT `+callColumns+` FROM calls WHERE user_id = ? AND deleted_at IS NULL`+reg+`
		  ORDER BY status = 'done', CASE WHEN status = 'done' THEN NULL ELSE call_at END, call_at DESC, id`,
		append([]any{userID}, regArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Call{}
	for rows.Next() {
		c, err := scanCall(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// GetCall liefert einen Anruf.
func (s *Store) GetCall(ctx context.Context, userID, id int64) (*Call, error) {
	return scanCall(s.DB.QueryRowContext(ctx,
		`SELECT `+callColumns+` FROM calls WHERE id = ? AND user_id = ? AND deleted_at IS NULL`, id, userID))
}

// CreateCall legt einen Anruf an.
func (s *Store) CreateCall(ctx context.Context, userID int64, c Call) (*Call, error) {
	if err := c.normalize(); err != nil {
		return nil, err
	}
	if err := s.checkContact(ctx, userID, c.ContactID); err != nil {
		return nil, err
	}
	reg, err := s.registerValue(ctx, userID, "calls", c.RegisterID)
	if err != nil {
		return nil, err
	}
	now := formatTime(time.Now())
	res, err := s.DB.ExecContext(ctx,
		`INSERT INTO calls (user_id, register_id, call_at, person, contact_id, phone, status, notes, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		userID, reg, formatTime(c.At), c.Person, nullable(c.ContactID), c.Phone, c.Status, c.Notes, now, now)
	if err != nil {
		return nil, fmt.Errorf("Anruf anlegen: %w", err)
	}
	id, _ := res.LastInsertId()
	return s.GetCall(ctx, userID, id)
}

// UpdateCall ändert einen Anruf.
func (s *Store) UpdateCall(ctx context.Context, userID int64, c Call) (*Call, error) {
	if err := c.normalize(); err != nil {
		return nil, err
	}
	if err := s.checkContact(ctx, userID, c.ContactID); err != nil {
		return nil, err
	}
	res, err := s.DB.ExecContext(ctx,
		`UPDATE calls SET call_at = ?, person = ?, contact_id = ?, phone = ?, status = ?, notes = ?, updated_at = ?
		  WHERE id = ? AND user_id = ? AND deleted_at IS NULL`,
		formatTime(c.At), c.Person, nullable(c.ContactID), c.Phone, c.Status, c.Notes, formatTime(time.Now()), c.ID, userID)
	if err != nil {
		return nil, fmt.Errorf("Anruf ändern: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.GetCall(ctx, userID, c.ID)
}

// DeleteCall löscht einen Anruf weich.
func (s *Store) DeleteCall(ctx context.Context, userID, id int64) error {
	return s.softDelete(ctx, "calls", userID, id)
}

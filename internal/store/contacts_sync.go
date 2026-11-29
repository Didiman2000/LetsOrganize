// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// SyncContact ist ein Kontakt mit allem, was der Abgleich braucht.
type SyncContact struct {
	Contact
	RemoteID string // resourceName der People API, z. B. people/c123
	ETag     string
	Dirty    bool
	Deleted  bool
}

const syncContactColumns = contactColumns + `, remote_id, remote_etag, dirty, deleted_at IS NOT NULL`

func scanSyncContact(row interface{ Scan(...any) error }) (*SyncContact, error) {
	var sc SyncContact
	var birthday sql.NullString
	var key, updated string
	if err := row.Scan(&sc.ID, &sc.GivenName, &sc.FamilyName, &sc.DisplayName, &sc.Organization, &sc.JobTitle,
		&birthday, &sc.Notes, &key, &updated, &sc.RemoteID, &sc.ETag, &sc.Dirty, &sc.Deleted); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if birthday.Valid {
		sc.Birthday = &birthday.String
	}
	sc.Letter = Letter(key)
	sc.UpdatedAt, _ = parseTime(updated)
	sc.Fields = []ContactField{}
	return &sc, nil
}

func (s *Store) contactFields(ctx context.Context, id int64) ([]ContactField, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT kind, label, value FROM contact_fields WHERE contact_id = ? ORDER BY position, id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ContactField{}
	for rows.Next() {
		var f ContactField
		if err := rows.Scan(&f.Kind, &f.Label, &f.Value); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ContactByRemote sucht einen Kontakt anhand seiner Google-Kennung (auch gelöschte).
func (s *Store) ContactByRemote(ctx context.Context, userID int64, remoteID string) (*SyncContact, error) {
	sc, err := scanSyncContact(s.DB.QueryRowContext(ctx,
		`SELECT `+syncContactColumns+` FROM contacts WHERE user_id = ? AND remote_id = ?`, userID, remoteID))
	if err != nil {
		return nil, err
	}
	sc.Fields, err = s.contactFields(ctx, sc.ID)
	return sc, err
}

// DirtyContacts liefert lokal geänderte oder gelöschte Kontakte.
func (s *Store) DirtyContacts(ctx context.Context, userID int64) ([]SyncContact, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+syncContactColumns+` FROM contacts WHERE user_id = ? AND dirty = 1 AND register_id IS NULL ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	var out []SyncContact
	for rows.Next() {
		sc, err := scanSyncContact(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, *sc)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Fields, err = s.contactFields(ctx, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ApplyRemoteContact übernimmt einen Kontakt von Google (neu oder ersetzen).
// Er wird wie eine lokale Eingabe geprüft; ungültige Felder fallen weg,
// statt den ganzen Kontakt abzulehnen.
func (s *Store) ApplyRemoteContact(ctx context.Context, userID, accountID int64, sc SyncContact) error {
	c := sc.Contact
	// Ungültige Felder (z. B. E-Mail ohne @) und Geburtstage einzeln weglassen.
	c.Fields = validFields(c.Fields)
	if len(c.Fields) > maxContactFields {
		c.Fields = c.Fields[:maxContactFields]
	}
	c.Birthday = validBirthday(c.Birthday)
	// Kontakte ohne Namen und Firma (nur Telefonnummer) nach dem ersten Feld benennen.
	if c.DisplayName == "" && c.GivenName == "" && c.FamilyName == "" && c.Organization == "" && len(c.Fields) > 0 {
		c.DisplayName = c.Fields[0].Value
	}
	if err := c.normalize(); err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := formatTime(time.Now())
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM contacts WHERE user_id = ? AND remote_id = ?`, userID, sc.RemoteID).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		res, err := tx.ExecContext(ctx,
			`INSERT INTO contacts (user_id, given_name, family_name, display_name, sort_key, organization, job_title,
			                       birthday, notes, account_id, remote_id, remote_etag, dirty, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
			userID, c.GivenName, c.FamilyName, c.DisplayName, sortKey(&c), c.Organization, c.JobTitle,
			nullable(c.Birthday), c.Notes, accountID, sc.RemoteID, sc.ETag, now, now)
		if err != nil {
			return fmt.Errorf("Kontakt von Google anlegen: %w", err)
		}
		id, _ = res.LastInsertId()
	case err != nil:
		return err
	default:
		if _, err := tx.ExecContext(ctx,
			`UPDATE contacts SET given_name = ?, family_name = ?, display_name = ?, sort_key = ?, organization = ?,
			       job_title = ?, birthday = ?, notes = ?, account_id = ?, remote_etag = ?, dirty = 0,
			       deleted_at = NULL, updated_at = ?
			  WHERE id = ?`,
			c.GivenName, c.FamilyName, c.DisplayName, sortKey(&c), c.Organization, c.JobTitle,
			nullable(c.Birthday), c.Notes, accountID, sc.ETag, now, id); err != nil {
			return fmt.Errorf("Kontakt von Google übernehmen: %w", err)
		}
	}
	if err := writeFields(ctx, tx, id, c.Fields); err != nil {
		return err
	}
	return tx.Commit()
}

func validFields(in []ContactField) []ContactField {
	var out []ContactField
	for _, f := range in {
		probe := Contact{DisplayName: "x", Fields: []ContactField{f}}
		if probe.normalize() == nil {
			out = append(out, probe.Fields...)
		}
	}
	return out
}

func validBirthday(b *string) *string {
	probe := Contact{DisplayName: "x", Birthday: b}
	if probe.normalize() != nil {
		return nil
	}
	return probe.Birthday
}

// KeepLocalContact merkt sich bei einem Konflikt den neuen ETag von Google,
// behält aber die lokale Änderung.
func (s *Store) KeepLocalContact(ctx context.Context, id int64, etag string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE contacts SET remote_etag = ? WHERE id = ?`, etag, id)
	return err
}

// RemoteContactDeleted übernimmt eine Löschung von Google.
func (s *Store) RemoteContactDeleted(ctx context.Context, userID int64, remoteID string) error {
	now := formatTime(time.Now())
	_, err := s.DB.ExecContext(ctx,
		`UPDATE contacts SET deleted_at = COALESCE(deleted_at, ?), dirty = 0, updated_at = ? WHERE user_id = ? AND remote_id = ?`,
		now, now, userID, remoteID)
	return err
}

// MarkContactSynced vermerkt, dass ein Kontakt bei Google angekommen ist.
// Hat er sich seit dem Hochladen erneut geändert, bleibt er vorgemerkt.
func (s *Store) MarkContactSynced(ctx context.Context, id, accountID int64, remoteID, etag string, updatedAt time.Time) error {
	_, err := s.DB.ExecContext(ctx,
		`UPDATE contacts SET account_id = ?, remote_id = ?, remote_etag = ?,
		       dirty = CASE WHEN updated_at = ? THEN 0 ELSE dirty END
		  WHERE id = ?`, accountID, remoteID, etag, formatTime(updatedAt), id)
	return err
}

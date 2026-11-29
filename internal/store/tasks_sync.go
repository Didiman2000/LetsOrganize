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

// SyncTask ist eine Aufgabe mit allem, was der Abgleich braucht.
type SyncTask struct {
	Task
	RemoteID string
	ETag     string
	Dirty    bool
	Deleted  bool
}

const syncTaskColumns = taskColumns + `, remote_id, remote_etag, dirty, deleted_at IS NOT NULL`

func scanSyncTask(row interface{ Scan(...any) error }) (*SyncTask, error) {
	var st SyncTask
	var due, doneAt sql.NullString
	var category sql.NullInt64
	var updated string
	if err := row.Scan(&st.ID, &st.Title, &st.Notes, &due, &st.Priority, &doneAt, &st.Position, &category, &updated,
		&st.RemoteID, &st.ETag, &st.Dirty, &st.Deleted); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if due.Valid {
		st.Due = &due.String
	}
	if doneAt.Valid {
		if v, err := parseTime(doneAt.String); err == nil {
			st.DoneAt = &v
		}
		st.Done = true
	}
	st.UpdatedAt, _ = parseTime(updated)
	return &st, nil
}

// TaskByRemote sucht eine Aufgabe anhand ihrer Google-Kennung (auch gelöschte).
func (s *Store) TaskByRemote(ctx context.Context, userID int64, listID, remoteID string) (*SyncTask, error) {
	return scanSyncTask(s.DB.QueryRowContext(ctx,
		`SELECT `+syncTaskColumns+` FROM tasks WHERE user_id = ? AND list_id = ? AND remote_id = ?`, userID, listID, remoteID))
}

// DirtyTasks liefert lokal geänderte oder gelöschte Aufgaben einer Liste.
// Aufgaben ohne Liste gehören zur Standardliste.
func (s *Store) DirtyTasks(ctx context.Context, userID int64, listID string) ([]SyncTask, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT `+syncTaskColumns+` FROM tasks
		  WHERE user_id = ? AND dirty = 1 AND register_id IS NULL AND (list_id = ? OR list_id = '') ORDER BY id`, userID, listID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SyncTask
	for rows.Next() {
		st, err := scanSyncTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *st)
	}
	return out, rows.Err()
}

// ApplyRemoteTask übernimmt eine Aufgabe von Google. Die Priorität gibt es
// bei Google nicht: Sie bleibt bei vorhandenen Aufgaben erhalten.
func (s *Store) ApplyRemoteTask(ctx context.Context, userID, accountID int64, listID string, st SyncTask) error {
	st.Title = strings.TrimSpace(st.Title)
	if st.Title == "" {
		st.Title = "–"
	}
	if utf8.RuneCountInString(st.Title) > maxTitle {
		st.Title = string([]rune(st.Title)[:maxTitle])
	}
	if utf8.RuneCountInString(st.Notes) > maxText {
		st.Notes = string([]rune(st.Notes)[:maxText])
	}
	if st.Due != nil {
		if _, err := time.Parse(time.DateOnly, *st.Due); err != nil {
			st.Due = nil
		}
	}
	var doneAt any
	if st.Done {
		t := time.Now()
		if st.DoneAt != nil {
			t = *st.DoneAt
		}
		doneAt = formatTime(t)
	}
	now := formatTime(time.Now())
	res, err := s.DB.ExecContext(ctx,
		`UPDATE tasks SET title = ?, notes = ?, due_date = ?, done_at = ?, position = ?, account_id = ?,
		       remote_etag = ?, dirty = 0, deleted_at = NULL, updated_at = ?
		  WHERE user_id = ? AND list_id = ? AND remote_id = ?`,
		st.Title, st.Notes, nullable(st.Due), doneAt, st.Position, accountID, st.ETag, now,
		userID, listID, st.RemoteID)
	if err != nil {
		return fmt.Errorf("Aufgabe von Google übernehmen: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	_, err = s.DB.ExecContext(ctx,
		`INSERT INTO tasks (user_id, title, notes, due_date, done_at, position, account_id, list_id, remote_id, remote_etag,
		                    dirty, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		userID, st.Title, st.Notes, nullable(st.Due), doneAt, st.Position, accountID, listID, st.RemoteID, st.ETag, now, now)
	if err != nil {
		return fmt.Errorf("Aufgabe von Google anlegen: %w", err)
	}
	return nil
}

// KeepLocalTask merkt sich bei einem Konflikt den neuen ETag von Google.
func (s *Store) KeepLocalTask(ctx context.Context, id int64, etag string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE tasks SET remote_etag = ? WHERE id = ?`, etag, id)
	return err
}

// RemoteTaskDeleted übernimmt eine Löschung von Google.
func (s *Store) RemoteTaskDeleted(ctx context.Context, userID int64, listID, remoteID string) error {
	now := formatTime(time.Now())
	_, err := s.DB.ExecContext(ctx,
		`UPDATE tasks SET deleted_at = COALESCE(deleted_at, ?), dirty = 0, updated_at = ?
		  WHERE user_id = ? AND list_id = ? AND remote_id = ?`, now, now, userID, listID, remoteID)
	return err
}

// MarkTaskSynced vermerkt, dass eine Aufgabe bei Google angekommen ist.
func (s *Store) MarkTaskSynced(ctx context.Context, id, accountID int64, listID, remoteID, etag string, updatedAt time.Time) error {
	_, err := s.DB.ExecContext(ctx,
		`UPDATE tasks SET account_id = ?, list_id = ?, remote_id = ?, remote_etag = ?,
		       dirty = CASE WHEN updated_at = ? THEN 0 ELSE dirty END
		  WHERE id = ?`, accountID, listID, remoteID, etag, formatTime(updatedAt), id)
	return err
}

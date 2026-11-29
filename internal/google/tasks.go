// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

package google

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/Didiman2000/LetsOrganize/internal/store"
)

// DefaultTaskList ist die Standardliste in Google Tasks.
const DefaultTaskList = "@default"

// GTask ist eine Aufgabe in Google Tasks.
type GTask struct {
	ID        string `json:"id,omitempty"`
	ETag      string `json:"etag,omitempty"`
	Title     string `json:"title"`
	Notes     string `json:"notes"`
	Status    string `json:"status"`              // needsAction oder completed
	Due       string `json:"due,omitempty"`       // RFC 3339, nur das Datum zählt
	Completed string `json:"completed,omitempty"` // RFC 3339
	Updated   string `json:"updated,omitempty"`
	Deleted   bool   `json:"deleted,omitempty"`
}

// ListTasks liefert die Aufgaben einer Liste, die seit updatedMin geändert
// wurden (Nullwert = alle), einschließlich erledigter und gelöschter.
func (a *API) ListTasks(ctx context.Context, listID string, updatedMin time.Time) ([]GTask, error) {
	var out []GTask
	pageToken := ""
	for page := 0; page < 1000; page++ {
		q := url.Values{"showCompleted": {"true"}, "showHidden": {"true"}, "showDeleted": {"true"}, "maxResults": {"100"}}
		if !updatedMin.IsZero() {
			q.Set("updatedMin", updatedMin.UTC().Format(time.RFC3339))
		}
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		var p struct {
			Items         []GTask `json:"items"`
			NextPageToken string  `json:"nextPageToken"`
		}
		if err := a.do(ctx, http.MethodGet, a.TasksURL+"/lists/"+url.PathEscape(listID)+"/tasks?"+q.Encode(), nil, nil, &p); err != nil {
			return nil, err
		}
		out = append(out, p.Items...)
		if p.NextPageToken == "" {
			return out, nil
		}
		pageToken = p.NextPageToken
	}
	return nil, errors.New("zu viele Seiten von Google")
}

// InsertTask legt eine Aufgabe an.
func (a *API) InsertTask(ctx context.Context, listID string, t *GTask) (*GTask, error) {
	var out GTask
	err := a.do(ctx, http.MethodPost, a.TasksURL+"/lists/"+url.PathEscape(listID)+"/tasks", nil, t, &out)
	return &out, err
}

// UpdateTask ersetzt eine Aufgabe.
func (a *API) UpdateTask(ctx context.Context, listID string, t *GTask) (*GTask, error) {
	var out GTask
	err := a.do(ctx, http.MethodPut, a.TasksURL+"/lists/"+url.PathEscape(listID)+"/tasks/"+url.PathEscape(t.ID), nil, t, &out)
	return &out, err
}

// DeleteTask löscht eine Aufgabe. Bereits gelöschte gelten als erledigt.
func (a *API) DeleteTask(ctx context.Context, listID, id string) error {
	err := a.do(ctx, http.MethodDelete, a.TasksURL+"/lists/"+url.PathEscape(listID)+"/tasks/"+url.PathEscape(id), nil, nil, nil)
	if IsStatus(err, http.StatusNotFound, http.StatusGone) {
		return nil
	}
	return err
}

func gtaskToTask(g GTask) store.SyncTask {
	st := store.SyncTask{RemoteID: g.ID, ETag: g.ETag}
	st.Title, st.Notes = g.Title, g.Notes
	if g.Due != "" {
		if t, err := time.Parse(time.RFC3339, g.Due); err == nil {
			d := t.UTC().Format(time.DateOnly) // Google speichert nur das Datum, Uhrzeit ist immer 00:00 UTC
			st.Due = &d
		}
	}
	if g.Status == "completed" {
		st.Done = true
		if t, err := time.Parse(time.RFC3339, g.Completed); err == nil {
			st.DoneAt = &t
		}
	}
	return st
}

func taskToGTask(st store.SyncTask) *GTask {
	g := &GTask{ID: st.RemoteID, ETag: st.ETag, Title: st.Title, Notes: st.Notes, Status: "needsAction"}
	if st.Due != nil {
		g.Due = *st.Due + "T00:00:00.000Z"
	}
	if st.Done {
		g.Status = "completed"
		t := time.Now()
		if st.DoneAt != nil {
			t = *st.DoneAt
		}
		g.Completed = t.UTC().Format(time.RFC3339)
	}
	return g
}

// SyncTasks gleicht die Standardliste in beide Richtungen ab. Google Tasks
// kennt keine Sync-Tokens; abgefragt wird alles, was seit dem letzten
// Abgleich geändert wurde (mit fünf Minuten Puffer für Uhrabweichungen).
func SyncTasks(ctx context.Context, st *store.Store, api *API, userID, accountID int64, rep *Report) error {
	listID := DefaultTaskList
	resource := "tasks:" + listID
	state, err := st.GetSyncState(ctx, accountID, resource)
	if err != nil {
		return err
	}
	started := time.Now()
	var since time.Time
	if state.Token != "" {
		if t, err := time.Parse(time.RFC3339, state.Token); err == nil {
			since = t.Add(-5 * time.Minute)
		}
	}
	items, err := api.ListTasks(ctx, listID, since)
	if err != nil {
		return err
	}
	for _, g := range items {
		local, err := st.TaskByRemote(ctx, userID, listID, g.ID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if g.Deleted {
			if local != nil && !local.Deleted {
				rep.Deleted++
				if err := st.RemoteTaskDeleted(ctx, userID, listID, g.ID); err != nil {
					return err
				}
			}
			continue
		}
		if local != nil && local.ETag == g.ETag {
			continue
		}
		if local != nil && local.Dirty {
			if remote, err := time.Parse(time.RFC3339, g.Updated); err == nil && local.UpdatedAt.After(remote) {
				rep.Kept++
				if err := st.KeepLocalTask(ctx, local.ID, g.ETag); err != nil {
					return err
				}
				continue
			}
		}
		if err := st.ApplyRemoteTask(ctx, userID, accountID, listID, gtaskToTask(g)); err != nil {
			rep.Problems = append(rep.Problems, fmt.Sprintf("Aufgabe „%s“: %v", g.Title, err))
			continue
		}
		rep.Pulled++
	}

	dirty, err := st.DirtyTasks(ctx, userID, listID)
	if err != nil {
		return err
	}
	for _, t := range dirty {
		var res *GTask
		var err error
		switch {
		case t.Deleted && t.RemoteID == "":
			res = &GTask{}
		case t.Deleted:
			if err = api.DeleteTask(ctx, listID, t.RemoteID); err == nil {
				rep.Removed++
				res = &GTask{ID: t.RemoteID, ETag: t.ETag}
			}
		case t.RemoteID == "":
			g := taskToGTask(t)
			g.ID, g.ETag = "", ""
			if res, err = api.InsertTask(ctx, listID, g); err == nil {
				rep.Pushed++
			}
		default:
			res, err = api.UpdateTask(ctx, listID, taskToGTask(t))
			if IsStatus(err, http.StatusNotFound) {
				g := taskToGTask(t)
				g.ID, g.ETag = "", ""
				res, err = api.InsertTask(ctx, listID, g)
			}
			if err == nil {
				rep.Pushed++
			}
		}
		if err != nil {
			if IsStatus(err, http.StatusUnauthorized) || errors.Is(err, ErrRevoked) {
				return err
			}
			rep.Problems = append(rep.Problems, fmt.Sprintf("Aufgabe „%s“: %v", t.Title, err))
			continue
		}
		if err := st.MarkTaskSynced(ctx, t.ID, accountID, listID, res.ID, res.ETag, t.UpdatedAt); err != nil {
			return err
		}
	}
	// Als „Token“ dient der Beginn dieses Abgleichs.
	return st.SetSyncState(ctx, accountID, resource, started.UTC().Format(time.RFC3339))
}

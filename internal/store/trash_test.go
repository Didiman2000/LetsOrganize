// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestTrash(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	u, _ := s.EnsureLocalUser(ctx)

	note, _ := s.CreateNote(ctx, u.ID, Note{Title: "Einkauf"})
	task, _ := s.CreateTask(ctx, u.ID, Task{Title: "Aufgabe"})
	ev, err := s.CreateEvent(ctx, u.ID, Event{Title: "Termin", Start: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	reg, _ := s.CreateRegister(ctx, u.ID, Register{Kind: "notes", Name: "Alt"})
	s.CreateNote(ctx, u.ID, Note{Title: "im Register", RegisterID: reg.ID})

	if list, _ := s.ListTrash(ctx, u.ID, 0); len(list) != 0 {
		t.Fatalf("Papierkorb anfangs: %+v", list)
	}
	s.DeleteNote(ctx, u.ID, note.ID)
	s.DeleteTask(ctx, u.ID, task.ID)
	s.DeleteEvent(ctx, u.ID, ev.ID)
	s.DeleteRegister(ctx, u.ID, reg.ID)

	list, err := s.ListTrash(ctx, u.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]TrashItem{}
	for _, it := range list {
		kinds[it.Kind] = it
	}
	if len(list) != 4 || kinds["notes"].Title != "Einkauf" || kinds["calendar"].Title != "Termin" || kinds["register"].Title != "Alt" || kinds["register"].Detail != "1" {
		t.Fatalf("Papierkorb: %+v", list)
	}

	// Wiederherstellen: Notiz und Register samt Inhalt.
	if err := s.RestoreTrash(ctx, u.ID, "notes", note.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreTrash(ctx, u.ID, "register", reg.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.ListNotesIn(ctx, u.ID, reg.ID); len(n) != 1 {
		t.Errorf("Register-Inhalt nicht zurück: %+v", n)
	}
	if err := s.RestoreTrash(ctx, u.ID, "notes", note.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("zweites Wiederherstellen: %v", err)
	}

	// Aufgabe war schon bei Google gelöscht → beim Wiederherstellen neu anlegen.
	s.DB.Exec(`UPDATE tasks SET remote_id = 'r1', remote_etag = 'e', dirty = 0 WHERE id = ?`, task.ID)
	if err := s.RestoreTrash(ctx, u.ID, "todo", task.ID); err != nil {
		t.Fatal(err)
	}
	var rid string
	var dirty int
	s.DB.QueryRow(`SELECT remote_id, dirty FROM tasks WHERE id = ?`, task.ID).Scan(&rid, &dirty)
	if rid != "" || dirty != 1 {
		t.Errorf("Aufgabe nach Wiederherstellen: remote_id=%q dirty=%d", rid, dirty)
	}

	// Endgültig löschen: Termin mit offener Löschung bei Google bleibt als Markierung.
	s.DB.Exec(`UPDATE events SET remote_id = 'g1', dirty = 1 WHERE id = ?`, ev.ID)
	if err := s.PurgeTrash(ctx, u.ID, "calendar", ev.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.ListTrash(ctx, u.ID, 0); len(list) != 0 {
		t.Errorf("nach Löschen noch im Papierkorb: %+v", list)
	}
	var n int
	s.DB.QueryRow(`SELECT COUNT(*) FROM events WHERE id = ?`, ev.ID).Scan(&n)
	if n != 1 {
		t.Error("Markierung für Google fehlt")
	}
	s.DB.Exec(`UPDATE events SET dirty = 0 WHERE id = ?`, ev.ID) // Abgleich hat gelöscht
	s.ListTrash(ctx, u.ID, 0)
	s.DB.QueryRow(`SELECT COUNT(*) FROM events WHERE id = ?`, ev.ID).Scan(&n)
	if n != 0 {
		t.Error("Markierung nach Abgleich nicht entfernt")
	}

	// Leeren
	s.DeleteNote(ctx, u.ID, note.ID)
	s.DeleteRegister(ctx, u.ID, reg.ID)
	removed, err := s.EmptyTrash(ctx, u.ID)
	if err != nil || removed != 2 {
		t.Errorf("Leeren: %d %v", removed, err)
	}
	s.DB.QueryRow(`SELECT COUNT(*) FROM notes`).Scan(&n)
	if n != 0 {
		t.Errorf("Notizen nach Leeren: %d", n)
	}
}

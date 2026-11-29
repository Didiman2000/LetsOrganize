// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRegisters(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u, _ := s.EnsureLocalUser(ctx)
	other, _ := s.CreateUser(ctx, "andere", "", "")

	regs, err := s.ListRegisters(ctx, u.ID)
	if err != nil || len(regs) != len(RegisterKinds) {
		t.Fatalf("Standardregister: %v %+v", err, regs)
	}
	again, _ := s.ListRegisters(ctx, u.ID)
	if len(again) != len(regs) {
		t.Error("Standardregister doppelt angelegt")
	}
	def := map[string]Register{}
	for _, r := range regs {
		def[r.Kind] = r
		if !r.Default {
			t.Errorf("%s nicht als Standard markiert", r.Kind)
		}
	}

	var ve *ValidationError
	if _, err := s.CreateRegister(ctx, u.ID, Register{Kind: "calendar", Name: "Zweiter Kalender"}); !errors.As(err, &ve) {
		t.Error("zweiter Kalender erlaubt")
	}
	if _, err := s.CreateRegister(ctx, u.ID, Register{Kind: "todo"}); !errors.As(err, &ve) {
		t.Error("Register ohne Namen erlaubt")
	}
	if _, err := s.CreateRegister(ctx, u.ID, Register{Kind: "todo", Name: "x", Color: "url(evil)"}); !errors.As(err, &ve) {
		t.Error("ungültige Farbe erlaubt")
	}
	proj, err := s.CreateRegister(ctx, u.ID, Register{Kind: "todo", Name: "Projekte", Color: "#0b8043"})
	if err != nil || proj.Default || proj.Position <= def["calls"].Position {
		t.Fatalf("eigenes Register: %v %+v", err, proj)
	}
	web, _ := s.CreateRegister(ctx, u.ID, Register{Kind: "notes", Name: "Web", Color: "purple"})

	// Einträge landen im richtigen Register.
	if _, err := s.CreateTask(ctx, u.ID, Task{Title: "Standardaufgabe"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTask(ctx, u.ID, Task{Title: "Projektaufgabe", RegisterID: proj.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTask(ctx, u.ID, Task{Title: "explizit Standard", RegisterID: def["todo"].ID}); err != nil {
		t.Fatal(err)
	}
	std, _ := s.ListTasksIn(ctx, u.ID, def["todo"].ID, TasksAll, 0)
	pr, _ := s.ListTasksIn(ctx, u.ID, proj.ID, TasksAll, 0)
	old, _ := s.ListTasks(ctx, u.ID, TasksAll, 0)
	if len(std) != 2 || len(pr) != 1 || pr[0].Title != "Projektaufgabe" || len(old) != 2 {
		t.Errorf("Aufgaben je Register: %d %d %d", len(std), len(pr), len(old))
	}
	if _, err := s.CreateTask(ctx, u.ID, Task{Title: "x", RegisterID: web.ID}); !errors.As(err, &ve) {
		t.Error("Aufgabe in Notizregister erlaubt")
	}
	if _, err := s.ListTasksIn(ctx, other.ID, proj.ID, TasksAll, 0); !errors.As(err, &ve) {
		t.Error("fremdes Register lesbar")
	}
	if _, err := s.CreateNote(ctx, u.ID, Note{Title: "Link", RegisterID: web.ID}); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.ListNotesIn(ctx, u.ID, web.ID); len(n) != 1 {
		t.Error("Notiz im eigenen Register fehlt")
	}
	if n, _ := s.ListNotes(ctx, u.ID); len(n) != 0 {
		t.Error("Notiz aus eigenem Register im Standardregister")
	}

	// Umbenennen, Reihenfolge, Löschen.
	def["calls"] = Register{ID: def["calls"].ID, Name: "Telefon", Color: "red"}
	if r, err := s.UpdateRegister(ctx, u.ID, def["calls"]); err != nil || r.Name != "Telefon" || !r.Default {
		t.Errorf("umbenennen: %v %+v", err, r)
	}
	all, _ := s.ListRegisters(ctx, u.ID)
	ids := make([]int64, len(all))
	for i, r := range all {
		ids[len(all)-1-i] = r.ID
	}
	if err := s.ReorderRegisters(ctx, u.ID, ids); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.ListRegisters(ctx, u.ID); r[0].ID != ids[0] {
		t.Error("Reihenfolge nicht übernommen")
	}
	if err := s.ReorderRegisters(ctx, u.ID, ids[:2]); !errors.As(err, &ve) {
		t.Error("unvollständige Reihenfolge akzeptiert")
	}
	if err := s.DeleteRegister(ctx, u.ID, def["todo"].ID); !errors.As(err, &ve) {
		t.Error("Standardregister gelöscht")
	}
	if err := s.DeleteRegister(ctx, u.ID, proj.ID); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.ListRegisters(ctx, u.ID); len(r) != len(RegisterKinds)+1 {
		t.Errorf("nach Löschen: %d Register", len(r))
	}
	var gone int
	s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE register_id = ? AND deleted_at IS NOT NULL`, proj.ID).Scan(&gone)
	if gone != 1 {
		t.Error("Einträge des gelöschten Registers nicht gelöscht")
	}
}

func TestCalls(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	u, _ := s.EnsureLocalUser(ctx)
	vm, _ := s.CreateContact(ctx, u.ID, Contact{GivenName: "Erika", FamilyName: "Mustermann", Organization: "Beispiel GmbH"})
	at := time.Date(2026, 11, 29, 10, 40, 0, 0, time.UTC)

	var ve *ValidationError
	if _, err := s.CreateCall(ctx, u.ID, Call{At: at}); !errors.As(err, &ve) {
		t.Error("leerer Anruf akzeptiert")
	}
	if _, err := s.CreateCall(ctx, u.ID, Call{At: at, Person: "x", Status: "vielleicht"}); !errors.As(err, &ve) {
		t.Error("unbekannter Status akzeptiert")
	}
	bad := int64(9999)
	if _, err := s.CreateCall(ctx, u.ID, Call{At: at, Person: "x", ContactID: &bad}); !errors.As(err, &ve) {
		t.Error("unbekannter Kontakt akzeptiert")
	}
	a, err := s.CreateCall(ctx, u.ID, Call{At: at, Person: "Erika Mustermann, Beispiel GmbH", ContactID: &vm.ID,
		Phone: "030 1234567", Notes: "Wg. Angebot"})
	if err != nil || a.Status != "planned" {
		t.Fatalf("anlegen: %v %+v", err, a)
	}
	done, _ := s.CreateCall(ctx, u.ID, Call{At: at.Add(-time.Hour), Person: "HP", Status: "done"})
	cb, _ := s.CreateCall(ctx, u.ID, Call{At: at.Add(-2 * time.Hour), Person: "Bank", Status: "callback"})
	list, _ := s.ListCalls(ctx, u.ID, 0)
	if len(list) != 3 || list[0].ID != cb.ID || list[1].ID != a.ID || list[2].ID != done.ID {
		t.Errorf("Reihenfolge: %+v", list)
	}
	a.Status = "done"
	if upd, err := s.UpdateCall(ctx, u.ID, *a); err != nil || upd.Status != "done" {
		t.Errorf("ändern: %v", err)
	}
	// Kontakt gelöscht → Verknüpfung bleibt als Text erhalten.
	s.DB.ExecContext(ctx, `DELETE FROM contacts WHERE id = ?`, vm.ID)
	if c, _ := s.GetCall(ctx, u.ID, a.ID); c.ContactID != nil || c.Person == "" {
		t.Errorf("nach Löschen des Kontakts: %+v", c)
	}
	if err := s.DeleteCall(ctx, u.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.ListCalls(ctx, u.ID, 0); len(list) != 2 {
		t.Error("gelöschter Anruf sichtbar")
	}
}

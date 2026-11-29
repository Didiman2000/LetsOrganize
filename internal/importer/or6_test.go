// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

package importer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Didiman2000/LetsOrganize/internal/or6"
	"github.com/Didiman2000/LetsOrganize/internal/store"
)

func sampleBook() *or6.Book {
	d := func(y, m, day, h, mi int) time.Time { return time.Date(y, time.Month(m), day, h, mi, 0, 0, time.UTC) }
	due, done := d(2003, 3, 31, 0, 0), d(2003, 6, 3, 9, 0)
	bd := d(1970, 1, 15, 0, 0)
	return &or6.Book{
		Events:     []or6.Event{{Start: d(2011, 10, 6, 14, 30), End: d(2011, 10, 6, 15, 30), Title: "Speicher umstellen\r\nRaum 2", Categories: []string{"Kunden"}}},
		Activities: []or6.Activity{{Due: &due, Done: &done, Title: "Etiketten prüfen", Priority: 2}},
		Contacts: []or6.Contact{{Salutation: "Herr", GivenName: "Max", FamilyName: "Mustermann", Company: "Beispiel GmbH", Department: "IT",
			Birthday: &bd, Phones: []or6.Field{{Label: "Geschäftlich", Value: "030 1111-10"}, {Label: "Fax geschäftlich", Value: "030 1111-99"}},
			Addresses: []or6.Address{{Label: "Privat", Street: "Gartenweg 2", Zip: "12347", City: "Musterstadt"}}}},
		Notes:         []or6.Note{{Title: "Oracle", Text: "dbstart\ndbshut", Page: 3}},
		Planner:       []or6.PlannerEntry{{First: d(1998, 2, 2, 8, 0), Last: d(1998, 2, 5, 23, 59), Key: "Schulung NT", KeyIndex: 3, Notes: "Trainer A\nGrundlagen"}},
		Anniversaries: []or6.Anniversary{{Date: d(2001, 6, 13, 0, 0), Title: "Urlaub Neugebauer"}},
		Calls: []or6.Call{{Time: d(2026, 11, 29, 12, 28), GivenName: "Max", FamilyName: "Mustermann", Firm: "Beispiel GmbH",
			Phone: "030/1111-", Extension: "10", Status: "Erreicht"}},
	}
}

func TestImport(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, _ := st.EnsureLocalUser(ctx)
	berlin, _ := time.LoadLocation("Europe/Berlin")
	im := New(st, u.ID, sampleBook())

	areas, err := im.Preview(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range areas {
		if a.Count != 1 || a.NewExists || a.DupNew != 0 || a.DupDefault != 0 {
			t.Errorf("Vorschau %s: %+v", a.Kind, a)
		}
	}

	opt := Options{Location: berlin, Targets: map[string]string{"anniversaries": TargetDefault, "notes": TargetSkip}}
	res, err := im.Run(ctx, opt)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Result{}
	for _, r := range res {
		got[r.Kind] = r
		want := 1
		if r.Kind == "notes" {
			want = 0
		}
		if r.Created != want || r.Failed != 0 {
			t.Errorf("%s: %+v", r.Kind, r)
		}
	}

	// Termine liegen im lokalen Kalender und gehen nie zu Google.
	cal := got["calendar"].CalendarID
	if !strings.HasPrefix(cal, store.LocalCalendarPrefix) {
		t.Fatalf("Kalender: %q", cal)
	}
	if dirty, _ := st.DirtyEvents(ctx, u.ID, "primary"); len(dirty) != 0 {
		t.Errorf("importierte Termine würden zu Google übertragen: %d", len(dirty))
	}
	evs, err := st.ListEvents(ctx, u.ID, time.Date(2011, 10, 1, 0, 0, 0, 0, time.UTC), time.Date(2011, 11, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || len(evs) != 1 || evs[0].Title != "Speicher umstellen" || evs[0].Start.In(berlin).Hour() != 14 ||
		!strings.Contains(evs[0].Notes, "Raum 2") || !strings.Contains(evs[0].Notes, "Kategorien: Kunden") {
		t.Errorf("Termin: %v %+v", err, evs)
	}

	// Adressen im eigenen Register, nicht im Standardregister (kein Google-Abgleich).
	reg := got["addresses"].RegisterID
	if reg == 0 {
		t.Fatal("kein eigenes Register für Adressen")
	}
	if def, _ := st.ListContacts(ctx, u.ID, ""); len(def) != 0 {
		t.Errorf("Kontakt im Standardregister: %+v", def)
	}
	cs, _ := st.ListContactsIn(ctx, u.ID, reg, "")
	if len(cs) != 1 || cs[0].Birthday == nil || *cs[0].Birthday != "1970-01-15" || !strings.Contains(cs[0].Notes, "Abteilung: IT") {
		t.Fatalf("Kontakt: %+v", cs)
	}
	labels := map[string]string{}
	for _, f := range cs[0].Fields {
		labels[f.Kind+":"+f.Label] = f.Value
	}
	if len(labels) != 3 || labels["phone:work"] != "030 1111-10" || labels["phone:Fax geschäftlich"] != "030 1111-99" ||
		labels["address:home"] != "Gartenweg 2\n12347 Musterstadt" {
		t.Errorf("Felder: %q", labels)
	}

	calls, _ := st.ListCalls(ctx, u.ID, got["calls"].RegisterID)
	if len(calls) != 1 || calls[0].Phone != "030/1111-10" || calls[0].Status != "done" || calls[0].ContactID == nil || *calls[0].ContactID != cs[0].ID {
		t.Errorf("Anruf: %+v", calls)
	}
	tasks, _ := st.ListTasksIn(ctx, u.ID, got["todo"].RegisterID, store.TasksAll, 100)
	if len(tasks) != 1 || !tasks[0].Done || tasks[0].DoneAt == nil || tasks[0].DoneAt.Year() != 2003 || tasks[0].Due == nil || *tasks[0].Due != "2003-03-31" {
		t.Errorf("Aufgabe: %+v", tasks)
	}
	pl, _ := st.ListPlannerIn(ctx, u.ID, got["planner"].RegisterID, 1998)
	if len(pl) != 1 || pl[0].Title != "Schulung NT: Trainer A / Grundlagen" || pl[0].Color != "blue" || pl[0].LastDay != "1998-02-05" {
		t.Errorf("Planer: %+v", pl)
	}

	// Zweiter Lauf: alles schon da → nur Doppelte, nichts neu.
	areas, _ = im.Preview(ctx, Options{})
	for _, a := range areas {
		if a.Kind != "notes" && a.Kind != "anniversaries" && (!a.NewExists || a.DupNew != 1) {
			t.Errorf("Vorschau nach Import %s: %+v", a.Kind, a)
		}
		if a.Kind == "anniversaries" && a.DupDefault != 1 {
			t.Errorf("Jahrestag im Standardregister nicht erkannt: %+v", a)
		}
	}
	res, _ = im.Run(ctx, opt)
	for _, r := range res {
		if r.Created != 0 {
			t.Errorf("zweiter Lauf %s: %+v", r.Kind, r)
		}
	}
	if regs, _ := st.ListRegisters(ctx, u.ID); len(regs) != len(store.RegisterKinds)+4 {
		t.Errorf("Register: %d (erwartet je ein neues für Aufgaben, Adressen, Planer, Anrufe – plus keins für Notizen/Jahrestage)", len(regs))
	}
}

// TestImportRealFile übernimmt eine echte Datei, wenn LETSORGANIZE_OR6 auf sie zeigt.
func TestImportRealFile(t *testing.T) {
	path := os.Getenv("LETSORGANIZE_OR6")
	if path == "" {
		t.Skip("LETSORGANIZE_OR6 nicht gesetzt")
	}
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	book, err := or6.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, _ := st.EnsureLocalUser(ctx)
	res, err := New(st, u.ID, book).Run(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		t.Logf("%-14s %4d übernommen, %d doppelt, %d Fehler %v", r.Kind, r.Created, r.Duplicates, r.Failed, r.Errors)
		if r.Failed > 0 {
			t.Errorf("%s: %d Fehler", r.Kind, r.Failed)
		}
	}
}

// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

// Package importer übernimmt Altdaten aus Lotus Organizer 6 (.or6) in
// LetsOrganize. Jeder Bereich der Organizer-Datei landet in einem Register
// gleichen Typs: entweder in einem eigenen, neuen Register (Vorgabe; wird nicht
// mit Google abgeglichen) oder im Standardregister.
package importer

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Didiman2000/LetsOrganize/internal/or6"
	"github.com/Didiman2000/LetsOrganize/internal/store"
)

// Kinds sind die Bereiche in der Reihenfolge der Register.
var Kinds = []string{"calendar", "todo", "addresses", "notes", "planner", "anniversaries", "calls"}

// Ziele eines Bereichs.
const (
	TargetNew     = "new"     // eigenes Register bzw. lokaler Kalender
	TargetDefault = "default" // Standardregister (bei Google-Anbindung: wird übertragen)
	TargetSkip    = "skip"
)

// Options steuern den Import.
type Options struct {
	Targets map[string]string // je Bereich: new, default oder skip (fehlend = new)
	Names   map[string]string // Name des neuen Registers je Bereich
	// KeepDuplicates übernimmt auch Einträge, die im Ziel schon vorhanden sind.
	KeepDuplicates bool
	Location       *time.Location // Zeitzone der Organizer-Zeiten (Vorgabe: lokal)
}

// Area beschreibt einen Bereich in der Vorschau.
type Area struct {
	Kind    string   `json:"kind"`
	Count   int      `json:"count"`
	Samples []string `json:"samples"`
	// Bereits vorhandene (doppelte) Einträge je Ziel.
	DupNew     int  `json:"duplicatesNew"`
	DupDefault int  `json:"duplicatesDefault"`
	NewExists  bool `json:"newExists"` // das neue Register gibt es schon (früherer Import)
	// Synced: Das Standardregister wird mit Google abgeglichen.
	Synced bool `json:"synced"`
}

// Result meldet, was ein Bereich ergeben hat.
type Result struct {
	Kind       string   `json:"kind"`
	Target     string   `json:"target"`
	RegisterID int64    `json:"registerId,omitempty"`
	CalendarID string   `json:"calendarId,omitempty"`
	Created    int      `json:"created"`
	Duplicates int      `json:"duplicates"`
	Failed     int      `json:"failed"`
	Errors     []string `json:"errors,omitempty"` // die ersten Fehler
}

// item ist ein Eintrag, bereit zum Anlegen.
type item struct {
	key   string
	title string
	v     any // store.Event, store.Task, …
}

// Importer bündelt Datei und Speicher.
type Importer struct {
	st   *store.Store
	user int64
	book *or6.Book
}

// New bereitet den Import einer gelesenen Datei vor.
func New(st *store.Store, userID int64, book *or6.Book) *Importer {
	return &Importer{st: st, user: userID, book: book}
}

// Preview zählt je Bereich die Einträge und die Doppelten in beiden Zielen.
func (im *Importer) Preview(ctx context.Context, opt Options) ([]Area, error) {
	items := im.items(opt)
	var out []Area
	for _, k := range Kinds {
		a := Area{Kind: k, Count: len(items[k]), Samples: []string{}, Synced: k == "calendar" || k == "todo" || k == "addresses"}
		for i, it := range items[k] {
			if i == 5 {
				break
			}
			a.Samples = append(a.Samples, it.title)
		}
		if a.Count > 0 {
			def, err := im.existing(ctx, k, 0, "")
			if err != nil {
				return nil, err
			}
			a.DupDefault = countIn(items[k], def)
			regID, calID, err := im.findNew(ctx, k, opt.Names[k])
			if err != nil {
				return nil, err
			}
			if regID != 0 || calID != "" {
				a.NewExists = true
				nw, err := im.existing(ctx, k, regID, calID)
				if err != nil {
					return nil, err
				}
				a.DupNew = countIn(items[k], nw)
			}
		}
		out = append(out, a)
	}
	return out, nil
}

func countIn(items []item, have map[string]bool) int {
	n := 0
	for _, it := range items {
		if have[it.key] {
			n++
		}
	}
	return n
}

// Run legt die Einträge an.
func (im *Importer) Run(ctx context.Context, opt Options) ([]Result, error) {
	items := im.items(opt)
	contactIDs := map[string]int64{} // für die Verknüpfung der Anrufe
	var out []Result
	for _, k := range Kinds {
		target := opt.Targets[k]
		if target == "" {
			target = TargetNew
		}
		if target != TargetNew && target != TargetDefault && target != TargetSkip {
			return nil, &store.ValidationError{Field: "targets." + k, Msg: "unbekanntes Ziel"}
		}
		res := Result{Kind: k, Target: target}
		if target == TargetSkip || len(items[k]) == 0 {
			out = append(out, res)
			continue
		}
		var regID int64
		var calID string
		var err error
		if target == TargetNew {
			if regID, calID, err = im.ensureNew(ctx, k, opt.Names[k]); err != nil {
				return out, err
			}
		}
		res.RegisterID, res.CalendarID = regID, calID
		have, err := im.existing(ctx, k, regID, calID)
		if err != nil {
			return out, err
		}
		for _, it := range items[k] {
			if have[it.key] && !opt.KeepDuplicates {
				res.Duplicates++
				continue
			}
			id, err := im.create(ctx, k, it, regID, calID, contactIDs)
			if err != nil {
				res.Failed++
				if len(res.Errors) < 10 {
					res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", it.title, err))
				}
				continue
			}
			res.Created++
			if k == "addresses" {
				c := it.v.(store.Contact)
				n := personKey(c.GivenName, c.FamilyName, c.Organization)
				if _, dup := contactIDs[n]; dup {
					contactIDs[n] = 0 // nicht eindeutig
				} else {
					contactIDs[n] = id
				}
			}
		}
		out = append(out, res)
	}
	return out, nil
}

// ---------- Ziele ----------

func defaultName(kind string) string {
	return map[string]string{"calendar": "Kalender", "todo": "Aufgaben", "addresses": "Adressen", "notes": "Notizen",
		"planner": "Planer", "anniversaries": "Jahrestage", "calls": "Anrufe"}[kind] + " (Organizer)"
}

func newName(kind, name string) string {
	if name = strings.TrimSpace(name); name == "" {
		return defaultName(kind)
	}
	return clip(name, 100)
}

// findNew sucht das neue Register (bzw. den lokalen Kalender) eines früheren Imports.
func (im *Importer) findNew(ctx context.Context, kind, name string) (int64, string, error) {
	name = newName(kind, name)
	if kind == "calendar" {
		var rid string
		err := im.st.DB.QueryRowContext(ctx,
			`SELECT remote_id FROM calendars WHERE user_id = ? AND account_id IS NULL AND name = ?`, im.user, name).Scan(&rid)
		if err != nil {
			return 0, "", nil // keiner vorhanden
		}
		return 0, rid, nil
	}
	regs, err := im.st.ListRegisters(ctx, im.user)
	if err != nil {
		return 0, "", err
	}
	for _, r := range regs {
		if r.Kind == kind && !r.Default && r.Name == name {
			return r.ID, "", nil
		}
	}
	return 0, "", nil
}

func (im *Importer) ensureNew(ctx context.Context, kind, name string) (int64, string, error) {
	if kind == "calendar" {
		c, err := im.st.EnsureLocalCalendar(ctx, im.user, newName(kind, name))
		if err != nil {
			return 0, "", err
		}
		return 0, c.RemoteID, nil
	}
	id, _, err := im.findNew(ctx, kind, name)
	if err != nil || id != 0 {
		return id, "", err
	}
	r, err := im.st.CreateRegister(ctx, im.user, store.Register{Kind: kind, Name: newName(kind, name)})
	if err != nil {
		return 0, "", err
	}
	return r.ID, "", nil
}

// existing liefert die Schlüssel der Einträge, die im Ziel schon stehen.
// regID 0 und calID "" bedeuten das Standardregister bzw. den Hauptkalender.
func (im *Importer) existing(ctx context.Context, kind string, regID int64, calID string) (map[string]bool, error) {
	reg := "register_id IS NULL"
	args := []any{im.user}
	if regID != 0 {
		reg = "register_id = ?"
		args = append(args, regID)
	}
	var q string
	switch kind {
	case "calendar":
		reg = "calendar_id IN ('', 'primary')"
		args = []any{im.user}
		if calID != "" {
			reg = "calendar_id = ?"
			args = append(args, calID)
		}
		q = `SELECT substr(starts_at, 1, 16), title FROM events WHERE user_id = ? AND deleted_at IS NULL AND ` + reg
	case "todo":
		q = `SELECT COALESCE(due_date, ''), title FROM tasks WHERE user_id = ? AND deleted_at IS NULL AND ` + reg
	case "addresses":
		q = `SELECT given_name || '|' || family_name, organization FROM contacts WHERE user_id = ? AND deleted_at IS NULL AND ` + reg
	case "notes":
		q = `SELECT title, body FROM notes WHERE user_id = ? AND deleted_at IS NULL AND ` + reg
	case "planner":
		q = `SELECT first_day || '|' || last_day, title FROM planner_entries WHERE user_id = ? AND deleted_at IS NULL AND ` + reg
	case "anniversaries":
		q = `SELECT printf('%02d-%02d', month, day), title FROM anniversaries WHERE user_id = ? AND deleted_at IS NULL AND ` + reg
	case "calls":
		q = `SELECT substr(call_at, 1, 16), person FROM calls WHERE user_id = ? AND deleted_at IS NULL AND ` + reg
	default:
		return nil, fmt.Errorf("unbekannter Bereich %q", kind)
	}
	rows, err := im.st.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			return nil, err
		}
		have[key(a, b)] = true
	}
	return have, rows.Err()
}

// key vereinheitlicht Schreibweise und Leerraum für den Vergleich.
func key(parts ...string) string {
	for i, p := range parts {
		parts[i] = strings.ToLower(strings.Join(strings.Fields(p), " "))
	}
	return strings.Join(parts, "\x1f")
}

func personKey(given, family, org string) string { return key(given, family, org) }

// ---------- Umwandlung ----------

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// splitTitle trennt die erste Zeile (Titel) vom Rest (Notiz).
func splitTitle(s string) (string, string) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	t, rest, _ := strings.Cut(s, "\n")
	t = strings.TrimSpace(t)
	if utf8.RuneCountInString(t) > 200 {
		return clip(t, 200), s
	}
	return t, strings.TrimSpace(rest)
}

func withCategories(notes string, cats []string) string {
	if len(cats) == 0 {
		return notes
	}
	line := "Kategorien: " + strings.Join(cats, ", ")
	if notes == "" {
		return line
	}
	return notes + "\n\n" + line
}

// local deutet die Wanduhrzeit aus Organizer in der gewünschten Zone.
func local(t time.Time, loc *time.Location) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, loc)
}

var phoneLabels = map[string]string{"Geschäftlich": "work", "Privat": "home", "Mobil": "mobile", "Andere": "other"}

func (im *Importer) items(opt Options) map[string][]item {
	loc := opt.Location
	if loc == nil {
		loc = time.Local
	}
	tz := loc.String()
	if tz == "Local" {
		tz = "" // keine benannte Zone bekannt
	}
	b := im.book
	out := map[string][]item{}
	untitled := "(ohne Titel)"

	for _, e := range b.Events {
		t, notes := splitTitle(e.Title)
		if t == "" {
			t = untitled
		}
		s, en := local(e.Start, loc), local(e.End, loc)
		if en.Before(s) {
			en = s
		}
		ev := store.Event{Title: t, Notes: clip(withCategories(notes, e.Categories), 20_000), Start: s, End: en, TimeZone: tz}
		out["calendar"] = append(out["calendar"], item{key(s.UTC().Format("2006-01-02T15:04"), t), t, ev})
	}

	for _, a := range b.Activities {
		t, notes := splitTitle(a.Title)
		if t == "" {
			t = untitled
		}
		tk := store.Task{Title: t, Notes: clip(withCategories(notes, a.Categories), 20_000), Priority: a.Priority}
		due := ""
		if d := a.Due; d != nil {
			due = d.Format("2006-01-02")
			tk.Due = &due
		} else if s := a.Start; s != nil {
			due = s.Format("2006-01-02")
			tk.Due = &due
		}
		if a.Done != nil {
			done := local(*a.Done, loc)
			tk.Done, tk.DoneAt = true, &done
		}
		out["todo"] = append(out["todo"], item{key(due, t), t, tk})
	}

	for _, c := range b.Contacts {
		sc := store.Contact{GivenName: c.GivenName, FamilyName: c.FamilyName, Organization: c.Company, JobTitle: clip(c.Position, 500)}
		if c.Birthday != nil {
			bd := c.Birthday.Format("2006-01-02")
			sc.Birthday = &bd
		}
		var extra []string
		add := func(label, v string) {
			if v != "" {
				extra = append(extra, label+": "+v)
			}
		}
		if c.Salutation != "Herr" && c.Salutation != "Frau" {
			add("Anrede", c.Salutation)
		}
		add("Abteilung", c.Department)
		add("Assistent", c.Assistant)
		add("Partner", c.Partner)
		notes := c.Notes
		if len(extra) > 0 {
			notes = strings.TrimSpace(notes + "\n\n" + strings.Join(extra, "\n"))
		}
		sc.Notes = clip(withCategories(notes, c.Categories), 20_000)
		field := func(kind string, f or6.Field) store.ContactField {
			l := f.Label
			if m, ok := phoneLabels[l]; ok {
				l = m
			}
			return store.ContactField{Kind: kind, Label: l, Value: clip(f.Value, 500)}
		}
		for _, f := range c.Phones {
			sc.Fields = append(sc.Fields, field("phone", f))
		}
		for _, f := range c.Emails {
			sc.Fields = append(sc.Fields, field("email", f))
		}
		for _, f := range c.URLs {
			sc.Fields = append(sc.Fields, field("url", f))
		}
		for _, a := range c.Addresses {
			var lines []string
			for _, l := range []string{a.Street, strings.TrimSpace(a.Zip + " " + a.City), a.State, a.Country} {
				if l = strings.TrimSpace(l); l != "" {
					lines = append(lines, l)
				}
			}
			sc.Fields = append(sc.Fields, field("address", or6.Field{Label: a.Label, Value: strings.Join(lines, "\n")}))
		}
		if len(sc.Fields) > 50 {
			sc.Fields = sc.Fields[:50]
		}
		title := strings.TrimSpace(c.GivenName + " " + c.FamilyName)
		if title == "" {
			title = c.Company
		}
		out["addresses"] = append(out["addresses"], item{key(c.GivenName+"|"+c.FamilyName, c.Company), title, sc})
	}

	for _, n := range b.Notes {
		t := n.Title
		if t == "" {
			t, _ = splitTitle(n.Text)
		}
		t = clip(t, 500)
		body := withCategories(n.Text, n.Categories)
		out["notes"] = append(out["notes"], item{key(t, body), t, store.Note{Title: t, Body: body, Position: n.Page}})
	}

	for _, p := range b.Planner {
		var parts []string
		if p.Key != "" {
			parts = append(parts, p.Key)
		}
		if n := strings.Join(strings.Fields(strings.ReplaceAll(p.Notes, "\n", " / ")), " "); n != "" {
			parts = append(parts, n)
		}
		t := clip(strings.Join(parts, ": "), 500)
		if t == "" {
			t = untitled
		}
		f, l := p.First.Format("2006-01-02"), p.Last.Format("2006-01-02")
		color := store.PlannerColors[p.KeyIndex%len(store.PlannerColors)]
		out["planner"] = append(out["planner"], item{key(f+"|"+l, t), t, store.PlannerEntry{Title: t, FirstDay: f, LastDay: l, Color: color}})
	}

	for _, a := range b.Anniversaries {
		t, _ := splitTitle(a.Title)
		if t == "" {
			t = untitled
		}
		y := a.Date.Year()
		an := store.Anniversary{Title: clip(t, 500), Month: int(a.Date.Month()), Day: a.Date.Day(), Year: &y}
		out["anniversaries"] = append(out["anniversaries"], item{key(fmt.Sprintf("%02d-%02d", an.Month, an.Day), an.Title), an.Title, an})
	}

	for _, c := range b.Calls {
		name := strings.TrimSpace(c.GivenName + " " + c.FamilyName)
		person := name
		if c.Firm != "" {
			if person != "" {
				person += ", "
			}
			person += c.Firm
		}
		phone := strings.TrimSpace(c.Phone)
		if c.Extension != "" {
			if !strings.HasSuffix(phone, "-") && phone != "" {
				phone += "-"
			}
			phone += c.Extension
		}
		if c.AreaCode != "" {
			phone = c.AreaCode + " " + phone
		}
		status := map[string]string{"Erreicht": "done", "Rufe zurück": "callback", "Geplant": "planned"}[c.Status]
		if status == "" {
			status = "done" // Organizer: Anruf ohne Status = erledigter Eintrag im Protokoll
		}
		at := local(c.Time, loc)
		title := person
		if title == "" {
			title, _ = splitTitle(c.Notes)
		}
		cl := store.Call{At: at, Person: clip(person, 500), Phone: clip(phone, 100), Status: status,
			Notes: clip(withCategories(strings.TrimSpace(strings.ReplaceAll(c.Notes, "\r\n", "\n")), c.Categories), 20_000)}
		out["calls"] = append(out["calls"], item{key(at.UTC().Format("2006-01-02T15:04"), cl.Person), title,
			struct {
				store.Call
				link string
			}{cl, personKey(c.GivenName, c.FamilyName, c.Firm)}})
	}
	return out
}

func (im *Importer) create(ctx context.Context, kind string, it item, regID int64, calID string, contacts map[string]int64) (int64, error) {
	switch v := it.v.(type) {
	case store.Event:
		v.CalendarID = calID
		r, err := im.st.CreateEvent(ctx, im.user, v)
		return idOf(r, err, func() int64 { return r.ID })
	case store.Task:
		v.RegisterID = regID
		r, err := im.st.CreateTask(ctx, im.user, v)
		return idOf(r, err, func() int64 { return r.ID })
	case store.Contact:
		v.RegisterID = regID
		r, err := im.st.CreateContact(ctx, im.user, v)
		return idOf(r, err, func() int64 { return r.ID })
	case store.Note:
		v.RegisterID = regID
		r, err := im.st.CreateNote(ctx, im.user, v)
		return idOf(r, err, func() int64 { return r.ID })
	case store.PlannerEntry:
		v.RegisterID = regID
		r, err := im.st.CreatePlanner(ctx, im.user, v)
		return idOf(r, err, func() int64 { return r.ID })
	case store.Anniversary:
		v.RegisterID = regID
		r, err := im.st.CreateAnniversary(ctx, im.user, v)
		return idOf(r, err, func() int64 { return r.ID })
	case struct {
		store.Call
		link string
	}:
		c := v.Call
		c.RegisterID = regID
		if id := contacts[v.link]; id != 0 {
			c.ContactID = &id
		}
		r, err := im.st.CreateCall(ctx, im.user, c)
		return idOf(r, err, func() int64 { return r.ID })
	}
	return 0, fmt.Errorf("unbekannter Bereich %q", kind)
}

func idOf[T any](r *T, err error, id func() int64) (int64, error) {
	if err != nil {
		return 0, err
	}
	return id(), nil
}

// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

// Package or6 liest Dateien von Lotus Organizer 6 (.or6) direkt, ohne das
// alte Programm.
//
// Das Format ist nicht offiziell beschrieben; dieser Leser beruht auf eigener
// Untersuchung und dem Vergleich mit Exporten aus Organizer 6.1:
//
//   - Verschlüsselung: Die Datei besteht aus 16-Bit-Wörtern (big-endian), jedes
//     um ein Bit nach rechts gedreht. Zum Lesen wird jedes Wort um ein Bit nach
//     links gedreht.
//   - Blöcke: Die entschlüsselte Datei ist ein Speicher aus Blöcken. Jeder Block
//     beginnt mit u32 Kennung, u32 eigener Adresse und u32 Länge (little-endian).
//     Belegte Datensätze haben die Kennung 0x0000tt00 mit der Tabellennummer tt;
//     freie oder überholte Blöcke eine negative Kennung.
//   - Datensätze: Ab Byte 40 stehen u32 Anzahl der Felder, 8 Byte Zeitpunkt der
//     letzten Änderung und das Feldverzeichnis aus Einträgen (u16 Feldnummer,
//     u16 Größe, u32 Wert). Bis 4 Byte steht der Wert direkt im Eintrag, sonst
//     ist er ein Verweis auf eine Stelle im Block.
//   - Text ist UTF-16LE mit abschließendem Nullzeichen; Zeitpunkte sind u16 Jahr,
//     u8 Monat, Tag, Stunde, Minute, Sekunde. Das Jahr 2 bedeutet „kein Datum“.
package or6

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

// Tabellennummern der Bereiche.
const (
	TableCalendar      = 1
	TablePlanner       = 2
	TableActivities    = 3
	TableContacts      = 4
	TableNotes         = 5
	TableAnniversaries = 6
	TableCalls         = 7
)

// Decode entschlüsselt den Inhalt einer .or6-Datei.
func Decode(raw []byte) []byte {
	out := make([]byte, len(raw))
	copy(out, raw)
	for i := 0; i+1 < len(out); i += 2 {
		w := binary.BigEndian.Uint16(out[i:])
		binary.BigEndian.PutUint16(out[i:], w<<1|w>>15)
	}
	return out
}

// Record ist ein Datensatz einer Tabelle.
type Record struct {
	Table    int
	Sub      int // unterstes Byte der Kennung: 0 Datensatz, 0x10 Notizseite, 1 Kopf der Tabelle
	Offset   int
	Modified time.Time
	Fields   map[int][]byte
}

// ErrNotOrganizer meldet, dass die Datei nicht wie eine Organizer-Datei aussieht.
var ErrNotOrganizer = errors.New("keine Datei von Lotus Organizer 6 (oder ein unbekanntes Format)")

// Records liefert alle belegten Datensätze aus entschlüsselten Daten.
func Records(d []byte) ([]Record, error) {
	var out []Record
	for p := 0; p+52 <= len(d); p += 4 {
		if binary.LittleEndian.Uint32(d[p+4:]) != uint32(p) {
			continue
		}
		tag := binary.LittleEndian.Uint32(d[p:])
		ln := int(binary.LittleEndian.Uint32(d[p+8:]))
		sub := int(tag & 0xFF)
		if tag&0xFFFF0000 != 0 || (sub != 0 && sub != 1 && sub != 0x10) || ln < 52 || ln > 0x200000 || p+ln > len(d) {
			continue // frei, überholt, Verwaltung oder unplausibel
		}
		r, ok := parseRecord(d[p:p+ln], int(tag>>8&0xFF))
		if !ok {
			continue
		}
		r.Sub = sub
		r.Offset = p
		out = append(out, r)
		p += (ln+3)&^3 - 4 // Blockinhalt überspringen (die Schleife addiert 4)
	}
	if len(out) == 0 {
		return nil, ErrNotOrganizer
	}
	return out, nil
}

func parseRecord(b []byte, table int) (Record, bool) {
	n := int(binary.LittleEndian.Uint32(b[40:]))
	if n <= 0 || n > 300 || 52+8*n > len(b) {
		return Record{}, false
	}
	r := Record{Table: table, Fields: make(map[int][]byte, n)}
	r.Modified, _ = parseTime(b[44:52])
	for i := 0; i < n; i++ {
		e := b[52+8*i:]
		fid := int(binary.LittleEndian.Uint16(e))
		size := int(binary.LittleEndian.Uint16(e[2:]))
		val := e[4:8]
		if size <= 4 {
			r.Fields[fid] = append([]byte(nil), val[:size]...)
			continue
		}
		off := int(binary.LittleEndian.Uint32(val))
		if off < 0 || off+size > len(b) {
			continue // Verweis außerhalb des Blocks (noch nicht unterstützt)
		}
		r.Fields[fid] = b[off : off+size]
	}
	return r, true
}

// parseTime liest einen 8-Byte-Zeitpunkt. ok ist false für „kein Datum“.
func parseTime(v []byte) (time.Time, bool) {
	if len(v) < 7 {
		return time.Time{}, false
	}
	y := int(binary.LittleEndian.Uint16(v))
	mo, da, h, mi, s := int(v[2]), int(v[3]), int(v[4]), int(v[5]), int(v[6])
	if y < 1900 || y > 2200 || mo < 1 || mo > 12 || da < 1 || da > 31 || h > 24 || mi > 59 || s > 59 {
		return time.Time{}, false
	}
	return time.Date(y, time.Month(mo), da, h, mi, s, 0, time.Local), true
}

// Time liefert ein Datumsfeld (in Ortszeit, wie Organizer sie speichert).
func (r *Record) Time(fid int) (time.Time, bool) {
	v, ok := r.Fields[fid]
	if !ok || len(v) != 8 {
		return time.Time{}, false
	}
	return parseTime(v)
}

// Int liefert ein Zahlenfeld (bis 4 Byte).
func (r *Record) Int(fid int) (int, bool) {
	v, ok := r.Fields[fid]
	if !ok || len(v) == 0 || len(v) > 4 {
		return 0, false
	}
	var x uint32
	for i := len(v) - 1; i >= 0; i-- {
		x = x<<8 | uint32(v[i])
	}
	return int(x), true
}

// Text liefert ein Textfeld. Kurze Texte (bis zwei Zeichen) liegen direkt im
// Verzeichnis; Felder, die nur 0 enthalten, gelten als leer.
func (r *Record) Text(fid int) string {
	v, ok := r.Fields[fid]
	if !ok || len(v) < 2 || len(v)%2 != 0 {
		return ""
	}
	u := make([]uint16, 0, len(v)/2)
	for i := 0; i+1 < len(v); i += 2 {
		c := binary.LittleEndian.Uint16(v[i:])
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return repair(string(utf16.Decode(u)))
}

// List liefert ein Feld mit mehreren Texten (durch U+0000 getrennt), etwa die
// Telefonnummern eines Kontakts. Leere Plätze bleiben als "" erhalten, damit die
// Position (Geschäftlich, Privat …) stimmt; Platzhalter aus Leerzeichen gelten als leer.
func (r *Record) List(fid int) []string {
	v, ok := r.Fields[fid]
	if !ok || len(v) < 2 {
		return nil
	}
	u := make([]uint16, 0, len(v)/2)
	for i := 0; i+1 < len(v); i += 2 {
		u = append(u, binary.LittleEndian.Uint16(v[i:]))
	}
	parts := strings.Split(string(utf16.Decode(u)), "\x00")
	for len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(repair(parts[i]))
	}
	return parts
}

// Text8 liefert ein Feld mit 8-Bit-Text (Windows-1252), etwa den Inhalt einer Notizseite.
func (r *Record) Text8(fid int) string {
	v := r.Fields[fid]
	if i := indexByte(v, 0); i >= 0 {
		v = v[:i]
	}
	return decode1252(v)
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}

// Die Zeichen 0x80–0x9F weichen in Windows-1252 von Latin-1 ab.
var cp1252 = [32]rune{'€', 0x81, '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', 0x8D, 'Ž', 0x8F,
	0x90, '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', 0x9D, 'ž', 'Ÿ'}

func decode1252(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		if c >= 0x80 && c < 0xA0 {
			sb.WriteRune(cp1252[c-0x80])
		} else {
			sb.WriteRune(rune(c))
		}
	}
	return sb.String()
}

// Alte Einträge (etwa vom Palm-Abgleich) enthalten Umlaute im DOS-Zeichensatz
// CP850, die als Steuerzeichen U+0080…U+009F ankommen.
var cp850 = map[rune]rune{
	0x81: 'ü', 0x84: 'ä', 0x94: 'ö', 0x8E: 'Ä', 0x99: 'Ö', 0x9A: 'Ü', 0x82: 'é', 0x8A: 'è', 0x85: 'à',
}

func repair(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r >= 0x80 && r <= 0x9F }) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r >= 0x80 && r <= 0x9F {
			if f, ok := cp850[r]; ok {
				return f
			}
			return -1
		}
		return r
	}, s)
}

// ---------- Bereiche ----------

// Event ist ein Termin.
type Event struct {
	Start, End time.Time
	Title      string
	Categories []string
	Modified   time.Time
}

// Activity ist eine Aufgabe („Aktivität“).
type Activity struct {
	Start, Due *time.Time
	Done       *time.Time
	Title      string
	Priority   int // wie LetsOrganize: 3 hoch … 0 keine
	Categories []string
	Modified   time.Time
}

// Anniversary ist ein Jahrestag.
type Anniversary struct {
	Date       time.Time
	Title      string
	Categories []string
}

// Call ist ein Eintrag im Register „Anrufe“.
type Call struct {
	Time                        time.Time
	Notes                       string
	Phone, AreaCode, Country    string
	Extension                   string // Durchwahl
	GivenName, FamilyName, Firm string
	Status                      string
	Categories                  []string
}

// Label einer Position in den Listen eines Kontakts (Telefon, E-Mail, Webseite).
// Die Namen folgen den Exportspalten von Organizer 6.
var (
	phoneSlots = []string{"Geschäftlich", "Geschäftlich 2", "Geschäftlich 3", "Privat", "Privat 2", "Privat 3",
		"Fax geschäftlich", "Fax geschäftlich 2", "Fax geschäftlich 3", "Fax privat", "Autotelefon", "Mobil",
		"Pager", "Assistent", "Schule", "", "ISDN", "Andere"}
	emailSlots   = []string{"Geschäftlich", "Geschäftlich 2", "Geschäftlich 3", "Privat", "Schule", "Andere"}
	urlSlots     = []string{"Geschäftlich", "Geschäftlich 2", "Geschäftlich 3", "Privat", "Schule", "Andere"}
	addressSlots = []string{"Geschäftlich", "Privat", "Geschäftlich 2", "Geschäftlich 3", "Privat 2", "Privat 3", "Allgemein"}
)

// Field ist ein Eintrag eines Kontakts mit Bezeichnung, z. B. Telefon „Mobil“.
type Field struct {
	Slot  int    // Position in Organizer (siehe phoneSlots usw.)
	Label string // deutsche Bezeichnung wie im Original
	Value string
}

// Address ist eine Anschrift eines Kontakts.
type Address struct {
	Slot                              int
	Label                             string
	Street, Zip, City, State, Country string
}

// Contact ist ein Eintrag im Adressbuch.
type Contact struct {
	Salutation, GivenName, FamilyName string
	Position, Department, Company     string
	Assistant, Partner                string
	Birthday                          *time.Time
	Notes                             string
	Phones, Emails, URLs              []Field
	Addresses                         []Address
	Categories                        []string
	Modified                          time.Time
}

// Note ist eine Seite im Notizbuch. Text ist der Inhalt als einfacher Text
// (RTF wird umgewandelt).
type Note struct {
	Title      string
	Text       string
	Page       int
	Categories []string
	Modified   time.Time
}

// PlannerEntry ist ein Zeitraum im Jahresplaner. Key ist der Name des
// Planerschlüssels (z. B. „Urlaub“), KeyIndex seine Nummer.
type PlannerEntry struct {
	First, Last time.Time
	Notes       string
	Key         string
	KeyIndex    int
	Row         int
	Categories  []string
}

// Book ist der gelesene Inhalt einer Datei.
type Book struct {
	Events        []Event
	Activities    []Activity
	Anniversaries []Anniversary
	Calls         []Call
	Contacts      []Contact
	Notes         []Note
	Planner       []PlannerEntry
	PlannerKeys   []string
	Tables        map[int]int // Anzahl Datensätze je Tabelle, zur Kontrolle
}

func categories(r *Record) []string {
	s := r.Text(3)
	if s == "" {
		return nil
	}
	var out []string
	for _, c := range strings.Split(s, ";") {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, c)
		}
	}
	return out
}

func timePtr(r *Record, fid int) *time.Time {
	if t, ok := r.Time(fid); ok {
		return &t
	}
	return nil
}

// Organizer: 0 = Priorität 1 (höchste) … 3 = keine.
func priority(r *Record) int {
	p, ok := r.Int(18)
	if !ok || p > 2 {
		return 0
	}
	return 3 - p
}

// Parse liest den rohen (verschlüsselten) Inhalt einer .or6-Datei.
func Parse(raw []byte) (*Book, error) {
	if len(raw) < 1024 {
		return nil, ErrNotOrganizer
	}
	recs, err := Records(Decode(raw))
	if err != nil {
		return nil, err
	}
	b := &Book{Tables: map[int]int{}}
	for i := range recs {
		r := &recs[i]
		if r.Sub == 1 {
			if r.Table == TablePlanner {
				b.PlannerKeys = r.List(10)
			}
			continue
		}
		b.Tables[r.Table]++
		switch r.Table {
		case TablePlanner:
			f, ok1 := r.Time(7)
			l, ok2 := r.Time(8)
			if !ok1 {
				continue
			}
			if !ok2 || l.Before(f) {
				l = f
			}
			k, _ := r.Int(19)
			row, _ := r.Int(18)
			b.Planner = append(b.Planner, PlannerEntry{First: f, Last: l, Notes: strings.TrimRight(r.Text(9), "\r\n "),
				KeyIndex: k, Row: row, Categories: categories(r)})
		case TableContacts:
			if c, ok := parseContact(r); ok {
				b.Contacts = append(b.Contacts, c)
			}
		case TableNotes:
			title := strings.TrimSpace(r.Text(7))
			text := r.Text8(8)
			if strings.HasPrefix(text, "{\\rtf") {
				text = RTFText(text)
			}
			text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
			if title == "" && text == "" {
				continue
			}
			page, _ := r.Int(9)
			mod := r.Modified
			if t, ok := r.Time(12); ok {
				mod = t
			}
			b.Notes = append(b.Notes, Note{Title: title, Text: text, Page: page, Categories: categories(r), Modified: mod})
		case TableCalendar:
			s, ok1 := r.Time(7)
			e, ok2 := r.Time(8)
			if !ok1 {
				continue
			}
			if !ok2 || e.Before(s) {
				e = s
			}
			b.Events = append(b.Events, Event{Start: s, End: e, Title: strings.TrimRight(r.Text(9), "\r\n "),
				Categories: categories(r), Modified: r.Modified})
		case TableActivities:
			a := Activity{Start: timePtr(r, 7), Due: timePtr(r, 8), Done: timePtr(r, 19),
				Title: strings.TrimRight(r.Text(9), "\r\n "), Priority: priority(r), Categories: categories(r), Modified: r.Modified}
			b.Activities = append(b.Activities, a)
		case TableAnniversaries:
			t, ok := r.Time(7)
			if !ok {
				continue
			}
			b.Anniversaries = append(b.Anniversaries, Anniversary{Date: t, Title: strings.TrimSpace(r.Text(9)), Categories: categories(r)})
		case TableCalls:
			t, _ := r.Time(7)
			b.Calls = append(b.Calls, Call{Time: t, Notes: strings.TrimRight(r.Text(9), "\r\n "),
				Phone: r.Text(18), GivenName: r.Text(19), FamilyName: r.Text(20), Firm: r.Text(21),
				Status: r.Text(22), AreaCode: r.Text(25), Country: r.Text(26), Extension: r.Text(28), Categories: categories(r)})
		}
	}
	for i := range b.Planner {
		if k := b.Planner[i].KeyIndex; k < len(b.PlannerKeys) {
			b.Planner[i].Key = strings.TrimSpace(b.PlannerKeys[k])
		}
	}
	sort.SliceStable(b.Events, func(i, j int) bool { return b.Events[i].Start.Before(b.Events[j].Start) })
	sort.SliceStable(b.Planner, func(i, j int) bool { return b.Planner[i].First.Before(b.Planner[j].First) })
	sort.SliceStable(b.Notes, func(i, j int) bool { return b.Notes[i].Page < b.Notes[j].Page })
	return b, nil
}

// Summary beschreibt den Inhalt in einer Zeile.
func (b *Book) Summary() string {
	return fmt.Sprintf("%d Termine, %d Aktivitäten, %d Adressen, %d Notizen, %d Planereinträge, %d Jahrestage, %d Anrufe",
		len(b.Events), len(b.Activities), len(b.Contacts), len(b.Notes), len(b.Planner), len(b.Anniversaries), len(b.Calls))
}

func slotLabel(names []string, i int) string {
	if i < len(names) && names[i] != "" {
		return names[i]
	}
	return "Andere"
}

func fieldList(r *Record, fid int, names []string, ext []string) []Field {
	var out []Field
	for i, v := range r.List(fid) {
		if v == "" {
			continue
		}
		if i < len(ext) && ext[i] != "" {
			v += "-" + ext[i]
		}
		out = append(out, Field{Slot: i, Label: slotLabel(names, i), Value: v})
	}
	return out
}

func at(l []string, i int) string {
	if i < len(l) {
		return l[i]
	}
	return ""
}

func parseContact(r *Record) (Contact, bool) {
	c := Contact{
		Salutation: strings.TrimSpace(r.Text(16)), GivenName: strings.TrimSpace(r.Text(17)), FamilyName: strings.TrimSpace(r.Text(19)),
		Position: strings.TrimSpace(r.Text(22)), Company: strings.TrimSpace(r.Text(23)), Department: strings.TrimSpace(r.Text(25)),
		Assistant: strings.TrimSpace(r.Text(27)), Partner: strings.TrimSpace(r.Text(43)),
		Notes: strings.TrimSpace(strings.ReplaceAll(r.Text(39), "\r\n", "\n")), Categories: categories(r), Modified: r.Modified,
		Birthday: timePtr(r, 41),
	}
	if c.GivenName == "" && c.FamilyName == "" && c.Company == "" {
		return c, false // leere Karte
	}
	c.Phones = fieldList(r, 33, phoneSlots, r.List(34))
	c.Emails = fieldList(r, 35, emailSlots, nil)
	c.URLs = fieldList(r, 37, urlSlots, nil)
	st, ci, sa, zi, co := r.List(28), r.List(29), r.List(30), r.List(31), r.List(32)
	n := max(len(st), len(ci), len(sa), len(zi), len(co))
	for i := 0; i < n; i++ {
		a := Address{Slot: i, Label: slotLabel(addressSlots, i), Street: at(st, i), City: at(ci, i), State: at(sa, i), Zip: at(zi, i), Country: at(co, i)}
		if a.Street+a.City+a.State+a.Zip+a.Country != "" {
			c.Addresses = append(c.Addresses, a)
		}
	}
	return c, true
}

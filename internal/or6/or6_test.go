// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

package or6

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

// encode ist die Umkehrung von Decode (nur für Tests).
func encode(d []byte) []byte {
	out := append([]byte(nil), d...)
	for i := 0; i+1 < len(out); i += 2 {
		w := binary.BigEndian.Uint16(out[i:])
		binary.BigEndian.PutUint16(out[i:], w>>1|w<<15)
	}
	return out
}

type field struct {
	id   int
	data []byte
}

func u16(s string) []byte {
	var b []byte
	for _, c := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return append(b, 0, 0)
}

func ts(y, mo, d, h, mi int) []byte {
	b := binary.LittleEndian.AppendUint16(nil, uint16(y))
	return append(b, byte(mo), byte(d), byte(h), byte(mi), 0, 0)
}

func num(v uint32, size int) []byte {
	return binary.LittleEndian.AppendUint32(nil, v)[:size]
}

// block baut einen Datensatz wie Organizer 6 an der Adresse at.
func block(at int, tag uint32, fields []field) []byte {
	head := make([]byte, 52)
	binary.LittleEndian.PutUint32(head[0:], tag)
	binary.LittleEndian.PutUint32(head[4:], uint32(at))
	binary.LittleEndian.PutUint32(head[40:], uint32(len(fields)))
	copy(head[44:], ts(2011, 8, 23, 9, 48))
	dir := make([]byte, 8*len(fields))
	data := []byte{}
	base := 52 + len(dir)
	for i, f := range fields {
		binary.LittleEndian.PutUint16(dir[8*i:], uint16(f.id))
		binary.LittleEndian.PutUint16(dir[8*i+2:], uint16(len(f.data)))
		if len(f.data) <= 4 {
			copy(dir[8*i+4:], f.data)
		} else {
			binary.LittleEndian.PutUint32(dir[8*i+4:], uint32(base+len(data)))
			data = append(data, f.data...)
		}
	}
	b := append(append(head, dir...), data...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	binary.LittleEndian.PutUint32(b[8:], uint32(len(b)))
	return b
}

func TestParseSynthetic(t *testing.T) {
	file := make([]byte, 2048)
	put := func(at int, tag uint32, f []field) int {
		b := block(at, tag, f)
		copy(file[at:], b)
		return at + len(b)
	}
	at := 64
	at = put(at, TableCalendar<<8, []field{{3, num(0, 4)}, {7, ts(2011, 10, 6, 14, 30)}, {8, ts(2011, 10, 6, 15, 30)},
		{9, u16("Projekt - Speicher umstellen\r\n")}, {15, num(1, 2)}})
	at = put(at, 0xFFFFFFFC, []field{{7, ts(2011, 12, 1, 10, 0)}, {9, u16("überholte Fassung")}})
	at = put(at, TableActivities<<8, []field{{3, u16("Ideen")}, {7, ts(2002, 2, 2, 2, 2)}, {8, ts(2002, 3, 1, 18, 0)},
		{9, u16("ctl abschließen, Bez\u0081ge pr\u0081fen")}, {18, num(0, 2)}, {19, ts(2002, 3, 1, 0, 0)}})
	at = put(at, TableAnniversaries<<8, []field{{7, ts(1998, 1, 8, 0, 0)}, {9, u16("Geburtstag Andreas")}})
	put(at, TableCalls<<8, []field{{7, ts(2026, 11, 29, 10, 40)}, {9, u16("Wg. Support")}, {18, u16("1234567")},
		{19, u16("Erika")}, {20, u16("Mustermann")}, {22, u16("Geplant")}, {25, u16("030")}})

	b, err := Parse(encode(file))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Events) != 1 || b.Events[0].Title != "Projekt - Speicher umstellen" || b.Events[0].Start.Hour() != 14 {
		t.Errorf("Termine: %+v", b.Events)
	}
	a := b.Activities[0]
	if a.Title != "ctl abschließen, Bezüge prüfen" || a.Priority != 3 || a.Done == nil || a.Due == nil || a.Categories[0] != "Ideen" {
		t.Errorf("Aktivität: %+v", a)
	}
	if b.Anniversaries[0].Title != "Geburtstag Andreas" || b.Anniversaries[0].Date.Month() != 1 {
		t.Errorf("Jahrestag: %+v", b.Anniversaries)
	}
	if c := b.Calls[0]; c.FamilyName != "Mustermann" || c.Phone != "1234567" || c.AreaCode != "030" || c.Status != "Geplant" {
		t.Errorf("Anruf: %+v", c)
	}
	if b.Summary() != "1 Termine, 1 Aktivitäten, 1 Jahrestage, 1 Anrufe" {
		t.Errorf("Zusammenfassung: %s", b.Summary())
	}
}

func TestNotOrganizer(t *testing.T) {
	if _, err := Parse([]byte("PK\x03\x04 keine Organizer-Datei")); err == nil {
		t.Error("kurze Datei akzeptiert")
	}
	if _, err := Parse(make([]byte, 4096)); err == nil {
		t.Error("leere Datei akzeptiert")
	}
}

// TestRealFile prüft gegen eine echte Datei, wenn LETSORGANIZE_OR6 auf sie zeigt.
// Die Datei gehört nicht ins Repository (persönliche Daten).
func TestRealFile(t *testing.T) {
	path := os.Getenv("LETSORGANIZE_OR6")
	if path == "" {
		t.Skip("LETSORGANIZE_OR6 nicht gesetzt")
	}
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(b.Summary(), b.Tables)
	if len(b.Events) == 0 {
		t.Error("keine Termine gefunden")
	}
}

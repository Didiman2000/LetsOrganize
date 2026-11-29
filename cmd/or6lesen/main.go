// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

// or6lesen liest eine Datei von Lotus Organizer 6 und zeigt, was darin steht –
// zum Prüfen vor einem Import. Aufruf: go run ./cmd/or6lesen Datei.or6 [-alle]
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/Didiman2000/LetsOrganize/internal/or6"
)

func main() {
	all := flag.Bool("alle", false, "alle Einträge zeigen statt nur der ersten fünf je Bereich")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "Aufruf: or6lesen [-alle] Datei.or6")
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	raw, err := os.ReadFile(flag.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	b, err := or6.Parse(raw)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	limit := 5
	if *all {
		limit = 1 << 30
	}
	short := func(s string) string {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", " / "), "\n", " / ")
		if r := []rune(s); len(r) > 70 {
			return string(r[:70]) + "…"
		}
		return s
	}
	const day = "02.01.2006"
	const minute = "02.01.2006 15:04"
	fmt.Println(b.Summary())
	fmt.Println("\nKalender:")
	for i, e := range b.Events {
		if i == limit {
			break
		}
		fmt.Printf("  %s – %s  %s\n", e.Start.Format(minute), e.End.Format("15:04"), short(e.Title))
	}
	fmt.Println("\nAktivitäten:")
	for i, a := range b.Activities {
		if i == limit {
			break
		}
		due, done := "–", ""
		if a.Due != nil {
			due = a.Due.Format(day)
		}
		if a.Done != nil {
			done = " (erledigt " + a.Done.Format(day) + ")"
		}
		fmt.Printf("  fällig %s, Priorität %d%s  %s\n", due, a.Priority, done, short(a.Title))
	}
	fmt.Println("\nJahrestage:")
	for i, a := range b.Anniversaries {
		if i == limit {
			break
		}
		fmt.Printf("  %s  %s\n", a.Date.Format(day), short(a.Title))
	}
	fmt.Println("\nAnrufe:")
	for i, c := range b.Calls {
		if i == limit {
			break
		}
		fmt.Printf("  %s  %s %s %s  %s %s  %s\n", c.Time.Format(minute), c.GivenName, c.FamilyName, c.Firm, c.AreaCode, c.Phone, short(c.Notes))
	}
	fmt.Println("\nAdressen:")
	for i, c := range b.Contacts {
		if i == limit {
			break
		}
		var tel []string
		for _, p := range c.Phones {
			tel = append(tel, p.Label+" "+p.Value)
		}
		fmt.Printf("  %s %s, %s  %s\n", c.GivenName, c.FamilyName, c.Company, strings.Join(tel, "; "))
	}
	fmt.Println("\nPlaner:")
	for i, p := range b.Planner {
		if i == limit {
			break
		}
		fmt.Printf("  %s – %s  [%s]  %s\n", p.First.Format(day), p.Last.Format(day), p.Key, short(p.Notes))
	}
	fmt.Println("\nNotizen (nur Titel):")
	for i, n := range b.Notes {
		if i == limit {
			break
		}
		fmt.Printf("  %d. %s (%d Zeichen)\n", n.Page, short(n.Title), len([]rune(n.Text)))
	}
}

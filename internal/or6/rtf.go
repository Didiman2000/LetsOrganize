// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

package or6

import (
	"strconv"
	"strings"
)

// Gruppen, deren Inhalt kein sichtbarer Text ist.
var rtfSkip = map[string]bool{
	"fonttbl": true, "colortbl": true, "stylesheet": true, "info": true, "pict": true,
	"header": true, "footer": true, "listtable": true, "listoverridetable": true,
	"generator": true, "themedata": true, "latentstyles": true, "rsidtbl": true, "xmlnstbl": true,
}

// RTFText wandelt RTF (wie es der Notizblock von Organizer speichert) in
// einfachen Text um. Formatierungen gehen verloren, Absätze und Tabulatoren
// bleiben erhalten.
func RTFText(s string) string {
	var out strings.Builder
	type state struct {
		skip bool
		uc   int
	}
	stack := []state{{uc: 1}}
	cur := func() *state { return &stack[len(stack)-1] }
	skipChars := 0 // Ersatzzeichen nach \uN
	emit := func(r rune) {
		if skipChars > 0 {
			skipChars--
			return
		}
		if !cur().skip {
			out.WriteRune(r)
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '{':
			stack = append(stack, *cur())
			// {\* …} ist eine optionale Zusatzgruppe, die übersprungen werden darf.
			if strings.HasPrefix(s[i+1:], `\*`) {
				cur().skip = true
			}
		case '}':
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case '\r', '\n':
		case '\\':
			i++
			if i >= len(s) {
				break
			}
			c = s[i]
			switch {
			case c == '\\' || c == '{' || c == '}':
				emit(rune(c))
			case c == '\'':
				if i+2 < len(s) {
					if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
						emit([]rune(decode1252([]byte{byte(v)}))[0])
					}
					i += 2
				}
			case c == '~':
				emit(0xA0)
			case c == '-' || c == '*' || c == '_':
			case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
				j := i
				for j < len(s) && (s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z') {
					j++
				}
				word := s[i:j]
				k := j
				if k < len(s) && s[k] == '-' {
					k++
				}
				for k < len(s) && s[k] >= '0' && s[k] <= '9' {
					k++
				}
				num, hasNum := 0, k > j
				if hasNum {
					num, _ = strconv.Atoi(s[j:k])
				}
				if k < len(s) && s[k] == ' ' {
					k++ // Leerzeichen gehört zum Steuerwort
				}
				i = k - 1
				switch word {
				case "par", "line":
					emit('\n')
				case "tab":
					emit('\t')
				case "uc":
					cur().uc = num
				case "u":
					if num < 0 {
						num += 65536
					}
					emit(rune(num))
					skipChars = cur().uc
				default:
					if rtfSkip[word] {
						cur().skip = true
					}
				}
			}
		default:
			emit(rune(c))
		}
	}
	// Leerzeichen am Zeilenende und mehr als eine Leerzeile entfernen.
	lines := strings.Split(out.String(), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	t := strings.Join(lines, "\n")
	for strings.Contains(t, "\n\n\n") {
		t = strings.ReplaceAll(t, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(t)
}

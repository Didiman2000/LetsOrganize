// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

package server

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/Didiman2000/LetsOrganize/internal/importer"
	"github.com/Didiman2000/LetsOrganize/internal/or6"
)

// maxImport begrenzt die Größe einer hochgeladenen Organizer-Datei.
const maxImport = 128 << 20

// importTTL: So lange bleibt eine gelesene Datei für den Import bereit.
const importTTL = 30 * time.Minute

type pendingImport struct {
	user    int64
	file    string
	book    *or6.Book
	names   map[string]string
	created time.Time
}

type importCache struct {
	mu sync.Mutex
	m  map[string]*pendingImport
}

func (c *importCache) put(p *pendingImport) string {
	b := make([]byte, 16)
	rand.Read(b)
	tok := hex.EncodeToString(b)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]*pendingImport{}
	}
	for k, v := range c.m {
		if time.Since(v.created) > importTTL {
			delete(c.m, k)
		}
	}
	c.m[tok] = p
	return tok
}

func (c *importCache) get(tok string, user int64) *pendingImport {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.m[tok]
	if p == nil || p.user != user || time.Since(p.created) > importTTL {
		return nil
	}
	return p
}

func (c *importCache) drop(tok string) {
	c.mu.Lock()
	delete(c.m, tok)
	c.mu.Unlock()
}

// reqLang liefert die Sprache der Anfrage (Cookie, sonst Accept-Language).
func (s *Server) reqLang(r *http.Request) string {
	if c, err := r.Cookie(cookieLang); err == nil && s.lang.Has(c.Value) {
		return c.Value
	}
	return s.lang.Match(r.Header.Get("Accept-Language"))
}

func (s *Server) routesImport() {
	// Schritt 1: Datei hochladen (roh, application/octet-stream) → Vorschau.
	s.mux.HandleFunc("POST /api/import/or6", s.guard("application/octet-stream", maxImport, func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				writeError(w, http.StatusRequestEntityTooLarge, "too_large", "Datei ist zu groß")
				return
			}
			writeError(w, http.StatusBadRequest, "bad_body", err.Error())
			return
		}
		book, err := or6.Parse(raw)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "not_or6", err.Error())
			return
		}
		lang := s.reqLang(r)
		names := map[string]string{}
		for _, k := range importer.Kinds {
			names[k] = s.lang.T(lang, "imp.newName", "name", s.lang.T(lang, "tab."+k))
		}
		file := path.Base(strings.ReplaceAll(r.URL.Query().Get("name"), `\`, "/"))
		if file == "." || file == "/" {
			file = ""
		}
		p := &pendingImport{user: s.userID(r), file: file, book: book, names: names, created: time.Now()}
		areas, err := importer.New(s.cfg.Store, p.user, book).Preview(r.Context(), importer.Options{Names: names})
		if err != nil {
			s.storeError(w, err)
			return
		}
		tok := s.imports.put(p)
		writeJSON(w, map[string]any{"token": tok, "file": file, "names": names, "areas": areas})
	}))

	// Schritt 2: übernehmen mit den gewählten Zielen.
	s.mux.HandleFunc("POST /api/import/or6/{token}", s.guardWrite(func(w http.ResponseWriter, r *http.Request) {
		tok := r.PathValue("token")
		p := s.imports.get(tok, s.userID(r))
		if p == nil {
			writeError(w, http.StatusNotFound, "import_expired", "Import abgelaufen – bitte die Datei erneut wählen")
			return
		}
		var in struct {
			Targets        map[string]string `json:"targets"`
			KeepDuplicates bool              `json:"keepDuplicates"`
		}
		if !decodeJSON(w, r, &in) {
			return
		}
		loc := time.Local
		if u, err := s.cfg.Store.UserByID(r.Context(), p.user); err == nil && u.TimeZone != "" {
			if l, err := time.LoadLocation(u.TimeZone); err == nil {
				loc = l
			}
		}
		res, err := importer.New(s.cfg.Store, p.user, p.book).Run(r.Context(),
			importer.Options{Targets: in.Targets, Names: p.names, KeepDuplicates: in.KeepDuplicates, Location: loc})
		if err != nil {
			s.storeError(w, err)
			return
		}
		s.imports.drop(tok)
		writeJSON(w, map[string]any{"results": res})
	}))
}

// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var uploadHeaders = map[string]string{"Content-Type": "application/octet-stream", csrfHeader: "1"}

func TestImportAPI(t *testing.T) {
	s := newDBServer(t)
	if rec := do(s, "POST", "/api/import/or6", "abc", jsonHeaders); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("JSON statt Datei: %d", rec.Code)
	}
	if rec := do(s, "POST", "/api/import/or6", "abc", map[string]string{"Content-Type": "application/octet-stream"}); rec.Code != http.StatusForbidden {
		t.Errorf("ohne Schutzkopf: %d", rec.Code)
	}
	if rec := do(s, "POST", "/api/import/or6", strings.Repeat("x", 4096), uploadHeaders); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("keine Organizer-Datei: %d %s", rec.Code, rec.Body)
	}
	if rec := do(s, "POST", "/api/import/or6/unbekannt", `{}`, jsonHeaders); rec.Code != http.StatusNotFound {
		t.Errorf("unbekannter Import: %d", rec.Code)
	}

	path := os.Getenv("LETSORGANIZE_OR6")
	if path == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	rec := do(s, "POST", "/api/import/or6?name="+filepath.Base(path), string(raw), uploadHeaders)
	if rec.Code != http.StatusOK {
		t.Fatalf("Vorschau: %d %s", rec.Code, rec.Body)
	}
	var pv struct {
		Token string `json:"token"`
		Areas []struct {
			Kind  string `json:"kind"`
			Count int    `json:"count"`
		} `json:"areas"`
	}
	json.Unmarshal(rec.Body.Bytes(), &pv)
	t.Logf("Vorschau: %+v", pv.Areas)
	rec = do(s, "POST", "/api/import/or6/"+pv.Token, `{"targets":{}}`, jsonHeaders)
	if rec.Code != http.StatusOK {
		t.Fatalf("Import: %d %s", rec.Code, rec.Body)
	}
	if rec := do(s, "POST", "/api/import/or6/"+pv.Token, `{}`, jsonHeaders); rec.Code != http.StatusNotFound {
		t.Error("Import ließ sich zweimal ausführen")
	}
}

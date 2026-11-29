// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Didiman2000/LetsOrganize/internal/store"
)

func TestRegistersAndCallsAPI(t *testing.T) {
	s := newDBServer(t)

	var regs []store.Register
	json.Unmarshal(do(s, "GET", "/api/registers", "", nil).Body.Bytes(), &regs)
	if len(regs) != len(store.RegisterKinds) {
		t.Fatalf("Standardregister: %+v", regs)
	}
	rec := do(s, "POST", "/api/registers", `{"kind":"notes","name":"Web","color":"purple"}`, jsonHeaders)
	if rec.Code != http.StatusCreated {
		t.Fatalf("Register anlegen: %d %s", rec.Code, rec.Body)
	}
	var web store.Register
	json.Unmarshal(rec.Body.Bytes(), &web)

	// Startseite zeigt die neue Lasche.
	if body := do(s, "GET", "/?lang=de", "", nil).Body.String(); !strings.Contains(body, ">Web<") || !strings.Contains(body, ">Anrufe<") {
		t.Error("Laschen Web/Anrufe fehlen")
	}

	// Notiz ins eigene Register, Liste getrennt.
	url := "/api/notes?register=" + jsonID(web.ID)
	if rec := do(s, "POST", "/api/notes", `{"title":"Link","registerId":`+jsonID(web.ID)+`}`, jsonHeaders); rec.Code != http.StatusCreated {
		t.Fatalf("Notiz: %d %s", rec.Code, rec.Body)
	}
	if rec := do(s, "GET", url, "", nil); !strings.Contains(rec.Body.String(), "Link") {
		t.Error("Notiz im Register fehlt")
	}
	if rec := do(s, "GET", "/api/notes", "", nil); strings.Contains(rec.Body.String(), "Link") {
		t.Error("Notiz im Standardregister")
	}
	if rec := do(s, "GET", "/api/notes?register=abc", "", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("ungültiges Register: %d", rec.Code)
	}
	if rec := do(s, "GET", "/api/tasks?register="+jsonID(web.ID), "", nil); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("falscher Typ: %d", rec.Code)
	}

	// Reihenfolge und Löschen.
	ids := []int64{web.ID}
	for _, r := range regs {
		ids = append(ids, r.ID)
	}
	b, _ := json.Marshal(map[string]any{"ids": ids})
	if rec := do(s, "PUT", "/api/registers/order", string(b), jsonHeaders); rec.Code != http.StatusNoContent {
		t.Errorf("Reihenfolge: %d %s", rec.Code, rec.Body)
	}
	if rec := do(s, "DELETE", "/api/registers/"+jsonID(regs[0].ID), "", map[string]string{csrfHeader: "1"}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("Standardregister löschen: %d", rec.Code)
	}

	// Anrufe.
	rec = do(s, "POST", "/api/calls", `{"at":"2026-11-29T09:40:00Z","person":"Erika Mustermann","phone":"030 1234567","status":"callback"}`, jsonHeaders)
	if rec.Code != http.StatusCreated {
		t.Fatalf("Anruf: %d %s", rec.Code, rec.Body)
	}
	var c store.Call
	json.Unmarshal(rec.Body.Bytes(), &c)
	c.Status = "done"
	cb, _ := json.Marshal(c)
	if rec := do(s, "PUT", "/api/calls/"+jsonID(c.ID), string(cb), jsonHeaders); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"done"`) {
		t.Errorf("Anruf ändern: %d %s", rec.Code, rec.Body)
	}
	if rec := do(s, "GET", "/api/calls", "", nil); !strings.Contains(rec.Body.String(), "Mustermann") {
		t.Error("Anrufliste")
	}
	if rec := do(s, "DELETE", "/api/registers/"+jsonID(web.ID), "", map[string]string{csrfHeader: "1"}); rec.Code != http.StatusNoContent {
		t.Errorf("eigenes Register löschen: %d", rec.Code)
	}
}

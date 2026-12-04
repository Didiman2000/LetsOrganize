// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

package server

import (
	"net/http"
	"slices"

	"github.com/Didiman2000/LetsOrganize/internal/store"
)

func (s *Server) routesTrash() {
	st := s.cfg.Store
	kind := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		k := r.PathValue("kind")
		if !slices.Contains(store.TrashKinds, k) {
			writeError(w, http.StatusBadRequest, "bad_kind", "unbekannte Art")
			return "", false
		}
		return k, true
	}

	s.mux.HandleFunc("GET /api/trash", func(w http.ResponseWriter, r *http.Request) {
		list, err := st.ListTrash(r.Context(), s.userID(r), 500)
		if err != nil {
			s.storeError(w, err)
			return
		}
		if list == nil {
			list = []store.TrashItem{}
		}
		writeJSON(w, list)
	})

	// Wiederherstellen (Körper: {})
	s.mux.HandleFunc("POST /api/trash/{kind}/{id}/restore", s.guardWrite(func(w http.ResponseWriter, r *http.Request) {
		k, ok := kind(w, r)
		if !ok {
			return
		}
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		if err := st.RestoreTrash(r.Context(), s.userID(r), k, id); err != nil {
			s.storeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	// Endgültig löschen
	s.mux.HandleFunc("DELETE /api/trash/{kind}/{id}", s.guardWrite(func(w http.ResponseWriter, r *http.Request) {
		k, ok := kind(w, r)
		if !ok {
			return
		}
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		if err := st.PurgeTrash(r.Context(), s.userID(r), k, id); err != nil {
			s.storeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	// Papierkorb leeren
	s.mux.HandleFunc("DELETE /api/trash", s.guardWrite(func(w http.ResponseWriter, r *http.Request) {
		n, err := st.EmptyTrash(r.Context(), s.userID(r))
		if err != nil {
			s.storeError(w, err)
			return
		}
		writeJSON(w, map[string]int{"removed": n})
	}))
}

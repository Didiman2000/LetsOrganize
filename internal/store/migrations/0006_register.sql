-- SPDX-License-Identifier: GPL-3.0-or-later
-- Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer
--
-- Register wie im Original: Jedes Register hat einen Typ (Kalender, Aufgaben,
-- Adressen, Notizen, Planer, Jahrestage, Anrufe), einen Namen, eine Farbe und
-- eine Position. Je Typ gibt es ein Standardregister (is_default = 1); weitere
-- Register eines Typs legt der Benutzer selbst an.
--
-- Einträge mit register_id = NULL gehören zum Standardregister ihres Typs –
-- so bleiben alle bisherigen Daten ohne Umschreiben gültig. Nur Einträge der
-- Standardregister werden mit Google abgeglichen.

CREATE TABLE registers (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind       TEXT    NOT NULL CHECK (kind IN ('calendar', 'todo', 'addresses', 'notes', 'planner', 'anniversaries', 'calls')),
    name       TEXT    NOT NULL DEFAULT '', -- leer: Name aus der Sprachdatei
    color      TEXT    NOT NULL DEFAULT '', -- leer: Farbe aus dem Thema
    position   INTEGER NOT NULL DEFAULT 0,
    is_default INTEGER NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1)),
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at TEXT
);
CREATE UNIQUE INDEX registers_default ON registers(user_id, kind) WHERE is_default = 1;
CREATE INDEX registers_user ON registers(user_id, position) WHERE deleted_at IS NULL;

ALTER TABLE tasks           ADD COLUMN register_id INTEGER REFERENCES registers(id) ON DELETE CASCADE;
ALTER TABLE notes           ADD COLUMN register_id INTEGER REFERENCES registers(id) ON DELETE CASCADE;
ALTER TABLE contacts        ADD COLUMN register_id INTEGER REFERENCES registers(id) ON DELETE CASCADE;
ALTER TABLE planner_entries ADD COLUMN register_id INTEGER REFERENCES registers(id) ON DELETE CASCADE;
ALTER TABLE anniversaries   ADD COLUMN register_id INTEGER REFERENCES registers(id) ON DELETE CASCADE;

-- Register „Anrufe“: geplante, zurückzurufende und erledigte Telefonate.
CREATE TABLE calls (
    id          INTEGER PRIMARY KEY,
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    register_id INTEGER REFERENCES registers(id) ON DELETE CASCADE,
    call_at     TEXT    NOT NULL,                -- UTC, YYYY-MM-DDTHH:MM:SSZ
    person      TEXT    NOT NULL DEFAULT '',     -- Name und/oder Firma, wie eingegeben
    contact_id  INTEGER REFERENCES contacts(id) ON DELETE SET NULL,
    phone       TEXT    NOT NULL DEFAULT '',
    status      TEXT    NOT NULL DEFAULT 'planned' CHECK (status IN ('planned', 'callback', 'done')),
    notes       TEXT    NOT NULL DEFAULT '',
    created_at  TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at  TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at  TEXT
);
CREATE INDEX calls_user ON calls(user_id, register_id, call_at) WHERE deleted_at IS NULL;

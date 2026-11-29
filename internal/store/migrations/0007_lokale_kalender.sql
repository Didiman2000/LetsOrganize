-- Lokale Kalender (ohne Google-Konto), z. B. für importierte Termine aus
-- Lotus Organizer. account_id ist dafür NULL; remote_id beginnt mit "local:".
-- Termine in lokalen Kalendern werden nie zu Google übertragen.
CREATE TABLE calendars_neu (
    id          INTEGER PRIMARY KEY,
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_id  INTEGER REFERENCES google_accounts(id) ON DELETE CASCADE,
    remote_id   TEXT    NOT NULL,
    name        TEXT    NOT NULL DEFAULT '',
    color       TEXT    NOT NULL DEFAULT '',
    access_role TEXT    NOT NULL DEFAULT 'reader',
    is_primary  INTEGER NOT NULL DEFAULT 0 CHECK (is_primary IN (0, 1)),
    enabled     INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    position    INTEGER NOT NULL DEFAULT 0,
    UNIQUE (account_id, remote_id),
    CHECK ((account_id IS NULL) = (remote_id LIKE 'local:%'))
);
INSERT INTO calendars_neu (id, user_id, account_id, remote_id, name, color, access_role, is_primary, enabled, position)
    SELECT id, user_id, account_id, remote_id, name, color, access_role, is_primary, enabled, position FROM calendars;
DROP TABLE calendars;
ALTER TABLE calendars_neu RENAME TO calendars;
CREATE INDEX calendars_user ON calendars(user_id);
CREATE UNIQUE INDEX calendars_local ON calendars(user_id, remote_id) WHERE account_id IS NULL;


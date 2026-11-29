// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

package google

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeGoogle bildet die benötigten Teile von Google nach: Anmeldung,
// Kontoinformation und Kalender mit ETags und Sync-Tokens.
type fakeGoogle struct {
	t   *testing.T
	srv *httptest.Server

	mu        sync.Mutex
	verifiers map[string]string // code → code_challenge
	access    string
	refresh   string
	expireNow bool // nächstes Zugangstoken sofort ungültig
	revoked   bool
	events    map[string]*Event // Schlüssel: Kalender + "|" + id
	changed   map[string]int    // Schlüssel wie events → Version, in der zuletzt geändert
	calendars []CalendarListEntry
	people    map[string]*Person // resourceName → Kontakt
	peopleVer map[string]int
	tasks     map[string]*GTask
	tasksAt   map[string]time.Time // id → letzte Änderung
	version   int
	seq       int
	requests  []string
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	f := &fakeGoogle{t: t, verifiers: map[string]string{}, events: map[string]*Event{}, changed: map[string]int{}, refresh: "refresh-1",
		people: map[string]*Person{}, peopleVer: map[string]int{}, tasks: map[string]*GTask{}, tasksAt: map[string]time.Time{},
		calendars: []CalendarListEntry{{ID: "andreas@example.com", Summary: "andreas@example.com", Primary: true, Selected: true, AccessRole: "owner", BackgroundColor: "#4285f4"}}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", f.token)
	mux.HandleFunc("GET /userinfo", f.userinfo)
	mux.HandleFunc("GET /calendar/users/me/calendarList", f.calendarList)
	mux.HandleFunc("GET /calendar/calendars/{cal}/events", f.list)
	mux.HandleFunc("POST /calendar/calendars/{cal}/events", f.insert)
	mux.HandleFunc("PUT /calendar/calendars/{cal}/events/{id}", f.update)
	mux.HandleFunc("DELETE /calendar/calendars/{cal}/events/{id}", f.delete)
	mux.HandleFunc("GET /people/people/me/connections", f.peopleList)
	mux.HandleFunc("POST /people/people:createContact", f.peopleCreate)
	mux.HandleFunc("PATCH /people/people/{id}", f.peopleUpdate) // {id} = "c1:updateContact"
	mux.HandleFunc("DELETE /people/people/{id}", f.peopleDelete)
	mux.HandleFunc("GET /tasks/lists/{list}/tasks", f.tasksList)
	mux.HandleFunc("POST /tasks/lists/{list}/tasks", f.tasksInsert)
	mux.HandleFunc("PUT /tasks/lists/{list}/tasks/{id}", f.tasksUpdate)
	mux.HandleFunc("DELETE /tasks/lists/{list}/tasks/{id}", f.tasksDelete)
	mux.HandleFunc("POST /revoke", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.revoked = true
		f.mu.Unlock()
	})
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGoogle) client() *Client {
	return &Client{ID: "cid", Secret: "csecret", AuthURL: f.srv.URL + "/auth", TokenURL: f.srv.URL + "/token", UserinfoURL: f.srv.URL + "/userinfo"}
}

func (f *fakeGoogle) api(ts TokenSource) *API {
	return &API{HTTP: f.srv.Client(), Token: ts, CalendarURL: f.srv.URL + "/calendar",
		PeopleURL: f.srv.URL + "/people", TasksURL: f.srv.URL + "/tasks"}
}

// grant simuliert, dass der Nutzer bei Google zugestimmt hat.
func (f *fakeGoogle) grant(authURL string) (state, code string) {
	f.t.Helper()
	u := mustURL(f.t, authURL)
	q := u.Query()
	code = fmt.Sprintf("code-%d", len(f.verifiers)+1)
	f.mu.Lock()
	f.verifiers[code] = q.Get("code_challenge")
	f.mu.Unlock()
	return q.Get("state"), code
}

func (f *fakeGoogle) newAccess() string {
	f.seq++
	f.access = fmt.Sprintf("access-%d", f.seq)
	return f.access
}

func (f *fakeGoogle) token(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Form.Get("client_id") != "cid" || r.Form.Get("client_secret") != "csecret" {
		http.Error(w, `{"error":"invalid_client"}`, 401)
		return
	}
	expires := 3600
	if f.expireNow {
		expires = 0
		f.expireNow = false
	}
	switch r.Form.Get("grant_type") {
	case "authorization_code":
		challenge, ok := f.verifiers[r.Form.Get("code")]
		delete(f.verifiers, r.Form.Get("code"))
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": f.newAccess(), "refresh_token": f.refresh, "expires_in": expires, "scope": "calendar"})
	case "refresh_token":
		if f.revoked || r.Form.Get("refresh_token") != f.refresh {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": f.newAccess(), "expires_in": expires})
	default:
		http.Error(w, "unsupported", 400)
	}
}

func (f *fakeGoogle) authorized(w http.ResponseWriter, r *http.Request) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+f.access || f.access == "" {
		http.Error(w, "unauthorized", 401)
		return false
	}
	return true
}

func (f *fakeGoogle) userinfo(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"email": "andreas@example.com", "email_verified": true})
}

// calKey bildet "primary" und die E-Mail-Adresse auf denselben Kalender ab.
func calKey(cal string) string {
	if cal == "andreas@example.com" {
		return "primary"
	}
	return cal
}

func (f *fakeGoogle) touchIn(cal string, e *Event) {
	f.version++
	e.ETag = fmt.Sprintf(`"%d"`, f.version)
	e.Updated = time.Now().UTC().Add(time.Duration(f.version) * time.Millisecond).Format(time.RFC3339Nano)
	k := calKey(cal) + "|" + e.ID
	f.changed[k] = f.version
	f.events[k] = e
}

func (f *fakeGoogle) touch(e *Event) { f.touchIn("primary", e) }

func (f *fakeGoogle) calendarList(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	json.NewEncoder(w).Encode(map[string]any{"items": f.calendars})
}

// putIn legt einen Termin direkt in einem Kalender „bei Google“ an oder ändert ihn.
func (f *fakeGoogle) putIn(cal string, e Event) *Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e.ID == "" {
		f.seq++
		e.ID = fmt.Sprintf("g%d", f.seq)
	}
	if e.Status == "" {
		e.Status = "confirmed"
	}
	f.touchIn(cal, &e)
	return &e
}

func (f *fakeGoogle) getIn(cal, id string) *Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := f.events[calKey(cal)+"|"+id]; e != nil {
		c := *e
		return &c
	}
	return nil
}

// put legt einen Termin direkt „bei Google“ an oder ändert ihn (wie in der Google-Oberfläche).
func (f *fakeGoogle) put(e Event) *Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e.ID == "" {
		f.seq++
		e.ID = fmt.Sprintf("g%d", f.seq)
	}
	if e.Status == "" {
		e.Status = "confirmed"
	}
	f.touch(&e)
	return &e
}

func (f *fakeGoogle) get(id string) *Event { return f.getIn("primary", id) }

func (f *fakeGoogle) list(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	since := 0
	if tok := r.URL.Query().Get("syncToken"); tok != "" {
		if tok == "expired" {
			http.Error(w, `{"error":"gone"}`, 410)
			return
		}
		fmt.Sscanf(tok, "v%d", &since)
	}
	page := EventPage{Items: []Event{}, NextSyncToken: fmt.Sprintf("v%d", f.version)}
	prefix := calKey(r.PathValue("cal")) + "|"
	for k, v := range f.changed {
		if v > since && strings.HasPrefix(k, prefix) {
			page.Items = append(page.Items, *f.events[k])
		}
	}
	json.NewEncoder(w).Encode(page)
}

func (f *fakeGoogle) insert(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	var e Event
	json.NewDecoder(r.Body).Decode(&e)
	if len(e.Recurrence) > 0 && (e.Start.DateTime != "" && e.Start.TimeZone == "") {
		http.Error(w, `{"error":"timeZone required for recurring"}`, 400)
		return
	}
	f.mu.Lock()
	f.seq++
	e.ID = fmt.Sprintf("g%d", f.seq)
	e.Status = "confirmed"
	f.touchIn(r.PathValue("cal"), &e)
	f.mu.Unlock()
	json.NewEncoder(w).Encode(e)
}

func (f *fakeGoogle) update(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	id, cal := r.PathValue("id"), r.PathValue("cal")
	f.mu.Lock()
	defer f.mu.Unlock()
	old := f.events[calKey(cal)+"|"+id]
	if old == nil || old.Status == "cancelled" {
		http.Error(w, "not found", 404)
		return
	}
	if m := r.Header.Get("If-Match"); m != "" && m != old.ETag {
		http.Error(w, "precondition", 412)
		return
	}
	var e Event
	json.NewDecoder(r.Body).Decode(&e)
	e.ID, e.Status = id, "confirmed"
	f.touchIn(cal, &e)
	json.NewEncoder(w).Encode(e)
}

func (f *fakeGoogle) delete(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	cal := r.PathValue("cal")
	e := f.events[calKey(cal)+"|"+r.PathValue("id")]
	if e == nil {
		http.Error(w, "not found", 404)
		return
	}
	e.Status = "cancelled"
	f.touchIn(cal, e)
	w.WriteHeader(204)
}

func (f *fakeGoogle) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if strings.HasPrefix(r, prefix) {
			n++
		}
	}
	return n
}

// ---------- People API ----------

func (f *fakeGoogle) touchPerson(p *Person) {
	f.version++
	p.ETag = fmt.Sprintf("p%d", f.version)
	if p.Metadata == nil {
		p.Metadata = &PersonMeta{}
	}
	p.Metadata.Sources = []PersonSource{{Type: "CONTACT", UpdateTime: time.Now().UTC().Add(time.Duration(f.version) * time.Millisecond).Format(time.RFC3339Nano)}}
	f.people[p.ResourceName] = p
	f.peopleVer[p.ResourceName] = f.version
}

// putPerson legt einen Kontakt direkt „bei Google“ an oder ändert ihn.
func (f *fakeGoogle) putPerson(p Person) *Person {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p.ResourceName == "" {
		f.seq++
		p.ResourceName = fmt.Sprintf("people/c%d", f.seq)
	}
	f.touchPerson(&p)
	c := p
	return &c
}

func (f *fakeGoogle) person(name string) *Person {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.people[name]; p != nil {
		c := *p
		return &c
	}
	return nil
}

func (f *fakeGoogle) peopleList(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	since := 0
	if tok := r.URL.Query().Get("syncToken"); tok != "" {
		if tok == "expired" {
			http.Error(w, `{"error":{"status":"FAILED_PRECONDITION","details":[{"reason":"EXPIRED_SYNC_TOKEN"}]}}`, 400)
			return
		}
		fmt.Sscanf(tok, "p%d", &since)
	}
	out := struct {
		Connections   []Person `json:"connections"`
		NextSyncToken string   `json:"nextSyncToken"`
	}{Connections: []Person{}, NextSyncToken: fmt.Sprintf("p%d", f.version)}
	for name, v := range f.peopleVer {
		p := f.people[name]
		if v > since && (since > 0 || !p.Metadata.Deleted) {
			out.Connections = append(out.Connections, *p)
		}
	}
	json.NewEncoder(w).Encode(out)
}

func (f *fakeGoogle) peopleCreate(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	var p Person
	json.NewDecoder(r.Body).Decode(&p)
	f.mu.Lock()
	f.seq++
	p.ResourceName = fmt.Sprintf("people/c%d", f.seq)
	f.touchPerson(&p)
	f.mu.Unlock()
	json.NewEncoder(w).Encode(p)
}

func (f *fakeGoogle) peopleUpdate(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	id, ok := strings.CutSuffix(r.PathValue("id"), ":updateContact")
	if !ok {
		http.Error(w, "bad path", 404)
		return
	}
	name := "people/" + id
	var p Person
	json.NewDecoder(r.Body).Decode(&p)
	f.mu.Lock()
	defer f.mu.Unlock()
	old := f.people[name]
	if old == nil || old.Metadata.Deleted {
		http.Error(w, "not found", 404)
		return
	}
	if p.ETag != old.ETag {
		http.Error(w, `{"error":{"status":"FAILED_PRECONDITION","message":"etag mismatch"}}`, 400)
		return
	}
	p.ResourceName = name
	f.touchPerson(&p)
	json.NewEncoder(w).Encode(p)
}

func (f *fakeGoogle) peopleDelete(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	id, _ := strings.CutSuffix(r.PathValue("id"), ":deleteContact")
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.people["people/"+id]
	if p == nil {
		http.Error(w, "not found", 404)
		return
	}
	c := *p
	c.Metadata = &PersonMeta{Deleted: true}
	f.touchPerson(&c)
	w.WriteHeader(200)
}

// ---------- Tasks API ----------

func (f *fakeGoogle) touchTask(t *GTask) {
	f.version++
	t.ETag = fmt.Sprintf(`"t%d"`, f.version)
	now := time.Now().UTC().Add(time.Duration(f.version) * time.Millisecond)
	t.Updated = now.Format(time.RFC3339Nano)
	f.tasks[t.ID] = t
	f.tasksAt[t.ID] = now
}

func (f *fakeGoogle) putTask(t GTask) *GTask {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t.ID == "" {
		f.seq++
		t.ID = fmt.Sprintf("t%d", f.seq)
	}
	if t.Status == "" {
		t.Status = "needsAction"
	}
	f.touchTask(&t)
	c := t
	return &c
}

func (f *fakeGoogle) task(id string) *GTask {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t := f.tasks[id]; t != nil {
		c := *t
		return &c
	}
	return nil
}

func (f *fakeGoogle) tasksList(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	if r.PathValue("list") != "@default" {
		http.Error(w, "not found", 404)
		return
	}
	var min time.Time
	if v := r.URL.Query().Get("updatedMin"); v != "" {
		min, _ = time.Parse(time.RFC3339, v)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := struct {
		Items []GTask `json:"items"`
	}{Items: []GTask{}}
	for id, at := range f.tasksAt {
		if !at.Before(min) {
			out.Items = append(out.Items, *f.tasks[id])
		}
	}
	json.NewEncoder(w).Encode(out)
}

func (f *fakeGoogle) tasksInsert(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	var t GTask
	json.NewDecoder(r.Body).Decode(&t)
	if t.Due != "" && !strings.HasSuffix(t.Due, "T00:00:00.000Z") {
		http.Error(w, "bad due", 400)
		return
	}
	f.mu.Lock()
	f.seq++
	t.ID = fmt.Sprintf("t%d", f.seq)
	f.touchTask(&t)
	f.mu.Unlock()
	json.NewEncoder(w).Encode(t)
}

func (f *fakeGoogle) tasksUpdate(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	id := r.PathValue("id")
	var t GTask
	json.NewDecoder(r.Body).Decode(&t)
	f.mu.Lock()
	defer f.mu.Unlock()
	if old := f.tasks[id]; old == nil || old.Deleted {
		http.Error(w, "not found", 404)
		return
	}
	t.ID = id
	f.touchTask(&t)
	json.NewEncoder(w).Encode(t)
}

func (f *fakeGoogle) tasksDelete(w http.ResponseWriter, r *http.Request) {
	if !f.authorized(w, r) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.tasks[r.PathValue("id")]
	if t == nil {
		http.Error(w, "not found", 404)
		return
	}
	t.Deleted = true
	f.touchTask(t)
	w.WriteHeader(204)
}

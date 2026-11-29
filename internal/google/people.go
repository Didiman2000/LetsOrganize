// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Andreas "Nupela Didiman" Neugebauer

package google

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Didiman2000/LetsOrganize/internal/store"
)

// Felder, die LetsOrganize liest und schreibt.
const personFields = "names,emailAddresses,phoneNumbers,addresses,urls,organizations,birthdays,biographies,metadata"

// Diese Felder werden beim Ändern vollständig ersetzt. „metadata“ gehört nicht dazu.
const updatePersonFields = "names,emailAddresses,phoneNumbers,addresses,urls,organizations,birthdays,biographies"

// Person ist ein Kontakt der People API (nur die genutzten Felder).
type Person struct {
	ResourceName   string         `json:"resourceName,omitempty"`
	ETag           string         `json:"etag,omitempty"`
	Metadata       *PersonMeta    `json:"metadata,omitempty"`
	Names          []PersonName   `json:"names"`
	EmailAddresses []PersonValue  `json:"emailAddresses"`
	PhoneNumbers   []PersonValue  `json:"phoneNumbers"`
	Addresses      []PersonAddr   `json:"addresses"`
	URLs           []PersonValue  `json:"urls"`
	Organizations  []PersonOrg    `json:"organizations"`
	Birthdays      []PersonBirth  `json:"birthdays"`
	Biographies    []PersonValue2 `json:"biographies"`
}

type PersonMeta struct {
	Deleted bool           `json:"deleted,omitempty"`
	Sources []PersonSource `json:"sources,omitempty"`
}

type PersonSource struct {
	Type       string `json:"type"`
	UpdateTime string `json:"updateTime"`
}

type PersonName struct {
	GivenName   string `json:"givenName,omitempty"`
	FamilyName  string `json:"familyName,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
}

type PersonValue struct {
	Value string `json:"value"`
	Type  string `json:"type,omitempty"`
}

type PersonValue2 struct {
	Value       string `json:"value"`
	ContentType string `json:"contentType,omitempty"`
}

type PersonAddr struct {
	FormattedValue string `json:"formattedValue"`
	Type           string `json:"type,omitempty"`
}

type PersonOrg struct {
	Name  string `json:"name,omitempty"`
	Title string `json:"title,omitempty"`
}

type PersonBirth struct {
	Date *struct {
		Year  int `json:"year,omitempty"`
		Month int `json:"month"`
		Day   int `json:"day"`
	} `json:"date,omitempty"`
}

// updated liefert die letzte Änderung bei Google.
func (p *Person) updated() time.Time {
	var latest time.Time
	if p.Metadata == nil {
		return latest
	}
	for _, s := range p.Metadata.Sources {
		if t, err := time.Parse(time.RFC3339, s.UpdateTime); err == nil && t.After(latest) {
			latest = t
		}
	}
	return latest
}

// isExpiredToken erkennt die Antwort „Sync-Token abgelaufen“ der People API.
func isExpiredToken(err error) bool {
	var se *StatusError
	if !errors.As(err, &se) {
		return false
	}
	return se.Code == http.StatusGone || (se.Code == http.StatusBadRequest && strings.Contains(se.Body, "EXPIRED_SYNC_TOKEN"))
}

// ListPeople liefert alle Kontakte („Meine Kontakte“) bzw. die Änderungen seit syncToken.
func (a *API) ListPeople(ctx context.Context, syncToken string) ([]Person, string, error) {
	var out []Person
	pageToken := ""
	for page := 0; page < 1000; page++ {
		q := url.Values{"personFields": {personFields}, "pageSize": {"1000"}, "requestSyncToken": {"true"}}
		if syncToken != "" {
			q.Set("syncToken", syncToken)
		}
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		var p struct {
			Connections   []Person `json:"connections"`
			NextPageToken string   `json:"nextPageToken"`
			NextSyncToken string   `json:"nextSyncToken"`
		}
		err := a.do(ctx, http.MethodGet, a.PeopleURL+"/people/me/connections?"+q.Encode(), nil, nil, &p)
		if isExpiredToken(err) {
			return nil, "", ErrSyncTokenExpired
		}
		if err != nil {
			return nil, "", err
		}
		out = append(out, p.Connections...)
		if p.NextPageToken == "" {
			return out, p.NextSyncToken, nil
		}
		pageToken = p.NextPageToken
	}
	return nil, "", errors.New("zu viele Seiten von Google")
}

// CreatePerson legt einen Kontakt an.
func (a *API) CreatePerson(ctx context.Context, p *Person) (*Person, error) {
	var out Person
	err := a.do(ctx, http.MethodPost, a.PeopleURL+"/people:createContact?personFields="+url.QueryEscape(personFields), nil, p, &out)
	return &out, err
}

// UpdatePerson ersetzt einen Kontakt. p.ETag muss der letzte bekannte Stand
// sein, sonst lehnt Google die Änderung ab (400 failedPrecondition).
func (a *API) UpdatePerson(ctx context.Context, p *Person) (*Person, error) {
	var out Person
	q := url.Values{"updatePersonFields": {updatePersonFields}, "personFields": {personFields}}
	err := a.do(ctx, http.MethodPatch, a.PeopleURL+"/"+p.ResourceName+":updateContact?"+q.Encode(), nil, p, &out)
	return &out, err
}

// DeletePerson löscht einen Kontakt. Bereits gelöschte gelten als erledigt.
func (a *API) DeletePerson(ctx context.Context, resourceName string) error {
	err := a.do(ctx, http.MethodDelete, a.PeopleURL+"/"+resourceName+":deleteContact", nil, nil, nil)
	if IsStatus(err, http.StatusNotFound, http.StatusGone) {
		return nil
	}
	return err
}

// Bezeichnungen: Google kennt feste Typen (work, home, mobile, …), in
// LetsOrganize tippt man frei. Bekannte Wörter werden auf den Typ abgebildet.
var labelToType = map[string]string{
	"work": "work", "geschäftlich": "work", "arbeit": "work", "büro": "work", "العمل": "work",
	"home": "home", "privat": "home", "zuhause": "home", "المنزل": "home",
	"mobile": "mobile", "mobil": "mobile", "handy": "mobile", "الجوال": "mobile",
	"other": "other", "sonstige": "other", "andere": "other",
	"fax": "workFax", "workfax": "workFax", "homefax": "homeFax",
}

func labelType(label string) string {
	if t, ok := labelToType[strings.ToLower(strings.TrimSpace(label))]; ok {
		return t
	}
	return strings.TrimSpace(label) // eigener Typ, Google übernimmt ihn als Text
}

// personToContact wandelt einen Google-Kontakt in einen lokalen um.
func personToContact(p Person) store.SyncContact {
	sc := store.SyncContact{RemoteID: p.ResourceName, ETag: p.ETag}
	sc.Fields = []store.ContactField{}
	if len(p.Names) > 0 {
		sc.GivenName, sc.FamilyName = p.Names[0].GivenName, p.Names[0].FamilyName
		if sc.GivenName == "" && sc.FamilyName == "" {
			sc.DisplayName = p.Names[0].DisplayName
		}
	}
	if len(p.Organizations) > 0 {
		sc.Organization, sc.JobTitle = p.Organizations[0].Name, p.Organizations[0].Title
	}
	for _, v := range p.PhoneNumbers {
		sc.Fields = append(sc.Fields, store.ContactField{Kind: "phone", Label: v.Type, Value: v.Value})
	}
	for _, v := range p.EmailAddresses {
		sc.Fields = append(sc.Fields, store.ContactField{Kind: "email", Label: v.Type, Value: v.Value})
	}
	for _, v := range p.Addresses {
		sc.Fields = append(sc.Fields, store.ContactField{Kind: "address", Label: v.Type, Value: v.FormattedValue})
	}
	for _, v := range p.URLs {
		sc.Fields = append(sc.Fields, store.ContactField{Kind: "url", Label: v.Type, Value: v.Value})
	}
	for _, b := range p.Birthdays {
		if b.Date == nil || b.Date.Month == 0 || b.Date.Day == 0 {
			continue
		}
		var s string
		if b.Date.Year > 0 {
			s = fmt.Sprintf("%04d-%02d-%02d", b.Date.Year, b.Date.Month, b.Date.Day)
		} else {
			s = fmt.Sprintf("--%02d-%02d", b.Date.Month, b.Date.Day)
		}
		sc.Birthday = &s
		break
	}
	if len(p.Biographies) > 0 {
		sc.Notes = p.Biographies[0].Value
	}
	return sc
}

// contactToPerson wandelt einen lokalen Kontakt in einen Google-Kontakt um.
func contactToPerson(sc store.SyncContact) *Person {
	p := &Person{ResourceName: sc.RemoteID, ETag: sc.ETag,
		Names: []PersonName{}, EmailAddresses: []PersonValue{}, PhoneNumbers: []PersonValue{}, Addresses: []PersonAddr{},
		URLs: []PersonValue{}, Organizations: []PersonOrg{}, Birthdays: []PersonBirth{}, Biographies: []PersonValue2{}}
	if sc.GivenName != "" || sc.FamilyName != "" {
		p.Names = append(p.Names, PersonName{GivenName: sc.GivenName, FamilyName: sc.FamilyName})
	} else if sc.Organization == "" && sc.DisplayName != "" {
		p.Names = append(p.Names, PersonName{GivenName: sc.DisplayName})
	}
	if sc.Organization != "" || sc.JobTitle != "" {
		p.Organizations = append(p.Organizations, PersonOrg{Name: sc.Organization, Title: sc.JobTitle})
	}
	for _, f := range sc.Fields {
		t := labelType(f.Label)
		switch f.Kind {
		case "phone":
			p.PhoneNumbers = append(p.PhoneNumbers, PersonValue{Value: f.Value, Type: t})
		case "email":
			p.EmailAddresses = append(p.EmailAddresses, PersonValue{Value: f.Value, Type: t})
		case "address":
			p.Addresses = append(p.Addresses, PersonAddr{FormattedValue: f.Value, Type: t})
		case "url":
			p.URLs = append(p.URLs, PersonValue{Value: f.Value, Type: t})
		}
	}
	if sc.Birthday != nil {
		var y, m, d int
		b := *sc.Birthday
		if strings.HasPrefix(b, "--") {
			fmt.Sscanf(b, "--%02d-%02d", &m, &d)
		} else {
			fmt.Sscanf(b, "%04d-%02d-%02d", &y, &m, &d)
		}
		if m > 0 && d > 0 {
			var pb PersonBirth
			pb.Date = &struct {
				Year  int `json:"year,omitempty"`
				Month int `json:"month"`
				Day   int `json:"day"`
			}{y, m, d}
			p.Birthdays = append(p.Birthdays, pb)
		}
	}
	if sc.Notes != "" {
		p.Biographies = append(p.Biographies, PersonValue2{Value: sc.Notes, ContentType: "TEXT_PLAIN"})
	}
	return p
}

// SyncContacts gleicht „Meine Kontakte“ in beide Richtungen ab.
func SyncContacts(ctx context.Context, st *store.Store, api *API, userID, accountID int64, rep *Report) error {
	const resource = "contacts"
	state, err := st.GetSyncState(ctx, accountID, resource)
	if err != nil {
		return err
	}
	people, next, err := api.ListPeople(ctx, state.Token)
	if errors.Is(err, ErrSyncTokenExpired) {
		people, next, err = api.ListPeople(ctx, "")
	}
	if err != nil {
		return err
	}
	for _, p := range people {
		if p.ResourceName == "" {
			continue
		}
		local, err := st.ContactByRemote(ctx, userID, p.ResourceName)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if p.Metadata != nil && p.Metadata.Deleted {
			if local != nil && !local.Deleted {
				rep.Deleted++
				if err := st.RemoteContactDeleted(ctx, userID, p.ResourceName); err != nil {
					return err
				}
			}
			continue
		}
		if local != nil && local.ETag == p.ETag {
			continue
		}
		if local != nil && local.Dirty && local.UpdatedAt.After(p.updated()) {
			rep.Kept++
			if err := st.KeepLocalContact(ctx, local.ID, p.ETag); err != nil {
				return err
			}
			continue
		}
		if err := st.ApplyRemoteContact(ctx, userID, accountID, personToContact(p)); err != nil {
			rep.Problems = append(rep.Problems, fmt.Sprintf("Kontakt %s: %v", p.ResourceName, err))
			continue
		}
		rep.Pulled++
	}
	if next != "" {
		if err := st.SetSyncState(ctx, accountID, resource, next); err != nil {
			return err
		}
	}

	dirty, err := st.DirtyContacts(ctx, userID)
	if err != nil {
		return err
	}
	for _, sc := range dirty {
		var res *Person
		var err error
		switch {
		case sc.Deleted && sc.RemoteID == "":
			res = &Person{}
		case sc.Deleted:
			if err = api.DeletePerson(ctx, sc.RemoteID); err == nil {
				rep.Removed++
				res = &Person{ResourceName: sc.RemoteID, ETag: sc.ETag}
			}
		case sc.RemoteID == "":
			p := contactToPerson(sc)
			p.ResourceName, p.ETag = "", ""
			if res, err = api.CreatePerson(ctx, p); err == nil {
				rep.Pushed++
			}
		default:
			res, err = api.UpdatePerson(ctx, contactToPerson(sc))
			if IsStatus(err, http.StatusNotFound) {
				p := contactToPerson(sc)
				p.ResourceName, p.ETag = "", ""
				res, err = api.CreatePerson(ctx, p)
			}
			if err == nil {
				rep.Pushed++
			} else if IsStatus(err, http.StatusBadRequest, http.StatusPreconditionFailed) && strings.Contains(strings.ToLower(err.Error()), "etag") {
				rep.Problems = append(rep.Problems, fmt.Sprintf("„%s“: bei Google zwischendurch geändert, nächster Abgleich klärt das", sc.DisplayName))
				continue
			}
		}
		if err != nil {
			if IsStatus(err, http.StatusUnauthorized) || errors.Is(err, ErrRevoked) {
				return err
			}
			rep.Problems = append(rep.Problems, fmt.Sprintf("„%s“: %v", sc.DisplayName, err))
			continue
		}
		if err := st.MarkContactSynced(ctx, sc.ID, accountID, res.ResourceName, res.ETag, sc.UpdatedAt); err != nil {
			return err
		}
	}
	return nil
}

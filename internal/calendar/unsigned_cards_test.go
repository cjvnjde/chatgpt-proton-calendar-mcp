package calendar

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"proton-calendar-mcp/internal/proton"
)

func TestUnsignedCardsRemainVisibleAndReadOnly(t *testing.T) {
	for _, tc := range []struct {
		name          string
		group         string
		index         int
		keepSignature bool
	}{
		{"clear shared", "shared", 0, false},
		{"encrypted shared", "shared", 1, false},
		{"clear calendar", "calendar", 0, false},
		{"clear with a detached signature", "shared", 0, true},
		{"encrypted with a detached signature", "shared", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			ctx := t.Context()
			in := createInput()
			if _, err := f.service.Create(ctx, in); err != nil {
				t.Fatal(err)
			}
			cards := f.raw.SharedEvents
			if tc.group == "calendar" {
				cards = f.raw.CalendarEvents
			}
			card := &cards[tc.index]
			card.Type = tc.index // clear text (0) or encrypted (1)
			if !tc.keepSignature {
				card.Signature = ""
			}
			q := ListInput{CalendarID: "calendar1", Start: "2026-10-01T00:00:00+03:00", End: "2026-11-01T00:00:00+02:00"}
			list, err := f.service.List(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			if list.Total != 1 || len(list.Events) != 1 {
				t.Fatal("event lost or duplicated")
			}
			item := list.Events[0]
			if item.Verified || item.Start != in.Start || item.End != in.End || item.Title != in.Title {
				t.Fatal("incorrect event or verification")
			}
			read, err := f.service.Get(ctx, "calendar1", item.ID)
			if err != nil || read.Verified || read.Revision != item.Revision {
				t.Fatal("unverified read mismatch", err)
			}
			before := f.writes
			title := "changed"
			if _, err := f.service.Update(ctx, UpdateInput{CalendarID: "calendar1", EventID: item.ID, ExpectedRevision: read.Revision, Title: &title}); err == nil || !strings.Contains(err.Error(), "verified") {
				t.Fatal("unexpected update result", err)
			}
			if _, err := f.service.Delete(ctx, DeleteInput{CalendarID: "calendar1", EventID: item.ID, ExpectedRevision: read.Revision}); err == nil || !strings.Contains(err.Error(), "verified") {
				t.Fatal("unexpected delete result", err)
			}
			if f.writes != before {
				t.Fatal("submitted an unverified mutation")
			}
		})
	}
}

// A window may contain both an ordinary signed event and an unsigned
// record with no key packet. Neither should hide or downgrade the other.
func TestMixedCardWindow(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	if _, err := f.service.Create(ctx, createInput()); err != nil {
		t.Fatal(err)
	}
	clear := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:clear-record\r\nDTSTART:20261010T080000Z\r\nDTEND:20261010T090000Z\r\nSUMMARY:Unsigned\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	f.series = []RawEvent{f.raw, {ID: "clear1", CalendarID: "calendar1", UID: "clear-record", SharedEvents: []proton.Card{{Type: 0, Data: clear}}}}
	http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/calendar1/events") {
			r.URL.Path = strings.TrimSuffix(r.URL.Path, "/calendar1/events") + "/events"
		}
		return f.respond(r)
	})
	page, err := f.service.List(ctx, ListInput{CalendarID: "calendar1", Start: "2026-10-01T00:00:00Z", End: "2026-11-01T00:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Events) != 2 || page.Events[0].ID != "clear1" || page.Events[0].Verified ||
		page.Events[1].ID != f.raw.ID || !page.Events[1].Verified {
		t.Fatal("wrong verification or incomplete window")
	}
}

func TestCardTypeMustBeExplicit(t *testing.T) {
	for _, wire := range []string{`{"Data":"test"}`, `{"Type":null,"Data":"test"}`, `{"Type":"0","Data":"test"}`, `null`} {
		var card proton.Card
		if err := json.Unmarshal([]byte(wire), &card); err == nil {
			t.Fatalf("accepted invalid type in %s", wire)
		}
	}
	var clear proton.Card
	if err := json.Unmarshal([]byte(`{"Type":0,"Data":"test"}`), &clear); err != nil || clear.Type != 0 || clear.Data != "test" {
		t.Fatal("explicit zero rejected", err)
	}
}

func TestMalformedCardsStillFailTheWholeRead(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	if _, err := f.service.Create(ctx, createInput()); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []proton.Card{{Type: 0, Data: "not a calendar"}, {Type: 1, Data: "invalid base64!"}, {Type: 4, Data: f.raw.SharedEvents[0].Data}, {Type: 0, Data: strings.Repeat("x", (256<<10)+1)}} {
		f.raw.SharedEvents[0] = bad
		if _, err := f.service.List(ctx, ListInput{CalendarID: "calendar1", Start: "2026-10-12T00:00:00Z", End: "2026-10-13T00:00:00Z"}); err == nil {
			t.Fatal("malformed event silently accepted", bad.Type)
		}
	}
}

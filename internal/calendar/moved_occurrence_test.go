package calendar

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"proton-calendar-mcp/internal/proton"
)

func TestMovedOccurrenceCutoff(t *testing.T) {
	for _, tc := range []struct {
		name                string
		original, displayed int
		refuse              bool
	}{
		{"later moved earlier", 2, 0, true}, {"earlier moved later", 0, 2, true},
		{"cutoff itself moved", 1, 2, true}, {"same side", 2, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			ctx := context.Background()
			in := createInput()
			in.RecurrenceRule = "FREQ=DAILY;COUNT=3"
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			_, err := f.service.Create(ctx, in)
			must(err)
			ck, err := f.service.Client.UnlockCalendar(ctx, "calendar1")
			must(err)
			defer ck.Close()
			e, err := f.service.open(f.raw, ck)
			must(err)
			first, err := time.Parse(time.RFC3339, in.Start)
			must(err)
			cutoff := first.Add(24 * time.Hour)
			original := first.AddDate(0, 0, tc.original)
			displayed := first.AddDate(0, 0, tc.displayed).Add(-2 * time.Hour)
			stamp := func(at time.Time) string { return at.Format(time.RFC3339) }
			e.shared[0].Props.Del("RRULE")
			e.shared[0].Props.SetDateTime("RECURRENCE-ID", original.UTC())
			e.shared[0].Props.SetDateTime("DTSTART", displayed.UTC())
			e.shared[0].Props.SetDateTime("DTEND", displayed.Add(time.Hour).UTC())
			a, err := renderCard(e.shared[0])
			must(err)
			b, err := renderCard(e.shared[1])
			must(err)
			cards, _, err := proton.MakeCards(a, b, ck.Encrypt, ck.Address.Write, ck.Calendar, f.raw.SharedKeyPacket)
			must(err)
			override := f.raw
			override.ID = "override1"
			override.SharedEvents = cards
			f.series = []RawEvent{f.raw, override}
			http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/calendar1/events"):
					r.URL.Path = strings.Replace(r.URL.Path, "/calendar1/events", "/events", 1)
				case strings.HasSuffix(r.URL.Path, "/events/override1"):
					raw := f.raw
					f.raw = override
					defer func() { f.raw = raw }()
					r.URL.Path = strings.TrimSuffix(r.URL.Path, "override1") + "event1"
				}
				return f.respond(r)
			})
			query := ListInput{CalendarID: "calendar1", Start: stamp(displayed), End: stamp(displayed.Add(time.Hour))}
			only, err := f.service.List(ctx, query)
			must(err)
			if only.Total != 1 || only.Events[0].ID != "override1" || only.Events[0].SeriesEventID != "" ||
				only.Events[0].Revision == e.event.Revision {
				t.Fatal("wrong exception or master identity")
			}
			// The complete UID lookup can see a second master outside the listed window.
			second := f.raw
			second.ID = "other-master"
			f.series = []RawEvent{f.raw, override, second}
			if _, err := f.service.Get(ctx, "calendar1", only.Events[0].ID); err == nil {
				t.Fatal("accepted a second recurring master outside the window")
			}
			// A standalone record with the same signed UID must not become a master
			// or allow a window to imply a unique master.
			e.shared[0].Props.Del("RECURRENCE-ID")
			a, err = renderCard(e.shared[0])
			must(err)
			standalone := f.raw
			standalone.ID = "standalone"
			standalone.SharedEvents, _, err = proton.MakeCards(a, b, ck.Encrypt, ck.Address.Write, ck.Calendar, f.raw.SharedKeyPacket)
			must(err)
			f.series = []RawEvent{f.raw, override, standalone}
			ambiguous, err := f.service.List(ctx, query)
			must(err)
			if ambiguous.Total != 2 {
				t.Fatal("expected two visible records")
			}
			for _, row := range ambiguous.Events {
				if row.SeriesEventID != "" {
					t.Error("ambiguous list advertised a master")
				}
			}
			if _, err := f.service.Get(ctx, "calendar1", "override1"); err == nil {
				t.Error("duplicate master accepted")
			}
			f.series = []RawEvent{standalone, override}
			if _, err := f.service.Get(ctx, "calendar1", "override1"); err == nil {
				t.Error("standalone master accepted")
			}
			// Even a window containing only one candidate cannot establish uniqueness.
			f.series = []RawEvent{override}
			narrow, err := f.service.List(ctx, query)
			must(err)
			if narrow.Total != 1 || narrow.Events[0].SeriesEventID != "" {
				t.Fatal("unexpected series identity")
			}
			if _, err := f.service.Get(ctx, "calendar1", "override1"); err == nil {
				t.Fatal("missing master accepted")
			}
			f.series = []RawEvent{f.raw, override}
			resolved, err := f.service.Get(ctx, "calendar1", only.Events[0].ID)
			must(err)
			if resolved.ID != "override1" || resolved.SeriesEventID != "event1" {
				t.Fatal("failed to resolve series")
			}
			master, err := f.service.Get(ctx, "calendar1", resolved.SeriesEventID)
			must(err)
			before := f.writes
			del := DeleteInput{CalendarID: "calendar1", EventID: master.ID, ExpectedRevision: master.Revision, Scope: "future", Occurrence: stamp(cutoff)}
			_, err = f.service.Delete(ctx, del)
			if tc.refuse {
				if err == nil || !strings.Contains(err.Error(), "moved occurrence") || f.writes != before {
					t.Fatal("ambiguous batch was not refused", err)
				}
				del.Scope = "single"
				del.Occurrence = only.Events[0].Occurrence
				_, err = f.service.Delete(ctx, del)
				must(err)
			} else {
				must(err)
			}
			if f.writes != before+1 || len(f.lastBatch) != 2 || f.lastBatch[1] != "override1" {
				t.Fatal("wrong deletion batch")
			}
		})
	}
}

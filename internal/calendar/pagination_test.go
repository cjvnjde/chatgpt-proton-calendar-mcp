package calendar

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestSnapshotPaging(t *testing.T) {
	for _, timing := range []bool{false, true} {
		name := "event_list"
		if timing {
			name = "event_availability"
		}
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			ctx := t.Context()
			input := createInput()
			input.RecurrenceRule = "FREQ=DAILY;COUNT=3"
			if _, err := f.service.Create(ctx, input); err != nil {
				t.Fatal(err)
			}
			reads := 0
			http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) { reads++; return f.respond(r) })
			list := f.service.List
			if timing {
				list = f.service.ListTimes
			}
			q := ListInput{CalendarID: "calendar1", Start: "2026-10-12T00:00:00+03:00", End: "2026-10-19T00:00:00+03:00", Limit: 2}
			first, err := list(ctx, q)
			if err != nil || first.Total != 3 || !first.HasMore || first.Snapshot == "" || reads != 7 {
				t.Fatal("bad first page", err, reads)
			}
			if timing {
				b, _ := json.Marshal(f.service.page.rows)
				if strings.Contains(string(b), input.Title) || strings.Contains(string(b), "event1") || strings.Contains(string(b), input.Description) {
					t.Fatal("timing cache retained details")
				}
			}
			next := q
			next.Snapshot = first.Snapshot
			next.Offset = first.NextOffset
			last, err := list(ctx, next)
			if err != nil || len(last.Events) != 1 || last.HasMore || last.Events[0].Start == first.Events[1].Start || reads != 7 {
				t.Fatal("continuation re-read the window or changed page", err, reads)
			}
			// A fresh stdio process cannot reuse memory, but can validate the same result.
			reset := func() {
				f.service.mu.Lock()
				defer f.service.mu.Unlock()
				if f.service.page != nil {
					f.service.page.timer.Stop()
					f.service.page = nil
				}
			}
			reset()
			same, err := list(ctx, next)
			if err != nil || same.Total != 3 || same.HasMore || reads != 14 {
				t.Fatal("failed stateless continuation", err, reads)
			}
			// A different window, projection or offset must not consume a continuation.
			wrong := next
			wrong.Offset = 1
			if _, err := list(ctx, wrong); err == nil {
				t.Fatal("accepted wrong offset")
			}
			wrong = next
			wrong.End = "2026-10-18T00:00:00+03:00"
			if _, err := list(ctx, wrong); err == nil {
				t.Fatal("accepted wrong window")
			}
			if timing {
				if _, err := f.service.List(ctx, next); err == nil {
					t.Fatal("accepted timing token for details")
				}
				wrong = next
				wrong.Snapshot = ""
				if _, err := list(ctx, wrong); err == nil {
					t.Fatal("accepted bare availability offset")
				}
			}
			f.raw = RawEvent{}
			if _, err := list(ctx, next); err == nil {
				t.Fatal("accepted changed calendar")
			}
			fresh, err := list(ctx, q)
			if err != nil || fresh.Total != 0 || fresh.Snapshot != "" {
				t.Fatal("first page returned stale data", err)
			}
		})
	}
}

func TestSnapshotDetectsReorderedRowsAtSameTotal(t *testing.T) {
	s := &Service{}
	q := ListInput{CalendarID: "calendar1", Start: "start", End: "end", Limit: 2}
	key := listKey{q.CalendarID, q.Start, q.End, "", true}
	rows := []Event{{Start: "09:00"}, {Start: "10:00"}, {Start: "11:00"}}
	first, err := s.paginate(q, key, rows)
	if err != nil {
		t.Fatal(err)
	}
	defer s.page.timer.Stop()
	q.Snapshot = first.Snapshot
	q.Offset = first.NextOffset
	changed := []Event{{Start: "08:00"}, rows[0], rows[1]}
	if _, err := s.paginate(q, key, changed); err == nil || !strings.Contains(err.Error(), "restart") {
		t.Fatal("accepted changed order", err)
	}
}

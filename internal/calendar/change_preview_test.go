package calendar

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func checkGuestPreview(t *testing.T, f *fixture, e Event) {
	t.Helper()
	ctx := context.Background()
	before := f.writes
	in := ChangePreviewInput{CalendarID: e.CalendarID, EventID: e.ID, ExpectedRevision: e.Revision, Action: "edit"}
	out, err := f.service.PreviewChange(ctx, in)
	if err != nil || !out.Verified || out.AttendeeCount != 1 || out.EventURL == "" || out.Conflicts != nil {
		t.Fatal(out, err)
	}
	data, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{e.Title, e.Description, e.UID, e.Organizer, e.Attendees[0].Email} {
		if strings.Contains(string(data), private) {
			t.Fatal("private meeting details in preview")
		}
	}
	sig := f.raw.AttendeesEvents[0].Signature
	defer func() { f.raw.AttendeesEvents[0].Signature = sig }()
	f.raw.AttendeesEvents[0].Signature = "invalid"
	in.ExpectedRevision = revision(f.raw)
	out, err = f.service.PreviewChange(ctx, in)
	if err != nil || out.Verified || out.EventURL == "" {
		t.Fatal(out, err)
	}
	silent := false
	if _, err := f.service.Delete(ctx, DeleteInput{CalendarID: e.CalendarID, EventID: e.ID, ExpectedRevision: in.ExpectedRevision, SendCancellationNotice: &silent}); err == nil {
		t.Fatal("preview enabled unverified deletion")
	}
	if f.writes != before {
		t.Fatal("guest preview mutated the meeting")
	}
}

func TestChangePreview(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if _, err := f.service.Create(ctx, createInput()); err != nil {
		t.Fatal(err)
	}
	before := f.writes
	in := ChangePreviewInput{CalendarID: "calendar1", EventID: "event1", ExpectedRevision: revision(f.raw), Action: "reschedule",
		Start: "2026-10-12T10:30:00+03:00", End: "2026-10-12T11:30:00+03:00"}
	out, err := f.service.PreviewChange(ctx, in)
	if err != nil || out.Start != createInput().Start || out.ProposedStart != in.Start || out.ProposedEnd != in.End ||
		out.Conflicts == nil || *out.Conflicts != 0 || out.EventURL != "https://calendar.proton.me/event?Action=VIEW&CalendarID=calendar1&EventID=event1" {
		t.Fatal("the target must not conflict with itself", out, err)
	}
	other := f.raw
	other.ID = "other"
	interceptAPI(t, f, func(req *http.Request) (any, bool) {
		if req.URL.Path == "/api/calendar/v1/calendar1/events" {
			return map[string]any{"Events": []RawEvent{f.raw, other}}, true
		}
		return nil, false
	})
	out, err = f.service.PreviewChange(ctx, in)
	if err != nil || out.Conflicts == nil || *out.Conflicts != 1 || out.EventURL != "" {
		t.Fatal("expected one conflict across overlapping result sets", out, err)
	}
	other.CalendarID = "different"
	if got, err := f.service.PreviewChange(ctx, in); err == nil || got != (ChangePreview{}) {
		t.Fatal("failed overlap read returned a preview")
	}
	in.Action, in.Start, in.End = "cancel", "", ""
	out, err = f.service.PreviewChange(ctx, in)
	if err != nil || out.Cursor != "cursor1" || out.Conflicts != nil || out.EventURL == "" {
		t.Fatal(out, err)
	}
	f.changes = map[string]any{"CalendarModelEventID": "cursor2", "CalendarEvents": []any{map[string]any{"ID": in.EventID, "Action": 0}}}
	changes, err := f.service.Changes(ctx, ChangesInput{CalendarID: in.CalendarID, Cursor: out.Cursor})
	if err != nil || len(changes.Changes) != 1 || changes.Changes[0].EventID != in.EventID || changes.Changes[0].Action != "deleted" {
		t.Fatal(changes, err)
	}
	if f.writes != before {
		t.Fatal("preview wrote to the calendar")
	}
}

func TestChangePreviewRefusesAmbiguousRequests(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if _, err := f.service.Create(ctx, createInput()); err != nil {
		t.Fatal(err)
	}
	before := f.writes
	in := ChangePreviewInput{CalendarID: "calendar1", EventID: "event1", ExpectedRevision: revision(f.raw), Action: "edit"}
	for _, change := range []func(*ChangePreviewInput){
		func(p *ChangePreviewInput) { p.CalendarID = "other" },
		func(p *ChangePreviewInput) { p.EventID = "../event1" },
		func(p *ChangePreviewInput) { p.Action = "send" },
		func(p *ChangePreviewInput) { p.Start = createInput().Start },
		func(p *ChangePreviewInput) { p.Action = "reschedule"; p.Start = createInput().Start },
		func(p *ChangePreviewInput) { p.ExpectedRevision = "stale" },
		func(p *ChangePreviewInput) {
			f.raw.AttendeesInfo.MoreAttendees = 1
			p.ExpectedRevision = revision(f.raw)
		},
		func(p *ChangePreviewInput) { f.raw.IsOrganizer = 0; p.ExpectedRevision = revision(f.raw) },
	} {
		saved, request := f.raw, in
		change(&request)
		if out, err := f.service.PreviewChange(ctx, request); err == nil || out != (ChangePreview{}) {
			t.Fatal("unsafe preview", out)
		}
		f.raw = saved
	}
	if f.writes != before {
		t.Fatal("invalid preview issued a write")
	}
	series := createInput()
	series.RequestID = "series"
	series.RecurrenceRule = "FREQ=WEEKLY;COUNT=3"
	if _, err := f.service.Create(ctx, series); err != nil {
		t.Fatal(err)
	}
	in.ExpectedRevision = revision(f.raw)
	if _, err := f.service.PreviewChange(ctx, in); err == nil {
		t.Fatal("offered a single-event preview for a series")
	}
}

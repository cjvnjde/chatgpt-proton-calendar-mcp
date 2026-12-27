package calendar

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

// ChangePreviewInput describes a change the organizer will finish in Proton
// Calendar. A preview never grants permission to call Update or Delete.
type ChangePreviewInput struct {
	CalendarID       string `json:"calendar_id"`
	EventID          string `json:"event_id"`
	ExpectedRevision string `json:"expected_revision" jsonschema:"Exact revision from event_get"`
	Action           string `json:"action" jsonschema:"edit, reschedule or cancel"`
	Start            string `json:"start,omitempty" jsonschema:"Proposed RFC3339 start with offset for reschedule only"`
	End              string `json:"end,omitempty" jsonschema:"Proposed exclusive RFC3339 end with offset for reschedule only"`
}

type ChangePreview struct {
	Action        string `json:"action"`
	Start         string `json:"start"`
	End           string `json:"end"`
	Verified      bool   `json:"verified"`
	AttendeeCount int    `json:"attendee_count"`
	ProposedStart string `json:"proposed_start,omitempty"`
	ProposedEnd   string `json:"proposed_end,omitempty"`
	Conflicts     *int   `json:"conflicts,omitempty"`
	Cursor        string `json:"cursor,omitempty"`
	EventURL      string `json:"event_url,omitempty"`
}

func (s *Service) PreviewChange(ctx context.Context, in ChangePreviewInput) (ChangePreview, error) {
	if err := s.allowed(in.CalendarID); err != nil {
		return ChangePreview{}, err
	}
	if !ValidID(in.EventID) || in.ExpectedRevision == "" {
		return ChangePreview{}, errors.New("event ID and current revision required")
	}
	out := ChangePreview{Action: in.Action}
	switch in.Action {
	case "edit", "cancel":
		if in.Start != "" || in.End != "" {
			return ChangePreview{}, errors.New("only reschedule accepts new times")
		}
		if in.Action == "cancel" {
			// A later failed get cannot distinguish deletion from lost access.
			base, err := s.Changes(ctx, ChangesInput{CalendarID: in.CalendarID})
			if err != nil {
				return ChangePreview{}, err
			}
			out.Cursor = base.Cursor
		}
	case "reschedule":
		page, err := s.List(ctx, ListInput{CalendarID: in.CalendarID, Start: in.Start, End: in.End, Limit: 500})
		if err != nil {
			return ChangePreview{}, err
		}
		if page.HasMore {
			return ChangePreview{}, errors.New("too many overlapping events to check the proposed time")
		}
		conflicts := 0
		for _, other := range page.Events {
			if other.ID != in.EventID && !(other.Verified && strings.EqualFold(other.Status, "CANCELLED")) {
				conflicts++
			}
		}
		out.ProposedStart, out.ProposedEnd, out.Conflicts = in.Start, in.End, &conflicts
	default:
		return ChangePreview{}, errors.New("action must be edit, reschedule or cancel")
	}

	// List and Changes acquire the same lock. Check the target last, after
	// those reads, to catch a meeting that changed during the slot check.
	s.mu.Lock()
	defer s.mu.Unlock()
	ck, err := s.Client.UnlockCalendar(ctx, in.CalendarID)
	if err != nil {
		return ChangePreview{}, err
	}
	defer ck.Close()
	if err := s.writable(ctx, in.CalendarID, ck); err != nil {
		return ChangePreview{}, err
	}
	raw, err := s.getRaw(ctx, in.CalendarID, in.EventID)
	if err != nil {
		return ChangePreview{}, err
	}
	if revision(raw) != in.ExpectedRevision {
		return ChangePreview{}, errors.New("event changed; read it again before previewing")
	}
	if raw.IsOrganizer != 1 {
		return ChangePreview{}, errors.New("only the organizer can change a meeting")
	}
	e, err := s.open(raw, ck)
	if err != nil {
		return ChangePreview{}, err
	}
	if e.event.AllDay || e.event.RecurrenceRule != "" || e.model.Props.Get("RDATE") != nil || e.model.Props.Get("RECURRENCE-ID") != nil {
		return ChangePreview{}, errors.New("preview requires a timed, non-recurring event")
	}
	if !e.event.AttendeesComplete || strings.EqualFold(e.event.Status, "CANCELLED") {
		return ChangePreview{}, errors.New("event cancelled or attendee data incomplete")
	}
	out.Start, out.End = e.event.Start, e.event.End
	out.Verified, out.AttendeeCount = e.event.Verified, len(e.event.Attendees)
	if out.Conflicts == nil || *out.Conflicts == 0 {
		// Proton's VIEW route opens an authenticated event, never a public share.
		q := url.Values{"Action": {"VIEW"}, "CalendarID": {raw.CalendarID}, "EventID": {raw.ID}}
		out.EventURL = "https://calendar.proton.me/event?" + q.Encode()
	}
	return out, nil
}

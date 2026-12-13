package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"proton-calendar-mcp/internal/calendar"
)

type availabilityInput struct {
	CalendarID string `json:"calendar_id" jsonschema:"Calendar ID from calendars_list"`
	Start      string `json:"start" jsonschema:"Inclusive RFC3339 start with UTC offset"`
	End        string `json:"end" jsonschema:"Exclusive RFC3339 end with UTC offset, at most 90 days after start"`
	Limit      int    `json:"limit,omitempty" jsonschema:"Page size 1-500, default 500"`
	Offset     int    `json:"offset,omitempty" jsonschema:"Offset into sorted occurrences, default 0"`
	Snapshot   string `json:"snapshot,omitempty" jsonschema:"Required with nonzero offset. Use the snapshot returned with next_offset."`
}

// Keep this an allowlist. Extending calendar.Event must not expose new fields here.
type interval struct {
	Start    string `json:"start"`
	End      string `json:"end"`
	AllDay   bool   `json:"all_day"`
	Timezone string `json:"timezone"`
	Status   string `json:"status,omitempty"`
	Verified bool   `json:"verified"`
}

type availabilityPage struct {
	Events     []interval `json:"events"`
	Total      int        `json:"total"`
	HasMore    bool       `json:"has_more"`
	NextOffset int        `json:"next_offset"`
	Snapshot   string     `json:"snapshot,omitempty"`
}

func addAvailabilityTool(s *mcp.Server, read *mcp.ToolAnnotations, list func(context.Context, calendar.ListInput) (calendar.ListResult, error)) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "event_availability",
		Description: "Prefer this for scheduling. Return only occurrence times, timezone, all-day flag, status and signature verification. Use one window for related dates. Pass next_offset as offset and snapshot while has_more is true. On a stale page restart at zero. Never infer free time from an error or partial page. These are occurrences, not a busy/free decision.",
		Annotations: read,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in availabilityInput) (*mcp.CallToolResult, availabilityPage, error) {
		// Prefer one page even on clients that launch a fresh process per call.
		if in.Limit == 0 {
			in.Limit = 500
		}
		page, err := list(ctx, calendar.ListInput{
			CalendarID: in.CalendarID, Start: in.Start, End: in.End, Limit: in.Limit, Offset: in.Offset, Snapshot: in.Snapshot,
		})
		if err != nil {
			return nil, availabilityPage{}, errors.New("availability unavailable: check access, date range and pagination. Restart at offset zero after a change")
		}
		out := availabilityPage{
			Events: make([]interval, 0, len(page.Events)), Total: page.Total, HasMore: page.HasMore, NextOffset: page.NextOffset, Snapshot: page.Snapshot,
		}
		for _, e := range page.Events {
			e = e.TimingFields()
			out.Events = append(out.Events, interval{
				Start: e.Start, End: e.End, AllDay: e.AllDay, Timezone: e.Timezone, Status: e.Status, Verified: e.Verified,
			})
		}
		return nil, out, nil
	})
}

package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"proton-calendar-mcp/internal/calendar"
)

func TestAvailabilityOverMCP(t *testing.T) {
	ctx := t.Context()
	impl := &mcp.Implementation{Name: "test", Version: "1"}
	server := mcp.NewServer(impl, nil)
	const start, end = "2026-10-24T00:00:00+02:00", "2026-10-27T00:00:00+01:00"
	addAvailabilityTool(server, &mcp.ToolAnnotations{ReadOnlyHint: true}, func(_ context.Context, in calendar.ListInput) (calendar.ListResult, error) {
		if in.CalendarID != "allowed" || in.Start != start || in.End != end || in.Query != "" {
			return calendar.ListResult{}, errors.New("private-marker")
		}
		switch {
		case in.Offset == 0 && in.Limit == 500:
			return calendar.ListResult{Total: 2, HasMore: true, NextOffset: 1, Snapshot: "page1", Events: []calendar.Event{{
				Start: "2026-10-25T02:15:00+02:00", End: "2026-10-25T02:45:00+01:00", Timezone: "Europe/Berlin", Status: "tentative",
				ID: "private-marker", Title: "private-marker", Location: "private-marker", Organizer: "private-marker",
				Attendees: []calendar.Attendee{{Email: "private-marker"}}, Description: "private-marker", UID: "private-marker",
			}}}, nil
		case in.Offset == 1 && in.Limit == 1 && in.Snapshot == "page1":
			return calendar.ListResult{Total: 2, NextOffset: 2, Events: []calendar.Event{{
				Start: "2026-10-26", End: "2026-10-27", AllDay: true, Verified: true, Timezone: "UTC", Status: "private-marker",
			}}}, nil
		case in.Offset == 2:
			return calendar.ListResult{Total: 2, NextOffset: 2}, nil
		default:
			return calendar.ListResult{}, errors.New("unexpected paging")
		}
	})
	a, b := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(impl, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	call := func(id string, offset, limit int) *mcp.CallToolResult {
		t.Helper()
		args := map[string]any{"calendar_id": id, "start": start, "end": end, "offset": offset}
		if offset == 1 {
			args["snapshot"] = "page1"
		}
		if limit != 0 {
			args["limit"] = limit
		}
		r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "event_availability", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(r)
		if err != nil || strings.Contains(string(data), "private-marker") {
			t.Fatal("private value in MCP result or encoding error", err)
		}
		return r
	}
	for i, want := range []string{
		`{"events":[{"start":"2026-10-25T02:15:00+02:00","end":"2026-10-25T02:45:00+01:00","all_day":false,"timezone":"Europe/Berlin","status":"TENTATIVE","verified":false}],"total":2,"has_more":true,"next_offset":1,"snapshot":"page1"}`,
		`{"events":[{"start":"2026-10-26","end":"2026-10-27","all_day":true,"timezone":"UTC","status":"UNKNOWN","verified":true}],"total":2,"has_more":false,"next_offset":2}`,
		`{"events":[],"total":2,"has_more":false,"next_offset":2}`,
	} {
		r := call("allowed", i, i)
		if r.IsError || len(r.Content) != 1 {
			t.Fatalf("page %d: %v", i, r)
		}
		var expected, text any
		if json.Unmarshal([]byte(want), &expected) != nil || json.Unmarshal([]byte(r.Content[0].(*mcp.TextContent).Text), &text) != nil ||
			!reflect.DeepEqual(expected, text) || !reflect.DeepEqual(expected, r.StructuredContent) {
			t.Fatalf("page %d: incorrect projection: %v", i, r.StructuredContent)
		}
	}
	if !call("denied", 0, 0).IsError {
		t.Fatal("a failed list must not become an empty calendar")
	}
}

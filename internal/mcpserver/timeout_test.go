package mcpserver

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"proton-calendar-mcp/internal/calendar"
)

func TestConfiguredToolDeadline(t *testing.T) {
	ctx := t.Context()
	const budget = 10 * time.Second
	server := New(&calendar.Service{}, slog.Default(), budget)
	type result struct {
		WithinBudget bool `json:"within_budget"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "check_deadline"}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, result, error) {
		d, ok := ctx.Deadline()
		left := time.Until(d)
		return nil, result{ok && left > 0 && left <= budget}, nil
	})
	a, b := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "check_deadline", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := r.StructuredContent.(map[string]any)
	if r.IsError || !ok || got["within_budget"] != true {
		t.Fatal("tool did not receive the configured deadline", r)
	}
}

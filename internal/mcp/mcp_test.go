package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/go-nick/kalango-tui/internal/control"
)

// connect starts the MCP server against a socket and returns a client session.
func connect(t *testing.T, socket string) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	s := mcp.NewServer(&mcp.Implementation{Name: "kalango", Version: "test"}, &mcp.ServerOptions{Instructions: instructions})
	register(s, socket)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func text(r *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range r.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestToolsForwardToTheSocket(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "kalango.sock")
	ln, err := control.Listen(socket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var got []control.Request
	go control.Serve(ln, func(r control.Request) control.Response {
		got = append(got, r)
		if r.Method == "run" {
			return control.Response{ID: r.ID, Error: "kalango lets the AI watch but not drive"}
		}
		return control.Response{ID: r.ID, Result: json.RawMessage(`{"section":"Overview"}`)}
	})

	cs := connect(t, socket)
	ctx := context.Background()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 11 {
		t.Fatalf("%d tools", len(tools.Tools))
	}
	for _, tool := range tools.Tools {
		if tool.Name == "kalango_state" && (tool.Annotations == nil || !tool.Annotations.ReadOnlyHint) {
			t.Fatal("kalango_state should be marked read-only")
		}
	}

	r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "kalango_state"})
	if err != nil || r.IsError || text(r) != `{"section":"Overview"}` {
		t.Fatalf("state: %v %+v", err, r)
	}
	r, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "kalango_open", Arguments: map[string]string{"section": "System", "tab": "Boot"}})
	if err != nil || r.IsError {
		t.Fatalf("open: %v %+v", err, r)
	}
	if last := got[len(got)-1]; last.Method != "open" || !strings.Contains(string(last.Params), `"tab":"Boot"`) {
		t.Fatalf("socket got %s %s", last.Method, last.Params)
	}
	// kalango's refusals reach the agent as readable tool errors
	r, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "kalango_run", Arguments: map[string]string{"action": "dry-run"}})
	if err != nil || !r.IsError || !strings.Contains(text(r), "watch but not drive") {
		t.Fatalf("run: %v %+v", err, r)
	}
}

func TestNoKalangoOpen(t *testing.T) {
	cs := connect(t, filepath.Join(t.TempDir(), "none.sock"))
	r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "kalango_state"})
	if err != nil || !r.IsError || !strings.Contains(text(r), "start it with 'kalango'") {
		t.Fatalf("%v %+v", err, r)
	}
}

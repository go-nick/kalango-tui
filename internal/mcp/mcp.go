// Package mcp serves the running kalango to AI agents over the Model Context
// Protocol. It's a thin layer over the control socket: every tool is one socket
// request, so the rules the app enforces (the person's chosen mode, the password
// screen) apply to agents whichever harness they run in.
package mcp

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/go-nick/kalango-tui/internal/control"
	"github.com/go-nick/kalango-tui/internal/version"
)

const instructions = `kalango is the app that shows and updates a kalango machine (openSUSE Tumbleweed with KDE Plasma). These tools see and drive the kalango app the person has open in a terminal: they watch every step on their screen.

Rules:
- The person decides what you may do, with m in kalango: off, watching (read only) or driving. If a tool says access is off or watch-only, ask the person to press m; don't work around it.
- You can never type, receive or see a password. Privileged actions, such as the dry run, stop at kalango's password screen for the person. While kalango_state says screen "password", wait and tell the person what to do.
- Actions take time: after kalango_run, poll kalango_state until screen is "report", then read it with kalango_report.
- Explain what you're doing in plain words; the person sees each action in kalango's header and in History.`

// Serve runs the MCP server on stdin and stdout until the client hangs up.
func Serve(ctx context.Context) error {
	s := mcp.NewServer(&mcp.Implementation{Name: "kalango", Title: "kalango", Version: version.String()}, &mcp.ServerOptions{Instructions: instructions})
	register(s, control.Path())
	return s.Run(ctx, &mcp.StdioTransport{})
}

// Inputs of the tools; their descriptions become the JSON Schema agents read.
type (
	noInput        struct{}
	inventoryInput struct {
		Category string `json:"category,omitempty" jsonschema:"Core (built by kalango), Base (what openSUSE installed), Boot (kernel, drivers, firmware, bootloader), System (system tools) or Extras (what the person installed). Leave empty for all"`
		All      bool   `json:"all,omitempty" jsonschema:"include libraries and other packages that aren't apps"`
	}
	openInput struct {
		Section string `json:"section" jsonschema:"Overview, kalango, System, Your apps or History"`
		Tab     string `json:"tab,omitempty" jsonschema:"within System: Base, Boot or System"`
	}
	selectInput struct {
		Package string `json:"package" jsonschema:"exact package name, for example MozillaFirefox"`
	}
	runInput struct {
		Action string `json:"action" jsonschema:"dry-run: asks zypper what an update would change. The only action available so far"`
	}
)

func register(s *mcp.Server, socket string) {
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true}
	notDestructive := false
	drives := &mcp.ToolAnnotations{DestructiveHint: &notDestructive}

	add(s, socket, &mcp.Tool{Name: "kalango_state", Title: "What kalango shows",
		Description: "What's on the person's kalango screen right now, as data: the open section and tab, the selected package and its status, an open plan, the password screen, a running action and its progress, the report text, counts of updates, the buttons on screen, what the AI may do, and recent activity by the person and the AI.",
		Annotations: readOnly}, "state", func(noInput) any { return nil })
	add(s, socket, &mcp.Tool{Name: "kalango_inventory", Title: "What's installed",
		Description: "Packages on this machine by kalango's categories, with version, repository, waiting update, why each is in its category, and whether the person asked for it. Apps only unless all is set.",
		Annotations: readOnly}, "inventory", func(in inventoryInput) any { return in })
	add(s, socket, &mcp.Tool{Name: "kalango_report", Title: "The latest dry run",
		Description: "The latest DUP --dry-run result as data: packages to upgrade, install, remove or downgrade, download size, whether a restart is needed, and zypper's problems if it couldn't work out the update.",
		Annotations: readOnly}, "report", func(noInput) any { return nil })
	add(s, socket, &mcp.Tool{Name: "kalango_open", Title: "Open a section",
		Description: "Open a section of kalango on the person's screen, and a tab within System.",
		Annotations: drives}, "open", func(in openInput) any { return in })
	add(s, socket, &mcp.Tool{Name: "kalango_select", Title: "Show a package",
		Description: "Open the section a package belongs to and select it, so its details show on the person's screen.",
		Annotations: drives}, "select", func(in selectInput) any { return in })
	add(s, socket, &mcp.Tool{Name: "kalango_run", Title: "Run an action",
		Description: "Start a kalango action on the person's screen. dry-run asks zypper what an update would change and installs nothing; it needs the root password, which only the person can type in kalango. Then poll kalango_state.",
		Annotations: drives}, "run", func(in runInput) any { return in })
	add(s, socket, &mcp.Tool{Name: "kalango_refresh", Title: "Read the lists again",
		Description: "Make kalango read what's installed again, for example after the person installed something.",
		Annotations: drives}, "refresh", func(noInput) any { return nil })
	add(s, socket, &mcp.Tool{Name: "kalango_close", Title: "Close the open page",
		Description: "Close an open plan or report, back to the section. It can't close the person's password screen.",
		Annotations: drives}, "close", func(noInput) any { return nil })
}

// add registers a tool that forwards to one socket method. Errors from kalango,
// such as "AI access is off", come back as tool errors the agent can read.
func add[In any](s *mcp.Server, socket string, tool *mcp.Tool, method string, params func(In) any) {
	mcp.AddTool(s, tool, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		result, err := call(socket, method, params(in))
		if err != nil {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil, nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(result)}}}, nil, nil
	})
}

// call opens the socket for one request, so a kalango opened or reopened later is
// found without restarting the agent.
func call(socket, method string, params any) (json.RawMessage, error) {
	c, err := control.Dial(socket)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	out, err := c.Call(method, params)
	if errors.Is(err, control.ErrNotRunning) {
		return nil, control.ErrNotRunning
	}
	return out, err
}

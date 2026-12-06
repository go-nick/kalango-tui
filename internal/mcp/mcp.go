// Package mcp serves the running kalango to AI agents over the Model Context
// Protocol. It's a thin layer over the control socket: every tool is one socket
// request, so the rules the app enforces (the person's chosen mode, the password
// screen) apply to agents whichever harness they run in.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/go-nick/kalango-tui/internal/control"
	"github.com/go-nick/kalango-tui/internal/update"
	"github.com/go-nick/kalango-tui/internal/version"
)

const instructions = `kalango is the app that shows and updates a kalango machine: openSUSE Tumbleweed with KDE Plasma, set up the kalango way. These tools see and drive the kalango app the person has open in a terminal; they see every step you take on their screen. Many people use kalango because they'd rather not learn zypper: speak plainly, and explain before acting.

What kalango shows:
- kalango (category Core): apps kalango itself builds and ships (its top bar, launcher, terminal, window borders). They're tied to exact KWin or Qt versions.
- System (Base, Boot, System): what openSUSE installed: the desktop, the kernel and boot chain, system tools.
- Your apps (Extras): what the person installed themselves. kalango doesn't test these and never blocks them, but the person cares about them most.
- DUP --dry-run asks zypper what an update ("zypper dup") would change, and installs nothing. Its report has a watchOut list: kalango's own judgement of what matters, with the reason as far as facts show (zypper doesn't say why it removes packages) and a suggestion.

Rules:
- The person decides what you may do, with m in kalango: off, watching (read and talk) or driving (also act). If a tool says access is off or watch-only, ask the person to press m; don't work around it.
- You can never type, receive or see a password. Privileged actions (the dry run, locking a package) stop at kalango's password screen for the person. While kalango_state says screen "password", wait and tell them what to do.
- Actions take time: after kalango_run, poll kalango_state until screen is "report", or wait for the event in kalango_listen.

After a dry run, before anything else: read kalango_report and go through its watchOut with the person, warnings first. A package they installed themselves being removed always comes first: name it, say why as watchOut states it, and offer to keep it (k in the report, or kalango_lock while driving). Say plainly when something is expected and needs nothing. Mention a new kernel means a restart. Don't hide removals inside a summary.

Talking: if the person wants to work through something in kalango, open it with kalango_launch, which asks them first what you may do. Talk with kalango_say, and wait with kalango_listen: it returns the person's replies, important events (a dry run started or finished, a lock changed, an error) or "still waiting" (call it again). React to events without waiting to be asked. When it says "closed", the person ended the chat: continue in your own session.`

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
		Action string `json:"action" jsonschema:"dry-run asks zypper what an update would change; update installs it"`
	}
	reportInput struct {
		Upgrades bool `json:"upgrades,omitempty" jsonschema:"also list every package to upgrade; long"`
	}
	searchInput struct {
		Term string `json:"term" jsonschema:"a word in the package's name, for example krohnkite"`
	}
	installInput struct {
		Packages []string `json:"packages" jsonschema:"exact package names, from kalango_search; several go in one transaction"`
	}
	lockInput struct {
		Package string `json:"package" jsonschema:"exact package name, for example bitwarden"`
		Unlock  bool   `json:"unlock,omitempty" jsonschema:"release a locked package instead of locking it"`
	}
	sayInput struct {
		Text string `json:"text" jsonschema:"your message to the person, in plain words"`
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
		Description: "Packages on this machine by kalango's categories: name, version, waiting update, category, summary, whether the person installed it and whether it's locked. Apps only unless all is set; narrow it with category.",
		Annotations: readOnly}, "inventory", func(in inventoryInput) any { return in })
	add(s, socket, &mcp.Tool{Name: "kalango_report", Title: "The latest dry run",
		Description: "The latest DUP --dry-run result. watchOut is kalango's judgement, to go through with the person first: each finding has a level (warn, info, expected), the risk, why as far as facts on the machine show, and a suggestion. Then counts, download size, whether a restart is needed, zypper's problems, and the packages to remove, install or downgrade. Upgrades are only counted (a Tumbleweed update has over a thousand); set upgrades to list them.",
		Annotations: readOnly}, "report", func(in reportInput) any { return in })
	add(s, socket, &mcp.Tool{Name: "kalango_open", Title: "Open a section",
		Description: "Open a section of kalango on the person's screen, and a tab within System.",
		Annotations: drives}, "open", func(in openInput) any { return in })
	add(s, socket, &mcp.Tool{Name: "kalango_select", Title: "Show a package",
		Description: "Open the section a package belongs to and select it, so its details show on the person's screen.",
		Annotations: drives}, "select", func(in selectInput) any { return in })
	add(s, socket, &mcp.Tool{Name: "kalango_run", Title: "Run an action",
		Description: "Start a kalango action on the person's screen. dry-run asks zypper what an update would change and installs nothing. update installs exactly what the latest dry run showed; it refuses without a recent dry run, and only start it when the person asked to update, after going through the watch-out with them. Both may need the root password, which only the person can type. update also waits for the person to press enter on its summary in kalango: that is their go-ahead, never yours. Then poll kalango_state, or wait for the event in kalango_listen; an update takes a while and can't be stopped halfway.",
		Annotations: drives}, "run", func(in runInput) any { return in })
	add(s, socket, &mcp.Tool{Name: "kalango_refresh", Title: "Read the lists again",
		Description: "Make kalango read what's installed again, for example after the person installed something.",
		Annotations: drives}, "refresh", func(noInput) any { return nil })
	add(s, socket, &mcp.Tool{Name: "kalango_close", Title: "Close the open page",
		Description: "Close an open plan or report, back to the section. It can't close the person's password screen.",
		Annotations: drives}, "close", func(noInput) any { return nil })
	mcp.AddTool(s, &mcp.Tool{Name: "kalango_search", Title: "Search the repositories",
		Description: "Search openSUSE's repositories and kalango's for packages with a word in their name: name, summary and whether it's installed. Reads only; works without kalango open.",
		Annotations: readOnly}, func(ctx context.Context, req *mcp.CallToolRequest, in searchInput) (*mcp.CallToolResult, any, error) {
		found, err := update.Search(ctx, in.Term)
		if err != nil {
			return result(nil, err)
		}
		if found == nil {
			found = []update.Found{}
		}
		out, _ := json.Marshal(found)
		return result(out, nil)
	})
	add(s, socket, &mcp.Tool{Name: "kalango_install", Title: "Install a package",
		Description: "Ask to install one or more packages: kalango lists them for the person, who installs them all with one enter, then types the root password if sudo asks. They go in one zypper transaction. Packages already installed are skipped. A package missing from the package lists may be newer than them: if they're over an hour old, kalango keeps the list open so the person can refresh them (ctrl+r) and look again; otherwise unknown packages are skipped. If nothing is left, this fails at once. Only when the person asked for it. Find exact names with kalango_search. A listening agent gets the outcome as an event.",
		Annotations: drives}, "install", func(in installInput) any { return map[string][]string{"packages": in.Packages} })
	mcp.AddTool(s, &mcp.Tool{Name: "kalango_lock", Title: "Keep or release a package",
		Description: "Lock a package so zypper never updates or removes it, for example one the update would remove; or release it with unlock. It needs the root password, which only the person can type in kalango. Then check kalango_state: its note says how it went, and locked lists the locks.",
		Annotations: drives}, func(ctx context.Context, req *mcp.CallToolRequest, in lockInput) (*mcp.CallToolResult, any, error) {
		method := "lock"
		if in.Unlock {
			method = "unlock"
		}
		return result(call(socket, method, map[string]string{"package": in.Package}))
	})
	add(s, socket, &mcp.Tool{Name: "kalango_say", Title: "Talk to the person",
		Description: "Show a message to the person in kalango's chat. Then wait for their reply with kalango_listen.",
		Annotations: drives}, "say", func(in sayInput) any { return in })
	mcp.AddTool(s, &mcp.Tool{Name: "kalango_listen", Title: "Wait for the person's reply",
		Description: "Wait for the person to reply in kalango's chat, or for something important to happen. Returns status \"replied\" with their messages (and any events), \"event\" with events such as a dry run finishing (each with a hint of what to do next), \"still waiting\" after about a minute (call it again), or \"closed\" when they ended the chat.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, any, error) {
		return result(callWait(socket, "listen", nil, 60*time.Second))
	})
	mcp.AddTool(s, &mcp.Tool{Name: "kalango_launch", Title: "Open kalango for the person",
		Description: "Open kalango in a terminal window on the person's screen. It first asks them whether you may drive, watch or nothing. Does nothing if kalango is already open.",
		Annotations: drives}, func(ctx context.Context, req *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, any, error) {
		return result(launch(socket))
	})
}

func result(out json.RawMessage, err error) (*mcp.CallToolResult, any, error) {
	if err != nil {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil, nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(out)}}}, nil, nil
}

// launch opens kalango --ask-ai in a terminal window, unless it's already open.
func launch(socket string) (json.RawMessage, error) {
	if c, err := control.Dial(socket); err == nil {
		c.Close()
		return json.RawMessage(`{"status":"kalango is already open; use kalango_state"}`), nil
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	terminal := os.Getenv("TERMINAL")
	if terminal == "" {
		terminal = "konsole"
	}
	if _, err := exec.LookPath(terminal); err != nil {
		return nil, fmt.Errorf("no terminal to open kalango in (%s); ask the person to run 'kalango --ask-ai'", terminal)
	}
	cmd := exec.Command(terminal, "-e", self, "--ask-ai")
	// Its own session, so it outlives this MCP server
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go cmd.Wait()
	// Wait for the socket, so the next tool call finds kalango
	for range 50 {
		time.Sleep(200 * time.Millisecond)
		if c, err := control.Dial(socket); err == nil {
			c.Close()
			return json.RawMessage(`{"status":"opened","next":"kalango asks the person what you may do; poll kalango_state until screen isn't \"consent\""}`), nil
		}
	}
	return nil, fmt.Errorf("kalango didn't start in time; ask the person to run 'kalango --ask-ai'")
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
	return callWait(socket, method, params, 30*time.Second)
}

func callWait(socket, method string, params any, wait time.Duration) (json.RawMessage, error) {
	c, err := control.Dial(socket)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	out, err := c.CallTimeout(method, params, wait)
	if errors.Is(err, control.ErrNotRunning) {
		return nil, control.ErrNotRunning
	}
	return out, err
}

// kalango shows what's installed on a kalango machine and helps keep it updated.
//
//	kalango                       open the app
//	kalango inventory [--json]    print what's installed
//	kalango dup --dry-run --json  print what an update would change
//	kalango mcp                   let AI agents see and drive the open app (MCP over stdio)
//	kalango --version
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/go-nick/kalango-tui/internal/control"
	"github.com/go-nick/kalango-tui/internal/inventory"
	kmcp "github.com/go-nick/kalango-tui/internal/mcp"
	"github.com/go-nick/kalango-tui/internal/ui"
	"github.com/go-nick/kalango-tui/internal/version"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "kalango:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return app(false)
	}
	switch args[0] {
	case "--help", "-h", "help":
		fmt.Print(usage)
		return nil
	case "--ask-ai":
		return app(true)
	case "--version":
		fmt.Println(version.String())
		return nil
	case "--list":
		return inventoryCmd(false)
	case "inventory":
		return inventoryCmd(len(args) > 1 && args[1] == "--json")
	case "dup":
		if len(args) < 3 || args[1] != "--dry-run" || args[2] != "--json" {
			return fmt.Errorf("usage: kalango dup --dry-run --json")
		}
		return dryRunCmd()
	case "mcp":
		return kmcp.Serve(context.Background())
	}
	return fmt.Errorf("unknown command %q; see kalango --help", args[0])
}

const usage = `kalango shows what's installed on a kalango machine and helps keep it updated.

  kalango                       open the app
  kalango inventory [--json]    print what's installed
  kalango dup --dry-run --json  print what an update would change (asks for the root password)
  kalango mcp                   let AI agents see and drive the open app (MCP over stdio)
  kalango --ask-ai              open the app for an AI agent: first asks you what it may do
  kalango --version
`

// inventoryCmd prints what's installed: tab-separated text, or JSON.
func inventoryCmd(asJSON bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	inv, err := inventory.Load(ctx)
	if err != nil {
		return err
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(inv.Packages)
	}
	for _, c := range inventory.Categories {
		for _, p := range inv.In(c, true) {
			app := ""
			if p.App {
				app = "app"
			}
			fmt.Printf("%s\t%s\t%s\t%s\t%s\n", c, p.Name, p.Version, p.Repo, app)
		}
	}
	return nil
}

// app opens the interface, with the control socket agents use to see and drive it.
// If the socket can't be opened, kalango still works, and says so in its header.
// askAI starts by asking the person what the AI that opened kalango may do.
func app(askAI bool) error {
	ln, err := control.Listen(control.Path())
	status := ""
	if err != nil {
		status = "unavailable (" + err.Error() + ")"
	}
	model := ui.New(status)
	if askAI {
		model = model.WithAIRequest()
	}
	p := tea.NewProgram(model, tea.WithAltScreen(), tea.WithMouseCellMotion())
	if ln != nil {
		defer ln.Close()
		go control.Serve(ln, func(req control.Request) control.Response {
			reply := make(chan control.Response, 1)
			p.Send(ui.ControlMsg{Req: req, Reply: reply})
			// Listening waits for the person to reply; the rest answer at once
			wait := 10 * time.Second
			if req.Method == "listen" {
				wait = ui.ListenWait
			}
			select {
			case r := <-reply:
				return r
			case <-time.After(wait):
				if req.Method == "listen" {
					return control.Response{ID: req.ID, Result: []byte(`{"status":"still waiting","messages":[]}`)}
				}
				return control.Response{ID: req.ID, Error: "kalango didn't answer in time"}
			}
		})
	}
	_, err = p.Run()
	return err
}

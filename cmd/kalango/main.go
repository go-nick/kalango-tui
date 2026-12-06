// kalango shows what's installed on a kalango machine and helps keep it updated.
//
//	kalango                       open the app
//	kalango inventory [--json]    print what's installed
//	kalango dup --dry-run --json  print what an update would change
//	kalango --version
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/go-nick/kalango-tui/internal/inventory"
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
		_, err := tea.NewProgram(ui.New(), tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
		return err
	}
	switch args[0] {
	case "--help", "-h", "help":
		fmt.Print(usage)
		return nil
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
	}
	return fmt.Errorf("unknown command %q; see kalango --help", args[0])
}

const usage = `kalango shows what's installed on a kalango machine and helps keep it updated.

  kalango                       open the app
  kalango inventory [--json]    print what's installed
  kalango dup --dry-run --json  print what an update would change (asks for the root password)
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

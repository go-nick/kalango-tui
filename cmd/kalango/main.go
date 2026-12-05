// kalango shows what's installed on a kalango machine.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/go-nick/kalango-tui/internal/inventory"
	"github.com/go-nick/kalango-tui/internal/ui"
	"github.com/go-nick/kalango-tui/internal/version"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--list":
			list()
			return
		case "--version":
			fmt.Println(version.String())
			return
		}
	}
	if _, err := tea.NewProgram(ui.New(), tea.WithAltScreen(), tea.WithMouseCellMotion()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "kalango:", err)
		os.Exit(1)
	}
}

// list prints the inventory as plain text, for scripts and debugging.
func list() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	inv, err := inventory.Load(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "kalango:", err)
		os.Exit(1)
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
}

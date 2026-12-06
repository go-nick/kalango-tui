package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"

	"github.com/go-nick/kalango-tui/internal/update"
)

// dryRunCmd prints what zypper dup would change, as JSON. sudo asks for the
// password on the terminal itself when it needs one; kalango never sees it here.
func dryRunCmd() error {
	ctx := context.Background()
	if update.NeedsPassword(ctx) {
		fmt.Fprintln(os.Stderr, "zypper only answers as root, even for a dry run.")
		sudo := exec.CommandContext(ctx, "sudo", "-v")
		sudo.Stdin, sudo.Stdout, sudo.Stderr = os.Stdin, os.Stderr, os.Stderr
		if err := sudo.Run(); err != nil {
			return fmt.Errorf("sudo: %w", err)
		}
	}
	for ev := range update.DryRun(ctx, "") {
		if !ev.Done {
			fmt.Fprintln(os.Stderr, ev.Step)
			continue
		}
		if ev.Err != nil {
			return ev.Err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(ev.Preview)
	}
	return fmt.Errorf("zypper stopped without an answer")
}

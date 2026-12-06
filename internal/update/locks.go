package update

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Locks returns the packages zypper keeps as they are: never updated, never
// removed. Reading them needs no root.
func Locks(ctx context.Context) (map[string]bool, error) {
	cmd := exec.CommandContext(ctx, "zypper", "--no-refresh", "--non-interactive", "--xmlout", "locks")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return nil, fmt.Errorf("zypper locks: %w", err)
	}
	return parseLocks(out)
}

func parseLocks(data []byte) (map[string]bool, error) {
	var doc struct {
		Locks []struct {
			Names []string `xml:"name"`
		} `xml:"locks>lock"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("reading zypper's locks: %w", err)
	}
	locked := map[string]bool{}
	for _, l := range doc.Locks {
		for _, n := range l.Names {
			locked[strings.TrimSpace(n)] = true
		}
	}
	return locked, nil
}

// SetLock locks or unlocks a package, as root. The password goes to sudo on its
// standard input; empty when sudo remembers a recent one.
func SetLock(ctx context.Context, password, name string, lock bool) error {
	verb := "removelock"
	if lock {
		verb = "addlock"
	}
	args := []string{"-n"}
	if password != "" {
		args = []string{"-S", "-p", ""}
	}
	args = append(args, "zypper", "--non-interactive", verb, name)
	cmd := exec.CommandContext(ctx, "sudo", args...)
	if password != "" {
		cmd.Stdin = strings.NewReader(password + "\n")
	}
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("zypper %s %s: %v: %s", verb, name, err, strings.TrimSpace(out.String()))
	}
	return nil
}

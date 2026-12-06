// Package update asks zypper what an update would do, and later runs it.
package update

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Change is one package an update would touch.
type Change struct {
	Name string `json:"name"`
	Old  string `json:"old,omitempty"` // installed version, if any
	New  string `json:"new"`           // version after the update
	Repo string `json:"repo,omitempty"`
}

// Preview is zypper's answer to "what would zypper dup do?".
type Preview struct {
	Upgrade      []Change `json:"upgrade"`
	Install      []Change `json:"install"`
	Remove       []Change `json:"remove"`
	Downgrade    []Change `json:"downgrade"`
	Reinstall    []Change `json:"reinstall"`
	ChangeArch   []Change `json:"changeArch"`
	DownloadSize int64    `json:"downloadSize"`
	NeedReboot   bool     `json:"needReboot"`
	// Problems are zypper's own words when it can't work out an update, for
	// example when a new KWin conflicts with a package built for the old one
	Problems []string `json:"problems"`
}

// Changes is how many packages the update would touch.
func (p *Preview) Changes() int {
	return len(p.Upgrade) + len(p.Install) + len(p.Remove) + len(p.Downgrade) + len(p.Reinstall) + len(p.ChangeArch)
}

// ErrWrongPassword means sudo refused the password.
var ErrWrongPassword = errors.New("wrong password")

// NeedsPassword reports whether sudo would ask for a password: false when sudo
// still remembers a recent one.
func NeedsPassword(ctx context.Context) bool {
	return exec.CommandContext(ctx, "sudo", "-n", "true").Run() != nil
}

// CheckPassword asks sudo whether the password is right. The password goes to sudo
// on its standard input, never on the command line, where other users could see it.
func CheckPassword(ctx context.Context, password string) error {
	cmd := exec.CommandContext(ctx, "sudo", "-S", "-p", "", "-v")
	cmd.Stdin = strings.NewReader(password + "\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if strings.Contains(stderr.String(), "incorrect password") || strings.Contains(stderr.String(), "Sorry, try again") {
			return ErrWrongPassword
		}
		return fmt.Errorf("sudo: %s", strings.TrimSpace(stderr.String()))
	}
	return nil
}

// Event is what the dry run reports while it works: a step zypper is on, or the end.
type Event struct {
	Step    string // what zypper is doing, in its words
	Percent int    // progress of that step, -1 when zypper doesn't say
	Done    bool
	Preview *Preview
	Result  *Result // a real update's outcome
	Err     error
}

// DryRun runs zypper dup --dry-run as root in the background and reports each step
// zypper takes, then its answer. password may be empty when sudo remembers one.
func DryRun(ctx context.Context, password string) <-chan Event {
	return rootEvents(ctx, password, func(out []byte, stderr string, runErr error) Event {
		p, err := parse(out)
		if err != nil {
			if stderr != "" {
				err = fmt.Errorf("%v: %s", err, stderr)
			} else if runErr != nil {
				err = fmt.Errorf("%v (%v)", err, runErr)
			}
			return Event{Done: true, Err: err}
		}
		return Event{Done: true, Preview: p}
	}, "dup", "--dry-run")
}

// rootEvents runs zypper as root in the background, reports each step it takes, and
// ends with what finish makes of its whole output. password may be empty when sudo
// remembers one.
func rootEvents(ctx context.Context, password string, finish func(out []byte, stderr string, runErr error) Event, zypperArgs ...string) <-chan Event {
	events := make(chan Event, 16)
	go func() {
		defer close(events)
		args := []string{"-n"}
		if password != "" {
			args = []string{"-S", "-p", ""}
		}
		args = append(append(args, "zypper", "--non-interactive", "--xmlout"), zypperArgs...)
		cmd := exec.CommandContext(ctx, "sudo", args...)
		if password != "" {
			cmd.Stdin = strings.NewReader(password + "\n")
		}
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			events <- Event{Done: true, Err: err}
			return
		}
		if err := cmd.Start(); err != nil {
			events <- Event{Done: true, Err: err}
			return
		}
		// Keep everything for the final answer, and watch it go by for progress
		var all bytes.Buffer
		watch(io.TeeReader(stdout, &all), events)
		runErr := cmd.Wait()
		events <- finish(all.Bytes(), strings.TrimSpace(stderr.String()), runErr)
	}()
	return events
}

// watch reads zypper's XML as it arrives and reports its progress and messages.
func watch(r io.Reader, events chan<- Event) {
	dec := xml.NewDecoder(r)
	for {
		tok, err := dec.Token()
		if err != nil {
			// The rest still lands in the buffer for parsing
			io.Copy(io.Discard, r)
			return
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "progress":
			ev := Event{Percent: -1}
			for _, a := range start.Attr {
				switch a.Name.Local {
				case "name":
					ev.Step = a.Value
				case "value":
					if v, err := strconv.Atoi(a.Value); err == nil {
						ev.Percent = v
					}
				}
			}
			if ev.Step != "" {
				events <- ev
			}
		case "message":
			var text string
			if dec.DecodeElement(&text, &start) == nil && strings.TrimSpace(text) != "" {
				events <- Event{Step: strings.TrimSpace(text), Percent: -1}
			}
		}
	}
}

type solvable struct {
	Name       string `xml:"name,attr"`
	Edition    string `xml:"edition,attr"`
	EditionOld string `xml:"edition-old,attr"`
	Repository string `xml:"repository,attr"`
}

func parse(data []byte) (*Preview, error) {
	var doc struct {
		Messages []struct {
			Type string `xml:"type,attr"`
			Text string `xml:",chardata"`
		} `xml:"message"`
		// When zypper can't work out a request, non-interactive, it still writes the
		// question it would ask: the problem and the solutions it would offer
		Prompts []struct {
			Description string `xml:"description"`
		} `xml:"prompt"`
		Summary *struct {
			DownloadSize int64      `xml:"download-size,attr"`
			NeedReboot   bool       `xml:"need-reboot,attr"`
			Upgrade      []solvable `xml:"to-upgrade>solvable"`
			Install      []solvable `xml:"to-install>solvable"`
			Remove       []solvable `xml:"to-remove>solvable"`
			Downgrade    []solvable `xml:"to-downgrade>solvable"`
			Reinstall    []solvable `xml:"to-reinstall>solvable"`
			ChangeArch   []solvable `xml:"to-change-arch>solvable"`
		} `xml:"install-summary"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("zypper's answer isn't readable XML: %w", err)
	}
	p := &Preview{}
	for _, m := range doc.Messages {
		if m.Type == "error" {
			p.Problems = append(p.Problems, strings.TrimSpace(m.Text))
		}
	}
	for _, pr := range doc.Prompts {
		if d := strings.TrimSpace(pr.Description); d != "" {
			p.Problems = append(p.Problems, d)
		}
	}
	if s := doc.Summary; s != nil {
		conv := func(list []solvable) []Change {
			var out []Change
			for _, v := range list {
				out = append(out, Change{Name: v.Name, Old: v.EditionOld, New: v.Edition, Repo: v.Repository})
			}
			return out
		}
		p.Upgrade, p.Install, p.Remove = conv(s.Upgrade), conv(s.Install), conv(s.Remove)
		p.Downgrade, p.Reinstall, p.ChangeArch = conv(s.Downgrade), conv(s.Reinstall), conv(s.ChangeArch)
		p.DownloadSize, p.NeedReboot = s.DownloadSize, s.NeedReboot
	}
	if p.Changes() == 0 && len(p.Problems) == 0 && doc.Summary == nil {
		// zypper said nothing useful: usually sudo didn't let it run
		return nil, fmt.Errorf("zypper gave no answer")
	}
	return p, nil
}

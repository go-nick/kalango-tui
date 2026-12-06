// Package update asks zypper what an update would do, and later runs it.
package update

import (
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Change is one package an update would touch.
type Change struct {
	Name string
	Old  string // installed version, if any
	New  string // version after the update
	Repo string
}

// Preview is zypper's answer to "what would zypper dup do?".
type Preview struct {
	Upgrade, Install, Remove, Downgrade, Reinstall, ChangeArch []Change
	DownloadSize                                               int64
	NeedReboot                                                 bool
	// Problems are zypper's own words when it can't work out an update, for
	// example when a new KWin conflicts with a package built for the old one
	Problems []string
}

// Changes is how many packages the update would touch.
func (p *Preview) Changes() int {
	return len(p.Upgrade) + len(p.Install) + len(p.Remove) + len(p.Downgrade) + len(p.Reinstall) + len(p.ChangeArch)
}

// DryRunCommand runs zypper dup --dry-run as root, writing zypper's XML answer to
// out. It runs in the user's terminal: sudo asks for the password there.
func DryRunCommand(out string) *exec.Cmd {
	script := `printf '\nkalango asks zypper what "zypper dup" would change. Nothing is installed.\n' &&
exec sudo -p 'Root password (zypper only answers as root): ' \
  zypper --non-interactive --xmlout dup --dry-run > "$1"`
	return exec.Command("sh", "-c", script, "sh", out)
}

// ReadPreview reads the XML written by DryRunCommand.
func ReadPreview(path string) (*Preview, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading zypper's answer: %w", err)
	}
	return parse(data)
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
		// zypper said nothing useful: usually the password was wrong or cancelled
		return nil, fmt.Errorf("zypper gave no answer; the password may have been cancelled")
	}
	return p, nil
}

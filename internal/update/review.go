package update

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/go-nick/kalango-tui/internal/inventory"
)

// Level is how much a person should care about a finding.
type Level string

const (
	Warn     Level = "warn"     // look at this before updating
	Info     Level = "info"     // good to know
	Expected Level = "expected" // normal for an update; nothing to do
)

// Finding is one thing worth knowing about an update, with the reason as far as
// facts on this machine support it. It's shared by kalango's screen and by agents,
// so both start from the same judgement.
type Finding struct {
	Package string `json:"package,omitempty"`
	Level   Level  `json:"level"`
	Risk    string `json:"risk"`
	Why     string `json:"why"`
	Suggest string `json:"suggest,omitempty"`
}

// Review judges a dry run. It states only what the inventory and the dry run show:
// openSUSE and zypper don't say why a package goes, so when the facts run out, it
// says so instead of guessing.
func Review(p *Preview, inv *inventory.Inventory) []Finding {
	pkgs := map[string]inventory.Package{}
	if inv != nil {
		for _, pkg := range inv.Packages {
			if pkg.Installed {
				pkgs[pkg.Name] = pkg
			}
		}
	}
	// Packages coming in, by name stem, to spot replacements: libjxl0_13 for libjxl0_12
	incoming := map[string]string{}
	for _, c := range append(append([]Change{}, p.Install...), p.Upgrade...) {
		incoming[stem(c.Name)] = c.Name
	}

	var out []Finding
	for _, prob := range p.Problems {
		out = append(out, Finding{Level: Warn, Risk: "zypper can't work out the update", Why: prob,
			Suggest: "often a new KWin or Qt that kalango hasn't rebuilt for yet: wait a few hours and run the dry run again"})
	}
	for _, c := range p.Remove {
		out = append(out, judgeRemoval(c, pkgs[c.Name], incoming))
	}
	for _, c := range p.Downgrade {
		out = append(out, Finding{Package: c.Name, Level: Warn, Risk: fmt.Sprintf("goes back to an older version, %s → %s", c.Old, c.New),
			Why: "zypper doesn't say why; usually the repositories only have the older version"})
	}
	for _, c := range p.Install {
		if c.Name == "kernel-default" {
			out = append(out, Finding{Package: c.Name, Level: Info, Risk: "new kernel " + c.New,
				Why: "kernels are installed next to the running one", Suggest: "restart after the update to use it"})
		}
	}
	return out
}

func judgeRemoval(c Change, pkg inventory.Package, incoming map[string]string) Finding {
	f := Finding{Package: c.Name, Level: Info, Risk: "removed"}
	known := pkg.Name != ""

	if known && pkg.Category == inventory.Core {
		f.Level, f.Risk = Warn, "removes one of kalango's own packages"
		f.Why = "kalango builds it for exact KWin or Qt versions; most likely Tumbleweed just changed one and kalango hasn't rebuilt it yet (a likely cause, not something zypper says)"
		f.Suggest = "wait a few hours and run the dry run again"
		return f
	}
	if by, ok := incoming[stem(c.Name)]; ok && by != c.Name {
		f.Level, f.Risk = Expected, "replaced by "+by
		f.Why = "a newer version of the same package comes in with this update"
		return f
	}
	if !known {
		f.Why = "zypper doesn't say why"
		return f
	}
	offered := !strings.HasPrefix(pkg.Repo, "none")
	openSUSE := strings.EqualFold(pkg.Vendor, "openSUSE")
	vendor := pkg.Vendor
	if i := strings.Index(vendor, " <"); i > 0 {
		vendor = vendor[:i]
	}

	// The person's own app: always worth a look
	if pkg.UserInstalled && (pkg.Category == inventory.Extras || pkg.Category == inventory.System) {
		f.Level, f.Risk = Warn, "removes an app you installed yourself"
		f.Suggest = "keep it: lock it (k in the report, or kalango_lock)"
		switch {
		case !offered && !openSUSE && vendor != "":
			f.Why = fmt.Sprintf("You installed it from a downloaded file (vendor %s), and no repository offers it. zypper doesn't say why the update removes it", vendor)
		case !offered && openSUSE:
			f.Why = "You installed it, and openSUSE no longer ships it: no repository offers it"
		default:
			f.Why = "You installed it. zypper doesn't say why the update removes it"
		}
		return f
	}

	// A dependency openSUSE dropped: zypper only removes it if nothing staying needs it
	if !offered && openSUSE {
		f.Level, f.Risk = Expected, "dropped by openSUSE"
		f.Why = "it came in as a dependency, openSUSE no longer ships it, and nothing that stays on the system needs it"
		return f
	}
	switch {
	case !offered && vendor != "":
		f.Why = fmt.Sprintf("it came in as a dependency, from vendor %s, and no repository offers it", vendor)
	case !offered:
		f.Why = "it came in as a dependency, and no repository offers it"
	default:
		f.Why = "it came in as a dependency. zypper doesn't say why the update removes it"
	}
	return f
}

// stem is a package name without its version-like parts, so libjxl0_12 and
// libjxl0_13 match, libjxl0_12-x86-64-v3 and libjxl0_13-x86-64-v3, and libpoppler165
// and libpoppler166.
func stem(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsDigit(r) || r == '_' || r == '.' || r == '-' {
			return -1
		}
		return r
	}, name)
}

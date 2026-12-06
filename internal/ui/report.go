package ui

import (
	"fmt"
	"strings"

	"github.com/go-nick/kalango-tui/internal/inventory"
	"github.com/go-nick/kalango-tui/internal/update"
)

// dryRunReport writes zypper's answer for a person: the size of the update, anything
// risky first, then every change grouped the way the sidebar is.
func dryRunReport(p *update.Preview, inv *inventory.Inventory, width int) string {
	category := map[string]inventory.Category{}
	if inv != nil {
		for _, pkg := range inv.Packages {
			if pkg.Installed {
				category[pkg.Name] = pkg.Category
			}
		}
	}
	var out []string
	add := func(lines ...string) { out = append(out, lines...) }
	add(titleStyle.Render("DUP --dry-run")+"  "+subtitleStyle.Render("what \"zypper dup\" would change. Nothing was installed."), "")

	// zypper couldn't work out an update
	if len(p.Problems) > 0 {
		add(errorStyle.Render("zypper can't work out the update as it stands:"))
		for _, prob := range p.Problems {
			add(valueStyle.Width(width).Render(prob))
		}
		add("", helpStyle.Width(width).Render("Often this means Tumbleweed just shipped a new KWin or Qt and kalango hasn't rebuilt its packages for it yet. Wait a few hours and run this again."), "")
	}

	// Size and restart
	summary := fmt.Sprintf("%s · %s to download", plural(p.Changes(), "package"), size(p.DownloadSize))
	if p.NeedReboot {
		summary += " · " + updateStyle.Render("restart needed afterwards")
	}
	if p.Changes() == 0 && len(p.Problems) == 0 {
		add(okStyle.Render("Everything is up to date: zypper has nothing to change."))
		return strings.Join(out, "\n")
	}
	add(valueStyle.Render(summary), "")

	// What to look at first: the same judgement agents get
	findings := update.Review(p, inv)
	var replaced, dropped int
	var notes []string
	for _, f := range findings {
		what := f.Risk
		if f.Package != "" {
			what = f.Package + " · " + f.Risk
		}
		switch f.Level {
		case update.Expected:
			if f.Risk == "dropped by openSUSE" {
				dropped++
			} else {
				replaced++
			}
			continue
		case update.Warn:
			notes = append(notes, errorStyle.Render("✗ "+what))
		default:
			notes = append(notes, updateStyle.Render("• "+what))
		}
		notes = append(notes, helpStyle.PaddingLeft(2).Width(width).Render(f.Why))
		if f.Suggest != "" {
			notes = append(notes, keyStyle.PaddingLeft(2).Width(width).Render("→ "+f.Suggest))
		}
	}
	if replaced > 0 {
		notes = append(notes, okStyle.Render(fmt.Sprintf("✓ %s replaced by newer versions", plural(replaced, "package")))+helpStyle.Render(" · expected, nothing to do"))
	}
	if dropped > 0 {
		notes = append(notes, okStyle.Render(fmt.Sprintf("✓ %d %s openSUSE dropped, that nothing else needs", dropped, map[bool]string{true: "dependency", false: "dependencies"}[dropped == 1]))+helpStyle.Render(" · expected, nothing to do"))
	}
	if len(notes) > 0 {
		add(titleStyle.Render("Watch out"))
		add(notes...)
		add("")
	}

	// Upgrades by where the package belongs
	groups := []struct {
		title string
		cats  []inventory.Category
	}{
		{"kalango", []inventory.Category{inventory.Core}},
		{"System", []inventory.Category{inventory.Base, inventory.Boot, inventory.System}},
		{"Your apps", []inventory.Category{inventory.Extras}},
	}
	for _, g := range groups {
		var lines []string
		for _, c := range p.Upgrade {
			cat, known := category[c.Name]
			if !known {
				cat = inventory.Base
			}
			for _, want := range g.cats {
				if cat == want {
					lines = append(lines, updateStyle.Render("↑ ")+nameStyle.Render(c.Name)+verStyle.Render(" "+c.Old+" → "+c.New))
				}
			}
		}
		if len(lines) > 0 {
			add(titleStyle.Render(fmt.Sprintf("%s · %s", g.title, plural(len(lines), "update"))))
			add(lines...)
			add("")
		}
	}
	section := func(title string, list []update.Change, mark string) {
		if len(list) == 0 {
			return
		}
		add(titleStyle.Render(fmt.Sprintf("%s · %d", title, len(list))))
		for _, c := range list {
			v := c.New
			if c.Old != "" {
				v = c.Old + " → " + c.New
			}
			add(helpStyle.Render(mark+" ") + nameStyle.Render(c.Name) + verStyle.Render(" "+v))
		}
		add("")
	}
	section("New packages", p.Install, "+")
	section("Removed", p.Remove, "✗")
	section("Downgraded", p.Downgrade, "↓")
	section("Reinstalled", p.Reinstall, "↻")
	section("Change architecture", p.ChangeArch, "↔")
	return strings.Join(out, "\n")
}

// size writes a byte count for people: 512 KB, 1.2 GB.
func size(b int64) string {
	const unit = 1024
	if b < unit*unit {
		return fmt.Sprintf("%d KB", b/unit)
	}
	units := []string{"MB", "GB", "TB"}
	v := float64(b) / unit / unit
	i := 0
	for v >= unit && i < len(units)-1 {
		v /= unit
		i++
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

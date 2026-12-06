// Package inventory lists the packages installed on the machine and sorts them into
// kalango's categories. Everything comes from zypper and rpm; nothing needs root.
package inventory

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Category is where a package sits in kalango's model.
type Category int

const (
	Core   Category = iota // built by kalango on OBS
	Base                   // brought by openSUSE: patterns and their contents, dependencies
	Boot                   // kernel, drivers, firmware, bootloader
	System                 // system tools the installer chose for this machine
	Extras                 // asked for by the user, in no pattern
)

var Categories = []Category{Core, Base, Boot, System, Extras}

// MarshalText writes a category by name in JSON: "Core", not 0.
func (c Category) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

// ParseCategory reads a category name, ignoring case.
func ParseCategory(name string) (Category, bool) {
	for _, c := range Categories {
		if strings.EqualFold(c.String(), name) {
			return c, true
		}
	}
	return 0, false
}

func (c Category) String() string {
	switch c {
	case Core:
		return "Core"
	case Base:
		return "Base"
	case Boot:
		return "Boot"
	case System:
		return "System"
	default:
		return "Extras"
	}
}

// Package is one installed rpm.
type Package struct {
	Name          string    `json:"name"`
	Version       string    `json:"version"`
	Arch          string    `json:"arch,omitempty"`
	Vendor        string    `json:"vendor,omitempty"`
	Group         string    `json:"group,omitempty"` // openSUSE's rpm group, e.g. System/Kernel
	Summary       string    `json:"summary,omitempty"`
	Repo          string    `json:"repo"`
	NewVersion    string    `json:"newVersion,omitempty"` // the version zypper would update to, if any
	Installed     bool      `json:"installed"`            // false for kalango packages this machine doesn't have
	InstallTime   time.Time `json:"installTime,omitzero"`
	Category      Category  `json:"category"`
	Reason        string    `json:"reason"`        // why it is in its category
	UserInstalled bool      `json:"userInstalled"` // requested explicitly, not pulled in as a dependency
	App           bool      `json:"app"`           // worth listing by default
	Locked        bool      `json:"locked"`        // zypper keeps it as it is: no updates, no removal
}

// Inventory is everything installed, sorted by name.
type Inventory struct {
	Packages []Package
}

// In returns the packages of one category; apps only unless all is set.
func (inv *Inventory) In(c Category, all bool) []Package {
	var out []Package
	for _, p := range inv.Packages {
		if p.Category == c && (all || p.App) {
			out = append(out, p)
		}
	}
	return out
}

// ErrLocked means another zypper, YaST or Discover holds the package manager lock.
var ErrLocked = errors.New("the package manager is busy: another zypper, YaST or Discover is running")

// kalango's OBS project; packages built there are Core.
const coreVendor = "home:go-nick"
const coreRepoName = "kalango"

// Load reads the installed packages and categorises them.
func Load(ctx context.Context) (*Inventory, error) {
	pkgs, err := rpmPackages(ctx)
	if err != nil {
		return nil, err
	}
	repos, offers, coreRepo, err := zypperRepos(ctx)
	if err != nil {
		return nil, err
	}
	auto, err := autoInstalled()
	if err != nil {
		return nil, err
	}
	inPattern, err := patternMembers(ctx, pkgs)
	if err != nil {
		return nil, err
	}
	updates, err := listUpdates(ctx)
	if err != nil {
		return nil, err
	}
	apps := desktopPackages(ctx)
	bootOwners := owners(ctx, bootDirs)

	for i := range pkgs {
		p := &pkgs[i]
		p.Repo = repos[p.Name+" "+p.Version]
		offer, hasOffer := offers[p.Name]
		p.NewVersion = updates[p.Name]
		if p.Repo == "" {
			if hasOffer {
				p.Repo = fmt.Sprintf("none for this version; %s has %s", offer.repo, offer.version)
			} else {
				p.Repo = "none: installed from a file, or dropped by openSUSE"
			}
		}
		p.UserInstalled = !auto[p.Name]
		switch {
		case strings.Contains(p.Vendor, coreVendor) || p.Repo == coreRepoName:
			p.Category, p.App = Core, true
			p.Reason = "Built by kalango on OBS"
		case p.Group == "System/Kernel" || p.Group == "System/Boot":
			p.Category, p.App = Boot, true
			p.Reason = "openSUSE files it under " + p.Group
		case bootOwners[p.Name] != "":
			p.Category, p.App = Boot, true
			p.Reason = "Owns files in " + bootOwners[p.Name]
		case installerPick(p.Name):
			p.Category, p.App = System, true
			p.Reason = "A system tool openSUSE sets up for this machine: storage, network, snapshots, firewall, time, drivers. They can't be told apart from other packages, so kalango keeps a list of them"
		case strings.HasPrefix(p.Name, "patterns-"):
			p.Category = Base
			p.Reason = "An openSUSE pattern: a set of packages chosen at install time"
		case inPattern[p.Name]:
			p.Category = Base
			p.Reason = "Part of an installed openSUSE pattern"
		case p.UserInstalled:
			p.Category, p.App = Extras, true
			p.Reason = "You asked for it, and no installed openSUSE pattern includes it"
		default:
			p.Category = Base
			p.Reason = "Pulled in as a dependency"
		}
		if apps[p.Name] {
			p.App = true
		}
	}
	// kalango ships these; list the ones this machine doesn't have
	installed := map[string]bool{}
	for _, p := range pkgs {
		installed[p.Name] = true
	}
	for name, o := range coreRepo {
		if !installed[name] {
			pkgs = append(pkgs, Package{
				Name: name, Version: o.version, Repo: coreRepoName, Category: Core, App: true,
				Reason: "kalango ships it, but it isn't installed on this machine",
			})
		}
	}
	sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].Name < pkgs[j].Name })
	return &Inventory{Packages: pkgs}, nil
}

func run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

func rpmPackages(ctx context.Context) ([]Package, error) {
	out, stderr, err := run(ctx, "rpm", "-qa", "--qf",
		"%{NAME}\t%{VERSION}-%{RELEASE}\t%{ARCH}\t%{VENDOR}\t%{INSTALLTIME}\t%{GROUP}\t%{SUMMARY}\n")
	if err != nil {
		return nil, fmt.Errorf("rpm -qa: %v: %s", err, stderr)
	}
	var pkgs []Package
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), "\t", 7)
		if len(f) < 7 || f[0] == "gpg-pubkey" {
			continue
		}
		secs, _ := strconv.ParseInt(f[4], 10, 64)
		pkgs = append(pkgs, Package{
			Name: f[0], Version: f[1], Arch: f[2], Vendor: f[3],
			InstallTime: time.Unix(secs, 0), Group: f[5], Summary: f[6], Installed: true,
		})
	}
	return pkgs, sc.Err()
}

// zypperRepos reads every package zypper knows, in one call. It returns the repository
// that provides each installed "name version"; per name, a repository offering another
// version (an update, or a version no repository has anymore); and what the kalango
// repository offers.
func zypperRepos(ctx context.Context) (map[string]string, map[string]offer, map[string]offer, error) {
	out, stderr, err := run(ctx, "zypper", "--no-refresh", "--xmlout", "--non-interactive",
		"search", "--details", "--type", "package")
	if bytes.Contains(out, []byte("System management is locked")) || bytes.Contains(stderr, []byte("System management is locked")) {
		return nil, nil, nil, ErrLocked
	}
	if err != nil && len(out) == 0 {
		return nil, nil, nil, fmt.Errorf("zypper search: %v: %s", err, stderr)
	}
	var doc struct {
		Solvables []struct {
			Name       string `xml:"name,attr"`
			Edition    string `xml:"edition,attr"`
			Repository string `xml:"repository,attr"`
			Status     string `xml:"status,attr"`
		} `xml:"search-result>solvable-list>solvable"`
	}
	if err := xml.Unmarshal(out, &doc); err != nil {
		return nil, nil, nil, fmt.Errorf("reading zypper's output: %v", err)
	}
	repos := map[string]string{}
	offers := map[string]offer{}
	kalango := map[string]offer{}
	for _, s := range doc.Solvables {
		if s.Repository == "(System Packages)" {
			continue
		}
		if s.Repository == coreRepoName && !helperPackage(s.Name) {
			kalango[s.Name] = offer{s.Repository, s.Edition}
		}
		switch s.Status {
		case "installed":
			key := s.Name + " " + s.Edition
			if _, seen := repos[key]; !seen {
				repos[key] = s.Repository
			}
		case "other-version":
			if _, seen := offers[s.Name]; !seen {
				offers[s.Name] = offer{s.Repository, s.Edition}
			}
		}
	}
	return repos, offers, kalango, nil
}

// autoInstalled is zypper's record of packages pulled in as dependencies.
func autoInstalled() (map[string]bool, error) {
	data, err := os.ReadFile("/var/lib/zypp/AutoInstalled")
	if err != nil {
		return nil, fmt.Errorf("reading zypper's dependency record: %v", err)
	}
	auto := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			auto[line] = true
		}
	}
	return auto, nil
}

// patternMembers lists the packages that installed openSUSE patterns require or recommend.
func patternMembers(ctx context.Context, pkgs []Package) (map[string]bool, error) {
	installed := map[string]bool{}
	var patterns []string
	for _, p := range pkgs {
		installed[p.Name] = true
		if strings.HasPrefix(p.Name, "patterns-") {
			patterns = append(patterns, p.Name)
		}
	}
	members := map[string]bool{}
	if len(patterns) == 0 {
		return members, nil
	}
	args := append([]string{"-q", "--requires", "--recommends"}, patterns...)
	out, _, err := run(ctx, "rpm", args...)
	if err != nil && len(out) == 0 {
		return nil, fmt.Errorf("reading openSUSE patterns: %v", err)
	}
	var unresolved []string
	for _, line := range strings.Split(string(out), "\n") {
		capName := firstField(line)
		if capName == "" || strings.HasPrefix(capName, "rpmlib(") || strings.HasPrefix(capName, "pattern(") || strings.HasPrefix(capName, "/") {
			continue
		}
		if installed[capName] {
			members[capName] = true
		} else {
			unresolved = append(unresolved, capName)
		}
	}
	// Capabilities that aren't package names: ask rpm who provides them
	if len(unresolved) > 0 {
		args := append([]string{"-q", "--qf", "%{NAME}\n", "--whatprovides"}, unresolved...)
		out, _, _ := run(ctx, "rpm", args...)
		for _, name := range strings.Split(string(out), "\n") {
			if installed[name] {
				members[name] = true
			}
		}
	}
	return members, nil
}

// desktopPackages are packages that ship a launcher entry: the ones users think of as apps.
func desktopPackages(ctx context.Context) map[string]bool {
	files, _ := filepath.Glob("/usr/share/applications/*.desktop")
	apps := map[string]bool{}
	if len(files) == 0 {
		return apps
	}
	args := append([]string{"-qf", "--qf", "%{NAME}\n"}, files...)
	out, _, _ := run(ctx, "rpm", args...)
	for _, name := range strings.Split(string(out), "\n") {
		if name != "" && !strings.Contains(name, " ") {
			apps[name] = true
		}
	}
	return apps
}

// RequiredBy lists the installed packages that need this one, directly.
func RequiredBy(ctx context.Context, name string) []string {
	provides, _, _ := run(ctx, "rpm", "-q", "--provides", name)
	caps := []string{name}
	for _, line := range strings.Split(string(provides), "\n") {
		if c := firstField(line); c != "" && c != name {
			caps = append(caps, c)
		}
		if len(caps) > 60 {
			break
		}
	}
	args := append([]string{"-q", "--qf", "%{NAME}\n", "--whatrequires"}, caps...)
	out, _, _ := run(ctx, "rpm", args...)
	seen := map[string]bool{}
	var names []string
	for _, n := range strings.Split(string(out), "\n") {
		if n == "" || n == name || strings.Contains(n, " ") || seen[n] {
			continue
		}
		seen[n] = true
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func firstField(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}

// installerPick reports system tools the openSUSE installer adds for the machine itself.
// Their rpm groups are too mixed to detect them, so this list stays by hand.
// zypper marks them as asked for, so without this they'd look like the user's own picks.
func installerPick(name string) bool {
	for _, prefix := range []string{"nvidia-", "sdbootutil", "dracut", "openSUSE-release"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	switch name {
	case "NetworkManager", "snapper", "btrfsprogs", "device-mapper", "cryptsetup", "e2fsprogs",
		"dosfstools", "nvme-cli", "chrony", "firewalld", "irqbalance", "numactl":
		return true
	}
	return false
}

type offer struct{ repo, version string }

// bootDirs hold the boot chain: kernel and its modules, firmware, bootloaders.
var bootDirs = []string{"/boot", "/usr/lib/modules", "/usr/lib/firmware", "/usr/share/efi", "/usr/lib/systemd/boot"}

// owners maps each package owning something directly inside dirs to the first such dir.
func owners(ctx context.Context, dirs []string) map[string]string {
	found := map[string]string{}
	for _, dir := range dirs {
		entries, _ := filepath.Glob(filepath.Join(dir, "*"))
		if len(entries) == 0 {
			continue
		}
		args := append([]string{"-qf", "--qf", "%{NAME}\n"}, entries...)
		out, _, _ := run(ctx, "rpm", args...)
		for _, name := range strings.Split(string(out), "\n") {
			// "filesystem" owns the directories themselves
			if name == "" || name == "filesystem" || strings.Contains(name, " ") {
				continue
			}
			if _, seen := found[name]; !seen {
				found[name] = dir
			}
		}
	}
	return found
}

// Updates counts the packages in the given categories a repository has a different
// version of, which is what an update would change.
func (inv *Inventory) Updates(cats ...Category) int {
	n := 0
	for _, p := range inv.Packages {
		for _, c := range cats {
			if p.Category == c && p.NewVersion != "" {
				n++
			}
		}
	}
	return n
}

// LastChanged is when a package in the given categories was last installed or updated.
func (inv *Inventory) LastChanged(cats ...Category) time.Time {
	var last time.Time
	for _, p := range inv.Packages {
		for _, c := range cats {
			if p.Category == c && p.InstallTime.After(last) {
				last = p.InstallTime
			}
		}
	}
	return last
}

// helperPackage reports the extra packages OBS builds next to an app: translations,
// installed only for the languages in use, and debugging symbols. They aren't apps
// kalango ships, so a missing one isn't listed as "not installed".
func helperPackage(name string) bool {
	for _, suffix := range []string{"-lang", "-debuginfo", "-debugsource"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// listUpdates asks zypper which packages it would update, and to what: newer
// versions only, that fit with the rest of the system and its locks. A repository
// can offer another version zypper won't install: an older one, or one from a
// series the installed packages don't go with. Needs no root.
func listUpdates(ctx context.Context) (map[string]string, error) {
	out, stderr, err := run(ctx, "zypper", "--no-refresh", "--xmlout", "--non-interactive", "list-updates", "--type", "package")
	if err != nil && len(out) == 0 {
		return nil, fmt.Errorf("zypper list-updates: %v: %s", err, stderr)
	}
	return parseUpdates(out)
}

func parseUpdates(data []byte) (map[string]string, error) {
	var doc struct {
		Updates []struct {
			Name    string `xml:"name,attr"`
			Edition string `xml:"edition,attr"`
		} `xml:"update-status>update-list>update"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("reading zypper's updates: %v", err)
	}
	updates := map[string]string{}
	for _, u := range doc.Updates {
		updates[u.Name] = u.Edition
	}
	return updates, nil
}

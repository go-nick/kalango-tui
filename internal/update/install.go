package update

import (
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
)

// Found is a package the repositories offer, from a search.
type Found struct {
	Name      string `json:"name"`
	Summary   string `json:"summary"`
	Installed bool   `json:"installed"`
}

// Offer is one version of a package, and where it comes from.
type Offer struct {
	Version   string `json:"version"`
	Repo      string `json:"repo"`
	Installed bool   `json:"installed"`
}

// maxFound keeps a vague search readable.
const maxFound = 50

// Packages reads every package the repositories offer, once: name, summary, and
// whether it's installed. About 50,000 on Tumbleweed, in under two seconds, so
// matching can happen as the person types. It needs no root.
func Packages(ctx context.Context) ([]Found, error) {
	out, err := zypperXML(ctx, "search", "-t", "package")
	if err != nil {
		return nil, err
	}
	var doc struct {
		Solvables []struct {
			Status  string `xml:"status,attr"`
			Name    string `xml:"name,attr"`
			Summary string `xml:"summary,attr"`
		} `xml:"search-result>solvable-list>solvable"`
	}
	if err := xml.Unmarshal(out, &doc); err != nil {
		return nil, fmt.Errorf("reading zypper's package list: %w", err)
	}
	all := make([]Found, 0, len(doc.Solvables))
	for _, s := range doc.Solvables {
		all = append(all, Found{s.Name, s.Summary, s.Status == "installed"})
	}
	return all, nil
}

// Search reads the package list and matches it; see Match.
func Search(ctx context.Context, term string) ([]Found, error) {
	all, err := Packages(ctx)
	if err != nil {
		return nil, err
	}
	return Match(all, term, maxFound), nil
}

// Match finds the packages a person most likely means, best first. Every word must
// match the name or the summary. In the name, best is the exact name, then names
// starting with the word, then containing it, then containing its letters in order
// (kron finds krohnkite); a word only in the summary counts least. Shorter names
// win ties: they're usually the main package, not a plugin or a library.
func Match(all []Found, term string, limit int) []Found {
	words := strings.Fields(strings.ToLower(term))
	if len(words) == 0 {
		return nil
	}
	type hit struct {
		f     Found
		score int
	}
	var hits []hit
	for _, f := range all {
		name, summary := strings.ToLower(f.Name), strings.ToLower(f.Summary)
		total := 0
		for _, w := range words {
			s := wordScore(w, name, summary)
			if s == 0 {
				total = 0
				break
			}
			total += s
		}
		if total > 0 {
			hits = append(hits, hit{f, total*100 - len(f.Name) - subPackage(name)})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	var out []Found
	seen := map[string]bool{}
	for _, h := range hits {
		if !seen[h.f.Name] { // the same package from two repositories: once
			seen[h.f.Name] = true
			out = append(out, h.f)
			if len(out) == limit {
				break
			}
		}
	}
	return out
}

func wordScore(w, name, summary string) int {
	switch {
	case name == w:
		return 50
	case strings.HasPrefix(name, w):
		return 40
	case strings.HasSuffix(name, w): // MozillaFirefox for firefox
		return 38
	case strings.Contains(name, w):
		return 30
	case len(w) >= 3 && inOrder(w, name):
		return 20
	case strings.Contains(summary, w):
		return 10
	}
	return 0
}

// subPackages are parts of another package: translations, headers, docs. They
// rarely are what a person searches for, so they go below the package itself.
var subPackages = []string{"-lang", "-devel", "-doc", "-docs", "-debuginfo", "-debugsource", "-32bit", "-branding-", "-translations", "-test", "-tests", "-examples", "-static"}

func subPackage(name string) int {
	for _, s := range subPackages {
		if strings.Contains(name, s) {
			return 1500
		}
	}
	return 0
}

// inOrder says whether every letter of w appears in s, in order, and close together:
// the match spans at most twice the word, so "kron" finds "krohnkite" but not any
// long name that happens to hold a k, an r, an o and an n.
func inOrder(w, s string) bool {
	for start := 0; start < len(s); start++ {
		if s[start] != w[0] {
			continue
		}
		i := 1
		for j := start + 1; j < len(s) && i < len(w) && j-start < 2*len(w); j++ {
			if s[j] == w[i] {
				i++
			}
		}
		if i == len(w) {
			return true
		}
	}
	return false
}

// Offers lists the versions of one package and their repositories.
func Offers(ctx context.Context, name string) ([]Offer, error) {
	out, err := zypperXML(ctx, "search", "-s", "-t", "package", "--match-exact", "--", name)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Solvables []struct {
			Status  string `xml:"status,attr"`
			Edition string `xml:"edition,attr"`
			Repo    string `xml:"repository,attr"`
		} `xml:"search-result>solvable-list>solvable"`
	}
	if err := xml.Unmarshal(out, &doc); err != nil {
		return nil, fmt.Errorf("reading zypper's search: %w", err)
	}
	var offers []Offer
	seen := map[string]bool{}
	for _, s := range doc.Solvables {
		// The same version in two repositories with the same name: once is enough
		if key := s.Edition + "|" + s.Repo; !seen[key] {
			seen[key] = true
			offers = append(offers, Offer{s.Edition, s.Repo, s.Status == "installed"})
		}
	}
	return offers, nil
}

func zypperXML(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "zypper", append([]string{"--no-refresh", "--non-interactive", "--xmlout"}, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	// zypper search exits 104 when nothing matches: that's an empty answer
	if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 104 {
		return out, nil
	}
	if err != nil && len(out) == 0 {
		return nil, fmt.Errorf("zypper: %w", err)
	}
	return out, nil
}

// Install installs a package and what it needs, as root, with the same care as
// the update: safe from interruption, logged, snapshots by snapper. zypper works
// out the dependencies; if it can't install without changing other packages, it
// stops and changes nothing.
//
// Several packages go in one transaction: all of them, or none.
func Install(password, logDir string, names ...string) (<-chan Event, string, error) {
	return runRoot(password, logDir, "install", explainInstall, append([]string{"install", "--auto-agree-with-licenses", "--"}, names...)...)
}

func explainInstall(code int) Result {
	switch code {
	case 4:
		return Result{Code: code, Note: "zypper couldn't install it without removing or changing other packages, so it changed nothing. What it said is below."}
	case 104:
		return Result{Code: code, Note: "No repository offers a package with that name anymore. Search again."}
	}
	return explain(code)
}

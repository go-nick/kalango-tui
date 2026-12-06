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

// Search asks zypper which packages have the word in their name, as "zypper
// search" does. It needs no root.
func Search(ctx context.Context, term string) ([]Found, error) {
	term = strings.TrimSpace(term)
	if term == "" {
		return nil, nil
	}
	out, err := zypperXML(ctx, "search", "-t", "package", "--", term)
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
		return nil, fmt.Errorf("reading zypper's search: %w", err)
	}
	var found []Found
	for _, s := range doc.Solvables {
		found = append(found, Found{s.Name, s.Summary, s.Status == "installed"})
	}
	// The exact name first, then names starting with the word, then the rest
	rank := func(f Found) int {
		switch {
		case f.Name == term:
			return 0
		case strings.HasPrefix(f.Name, term):
			return 1
		}
		return 2
	}
	sort.SliceStable(found, func(i, j int) bool { return rank(found[i]) < rank(found[j]) })
	if len(found) > maxFound {
		found = found[:maxFound]
	}
	return found, nil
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
func Install(password, logDir, name string) (<-chan Event, string, error) {
	return runRoot(password, logDir, "install", explainInstall, "install", "--auto-agree-with-licenses", "--", name)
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

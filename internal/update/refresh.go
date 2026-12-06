package update

import (
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// rawCache is where zypper keeps each repository's downloaded package lists.
const rawCache = "/var/cache/zypp/raw"

// ReposRefreshed says when zypper last downloaded the repositories' package lists:
// the newest of the enabled repositories, since a refresh fetches them all. Search
// and install use these lists, so a package published since is missing from them.
// It needs no root.
func ReposRefreshed(ctx context.Context) (time.Time, error) {
	out, err := zypperXML(ctx, "repos")
	if err != nil {
		return time.Time{}, err
	}
	var doc struct {
		Repos []struct {
			Alias   string `xml:"alias,attr"`
			Enabled string `xml:"enabled,attr"`
		} `xml:"repo-list>repo"`
	}
	if err := xml.Unmarshal(out, &doc); err != nil {
		return time.Time{}, fmt.Errorf("reading zypper's repositories: %w", err)
	}
	var newest time.Time
	for _, r := range doc.Repos {
		if r.Enabled != "1" {
			continue
		}
		if info, err := os.Stat(filepath.Join(rawCache, r.Alias)); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	if newest.IsZero() {
		return newest, fmt.Errorf("zypper hasn't downloaded any package lists yet")
	}
	return newest, nil
}

// RefreshRepos downloads the repositories' package lists again, as root. It
// installs nothing.
func RefreshRepos(ctx context.Context, password string) <-chan Event {
	return rootEvents(ctx, password, func(out []byte, stderr string, runErr error) Event {
		if runErr == nil {
			return Event{Done: true}
		}
		var problems []string
		if p, err := parse(out); err == nil {
			problems = p.Problems
		}
		if stderr != "" {
			problems = append(problems, stderr)
		}
		if len(problems) == 0 {
			problems = []string{runErr.Error()}
		}
		return Event{Done: true, Err: fmt.Errorf("%s", strings.Join(problems, "; "))}
	}, "refresh")
}

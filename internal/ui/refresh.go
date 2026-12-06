package ui

import (
	"context"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/go-nick/kalango-tui/internal/update"
)

// Search and install use zypper's downloaded package lists. A package published
// since the last refresh is missing from them, so the install screens say how old
// they are, and ctrl+r downloads them again.

// listsStale is when the package lists may be missing something worth having.
const listsStale = 24 * time.Hour

var refreshPrivileged = privileged{label: "Refresh repositories", explain: "Download the latest package lists from openSUSE's repositories and kalango's. Installs nothing.", refresh: true}

type reposAgeMsg struct {
	at  time.Time
	err error
}

type reposRefreshedMsg struct{ err error }

func loadReposAge() tea.Msg {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	at, err := update.ReposRefreshed(ctx)
	return reposAgeMsg{at, err}
}

// startRefreshRepos downloads the package lists again, following zypper's steps.
func (m *Model) startRefreshRepos(password string) tea.Cmd {
	m.password = nil
	ctx, cancel := context.WithCancel(context.Background())
	events := update.RefreshRepos(ctx, password)
	m.running = &running{label: "Refresh repositories", refresh: true, step: "Starting zypper", percent: -1, started: time.Now(), events: events, cancel: cancel}
	return tea.Batch(nextEvent(events), m.spinner.Tick)
}

// afterRefresh reads the new lists into whatever install screen is open.
func (m *Model) afterRefresh(err error) tea.Cmd {
	who := "you"
	if m.aiStarted {
		who = "AI"
	}
	if err != nil {
		m.record(who, "couldn't refresh the repositories: "+err.Error())
		m.notify("couldn't refresh the repositories: "+err.Error(), "tell the person")
		if m.finder != nil {
			m.finder.err = "Couldn't refresh: " + err.Error()
		}
		return nil
	}
	m.record(who, "refreshed the repositories")
	m.notify("the package lists were refreshed", "")
	m.packages = nil
	cmds := []tea.Cmd{loadReposAge}
	if b := m.batch; b != nil {
		cmds = append(cmds, m.askBatch(b.names))
		m.batch.refreshed = true // once is enough: what's still missing, isn't there
	} else if m.finder != nil {
		m.packagesLoading = true
		cmds = append(cmds, loadPackages, m.spinner.Tick)
	}
	return tea.Batch(cmds...)
}

// listsAge says how old the package lists are, in a line for the install screens.
func (m Model) listsAge(width int) string {
	if m.reposAt.IsZero() {
		return helpStyle.Render("ctrl+r to refresh the package lists")
	}
	line := "Package lists from " + ago(m.reposAt) + " · ctrl+r to refresh"
	if time.Since(m.reposAt) > listsStale {
		return updateStyle.Width(width).Render(line + ": newer packages may be missing")
	}
	return helpStyle.Width(width).Render(line)
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

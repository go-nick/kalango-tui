package ui

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/go-nick/kalango-tui/internal/update"
)

// The real update installs what the person reviewed with the dry run, nothing else.

// dryRunFresh is how long a dry run stays good to update from: the repositories
// may be refreshed meanwhile, by kalango or anything else.
const dryRunFresh = time.Hour

type dupDoneMsg struct {
	result *update.Result
	err    error // it couldn't start
	log    string
}

// updateBlocked says why the update can't run yet, or "".
func (m Model) updateBlocked() string {
	p := m.lastPreview
	switch {
	case m.running != nil:
		return "kalango is busy with another action."
	case p == nil:
		return "Run DUP --dry-run first: kalango only installs what you've reviewed."
	case len(p.Problems) > 0:
		return "zypper couldn't work out this update, so there's nothing to install. Run the dry run again later."
	case p.Changes() == 0:
		return "Nothing to update: the dry run found no changes."
	case m.locksChanged.After(m.lastPreviewAt):
		return "Locks changed since the dry run. Run it again, so you review what will really happen."
	case time.Since(m.lastPreviewAt) > dryRunFresh:
		return "The dry run is over an hour old. Run it again, so you review what will really happen."
	}
	return ""
}

// updateSummary is what the person agrees to: the dry run's numbers, its
// warnings, and what stays as it is.
func (m Model) updateSummary(width int) []string {
	p := m.lastPreview
	if p == nil {
		return []string{reasonStyle.Width(width).Render("No dry run yet: press l to run DUP --dry-run first.")}
	}
	facts := []string{plural(p.Changes(), "change")}
	if p.DownloadSize > 0 {
		facts = append(facts, size(p.DownloadSize)+" to download")
	}
	if p.NeedReboot {
		facts = append(facts, "restart afterwards")
	}
	lines := []string{
		labelStyle.Width(width).Render("From the dry run at " + m.lastPreviewAt.Format("15:04")),
		valueStyle.Width(width).Render(strings.Join(facts, " · ")),
	}
	for _, f := range update.Review(p, m.inv) {
		if f.Level == update.Warn {
			lines = append(lines, errorStyle.Width(width).Render("✗ "+f.Package+" · "+f.Risk))
		}
	}
	var kept []string
	for name := range m.locks {
		kept = append(kept, name)
	}
	sort.Strings(kept)
	if len(kept) > 0 {
		lines = append(lines, okStyle.Width(width).Render("🔒 kept as they are: "+strings.Join(kept, ", ")))
	}
	return lines
}

// updateLogDir keeps every update's zypper output: ~/.local/state/kalango/updates.
func updateLogDir() string {
	return filepath.Join(filepath.Dir(aiLogPath()), "updates")
}

// startDup starts the real update and follows its log.
func (m *Model) startDup(password string) tea.Cmd {
	m.plan, m.password, m.planNote = nil, nil, ""
	events, log, err := update.Dup(password, updateLogDir())
	if err != nil {
		return func() tea.Msg { return dupDoneMsg{err: err} }
	}
	m.dupPreview = m.lastPreview
	m.running = &running{label: "DUP", dup: true, log: log, step: "Starting zypper", percent: -1, started: time.Now(), events: events, cancel: func() {}}
	return tea.Batch(nextEvent(events), m.spinner.Tick)
}

// dupReport says how the update went, in plain words.
func dupReport(msg dupDoneMsg, p *update.Preview, width int) string {
	var lines []string
	add := func(l ...string) { lines = append(lines, l...) }
	r := msg.result
	switch {
	case msg.err != nil:
		add(errorStyle.Render("DUP couldn't start"), "", valueStyle.Width(width).Render(msg.err.Error()), "", helpStyle.Render("Nothing was changed."))
		return strings.Join(lines, "\n")
	case r.OK:
		add(okStyle.Render("✓ DUP: the update is installed"))
	default:
		add(errorStyle.Render("✗ DUP didn't finish"))
	}
	took := r.Took.Round(time.Second).String()
	if p != nil && r.OK {
		add(subtitleStyle.Width(width).Render(fmt.Sprintf("%s in %s.", plural(p.Changes(), "change"), took)))
	} else {
		add(subtitleStyle.Width(width).Render("After " + took + "."))
	}
	add("")
	if r.Note != "" {
		style := updateStyle
		if !r.OK {
			style = errorStyle
		}
		add(style.Width(width).Render(r.Note), "")
	}
	for _, n := range r.Notes {
		add(updateStyle.Width(width).Render("• "+n), "")
	}
	if r.OK && (r.Reboot || (p != nil && p.NeedReboot)) && !strings.Contains(r.Note, "Restart") {
		add(updateStyle.Width(width).Render("↻ Restart the computer to finish: the update brings a new kernel or core system parts."), "")
	}
	if len(r.Problems) > 0 {
		add(titleStyle.Render("zypper said"))
		for _, pr := range r.Problems {
			add(valueStyle.Width(width).Render("• " + pr))
		}
		add("")
	}
	add(labelStyle.Render("Going back"),
		valueStyle.Width(width).Render("snapper took a snapshot before and after the update. If something's broken, pick the one from before it in the boot menu, then make it permanent with \"sudo snapper rollback\". Your files in /home aren't part of it."),
		"",
		labelStyle.Render("zypper's log"),
		helpStyle.Width(width).Render(msg.log),
		"",
		helpStyle.Render("esc to close"))
	return strings.Join(lines, "\n")
}

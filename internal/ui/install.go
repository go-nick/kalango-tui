package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/go-nick/kalango-tui/internal/update"
)

// Installing a package: search the repositories, pick one, type the password. zypper
// works out what else it needs; if it can't install cleanly, it changes nothing.

type finder struct {
	input    textinput.Model
	results  []update.Found
	index    int
	busy     bool // asking zypper about the picked package
	err      string
	picked   *update.Found  // the package being looked at
	offers   []update.Offer // its versions and repositories
	autoPick string         // an agent asked for this package: open it when found
}

// packagesMsg brings the repositories' whole package list, read once.
type packagesMsg struct {
	all []update.Found
	err error
}

type offersMsg struct {
	name   string
	offers []update.Offer
	err    error
}

type installDoneMsg struct {
	name   string
	result *update.Result
	err    error
	log    string
}

// shownResults is how many matches the search keeps: more than fit on a screen.
const shownResults = 50

func newFinder(term string) *finder {
	in := textinput.New()
	in.Placeholder = "type a name or what it does, like kron or tiling"
	in.Prompt = "› "
	in.CharLimit = 100
	in.SetValue(term)
	in.CursorEnd()
	in.Focus()
	return &finder{input: in}
}

func loadPackages() tea.Msg {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	all, err := update.Packages(ctx)
	return packagesMsg{all, err}
}

func loadOffers(name string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		offers, err := update.Offers(ctx, name)
		return offersMsg{name, offers, err}
	}
}

// openFinder opens the search, with a word already typed if given. The package
// list is read once; from then on every key matches it at once.
func (m *Model) openFinder(term string) tea.Cmd {
	m.closeScreens()
	m.finder = newFinder(term)
	if m.packages == nil {
		if m.packagesLoading {
			return nil
		}
		m.packagesLoading = true
		return tea.Batch(loadPackages, m.spinner.Tick)
	}
	m.match()
	return nil
}

// match finds what the search box says, as the person types.
func (m *Model) match() {
	f := m.finder
	f.results, f.index = update.Match(m.packages, f.input.Value(), shownResults), 0
}

// pick opens a package's details, ready to install with enter.
func (m *Model) pick(f update.Found) tea.Cmd {
	m.finder.picked, m.finder.offers, m.finder.busy, m.finder.err = &f, nil, true, ""
	return tea.Batch(loadOffers(f.Name), m.spinner.Tick)
}

func (m Model) finderKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	f := m.finder
	// A package's details: enter installs it
	if f.picked != nil {
		switch msg.String() {
		case "esc":
			f.picked, f.offers, f.err = nil, nil, ""
			m.aiStarted = false
		case "enter":
			if f.busy || f.picked.Installed || len(f.offers) == 0 {
				return m, nil
			}
			m.installConfirmed = true
			m.aiStarted = false
			m.record("you", "asked to install "+f.picked.Name)
			return m, m.startPrivileged(installPrivileged(f.picked.Name))
		}
		return m, nil
	}
	// The search box keeps the keys; arrows move through the results
	switch msg.String() {
	case "esc":
		m.finder = nil
	case "up", "ctrl+p":
		if f.index > 0 {
			f.index--
		}
	case "down", "ctrl+n":
		if f.index < len(f.results)-1 {
			f.index++
		}
	case "enter":
		if len(f.results) > 0 {
			m.record("you", "looked at "+f.results[f.index].Name)
			return m, m.pick(f.results[f.index])
		}
	default:
		var cmd tea.Cmd
		before := f.input.Value()
		f.input, cmd = f.input.Update(msg)
		if f.input.Value() != before && m.packages != nil {
			m.match()
		}
		return m, cmd
	}
	return m, nil
}

func (m Model) finderView(width, height int) string {
	f := m.finder
	if f.picked != nil {
		return m.pickedView(width)
	}
	lines := []string{
		titleStyle.Render("Install"),
		subtitleStyle.Width(width).Render("Search openSUSE's repositories and kalango's. zypper adds what the package needs."),
		"",
		f.input.View(),
		"",
	}
	term := strings.TrimSpace(f.input.Value())
	switch {
	case m.packagesLoading:
		lines = append(lines, keyStyle.Render(m.spinner.View())+helpStyle.Render(" reading the package list…"))
	case f.err != "":
		lines = append(lines, errorStyle.Width(width).Render(f.err))
	case term == "":
		lines = append(lines, helpStyle.Render(fmt.Sprintf("%d packages to search.", len(m.packages))))
	case len(f.results) == 0:
		lines = append(lines, helpStyle.Render("Nothing matches "+term+"."))
	}
	// As many results as fit, keeping the selected one in view
	room := max(height-len(lines)-1, 3)
	first := max(0, min(f.index-room/2, len(f.results)-room))
	for i := first; i < len(f.results) && i < first+room; i++ {
		r := f.results[i]
		mark := "  "
		if r.Installed {
			mark = okStyle.Render("✓ ")
		}
		line := ansi.Truncate(mark+r.Name+helpStyle.Render("  "+r.Summary), width-2, "…")
		if i == f.index {
			lines = append(lines, barStyle.Render("▌")+selNameStyle.Render(line))
		} else {
			lines = append(lines, " "+nameStyle.Render(line))
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) pickedView(width int) string {
	f := m.finder
	p := f.picked
	lines := []string{
		titleStyle.Render(p.Name),
		subtitleStyle.Width(width).Render(p.Summary),
		"",
	}
	switch {
	case f.busy:
		lines = append(lines, keyStyle.Render(m.spinner.View())+helpStyle.Render(" asking zypper…"))
	case f.err != "":
		lines = append(lines, errorStyle.Width(width).Render(f.err))
	default:
		for _, o := range f.offers {
			mark := ""
			if o.Installed {
				mark = okStyle.Render("  ✓ installed")
			}
			lines = append(lines, labelStyle.Render(o.Version)+valueStyle.Render(o.Repo)+mark)
		}
		lines = append(lines, "")
		if p.Installed {
			lines = append(lines, okStyle.Render("Already installed."), "", helpStyle.Render("esc to go back"))
		} else {
			lines = append(lines, helpStyle.Width(width).Render("zypper installs the newest version, with anything it needs. snapper takes a snapshot before and after."), "")
			if m.aiStarted {
				lines = append(lines, updateStyle.Render("The AI asks to install this. ")+keyStyle.Render("enter")+valueStyle.Render(" to go ahead")+helpStyle.Render("    esc to say no"))
			} else {
				lines = append(lines, keyStyle.Render("enter")+valueStyle.Render(" to install")+helpStyle.Render("    esc to go back"))
			}
		}
	}
	return strings.Join(lines, "\n")
}

// startInstall installs the package, following zypper's log.
func (m *Model) startInstall(password, name string) tea.Cmd {
	m.finder, m.password = nil, nil
	events, log, err := update.Install(password, updateLogDir(), name)
	if err != nil {
		return func() tea.Msg { return installDoneMsg{name: name, err: err} }
	}
	m.running = &running{label: "Install " + name, install: name, log: log, step: "Starting zypper", percent: -1, started: time.Now(), events: events, cancel: func() {}}
	return tea.Batch(nextEvent(events), m.spinner.Tick)
}

// installReport says how it went: what came in besides the package.
func installReport(msg installDoneMsg, width int) string {
	var lines []string
	add := func(l ...string) { lines = append(lines, l...) }
	r := msg.result
	switch {
	case msg.err != nil:
		add(errorStyle.Render("Couldn't start installing "+msg.name), "", valueStyle.Width(width).Render(msg.err.Error()), "", helpStyle.Render("Nothing was changed. esc to close"))
		return strings.Join(lines, "\n")
	case r.OK:
		add(okStyle.Render("✓ " + msg.name + " is installed"))
	default:
		add(errorStyle.Render("✗ " + msg.name + " isn't installed"))
	}
	add(subtitleStyle.Render("After "+r.Took.Round(time.Second).String()+"."), "")
	if r.Note != "" {
		add(updateStyle.Width(width).Render(r.Note), "")
	}
	if c := r.Changes; c != nil && r.OK {
		var also []string
		for _, ch := range c.Install {
			if ch.Name != msg.name {
				also = append(also, ch.Name)
			}
		}
		if len(also) > 0 {
			add(titleStyle.Render("Also installed"), valueStyle.Width(width).Render(strings.Join(also, ", ")), helpStyle.Render("zypper added these because "+msg.name+" needs them."), "")
		}
		if len(c.Upgrade)+len(c.Remove) > 0 {
			add(updateStyle.Width(width).Render(fmt.Sprintf("zypper also updated %d and removed %d packages to make it fit.", len(c.Upgrade), len(c.Remove))), "")
		}
	}
	for _, n := range r.Notes {
		add(updateStyle.Width(width).Render("• "+n), "")
	}
	if len(r.Problems) > 0 {
		add(titleStyle.Render("zypper said"))
		for _, pr := range r.Problems {
			add(valueStyle.Width(width).Render("• " + pr))
		}
		add("")
	}
	if r.OK {
		add(helpStyle.Width(width).Render("It's listed under Your apps. To undo it, remove it, or boot the snapshot from before it."))
	}
	add("", titleStyle.Render("zypper's log"), helpStyle.Width(width).Render(msg.log), "", helpStyle.Render("esc to close"))
	return strings.Join(lines, "\n")
}

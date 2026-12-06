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
	names  []string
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
			return loadReposAge
		}
		m.packagesLoading = true
		return tea.Batch(loadPackages, loadReposAge, m.spinner.Tick)
	}
	m.match()
	return loadReposAge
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
			return m, m.startPrivileged(installPrivileged([]string{f.picked.Name}))
		}
		return m, nil
	}
	// The search box keeps the keys; arrows move through the results
	switch msg.String() {
	case "esc":
		m.finder = nil
	case "ctrl+r":
		m.record("you", "asked to refresh the repositories")
		return m, m.startPrivileged(refreshPrivileged)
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
		m.listsAge(width),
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
func (m *Model) startInstall(password string, names []string) tea.Cmd {
	m.finder, m.batch, m.password = nil, nil, nil
	events, log, err := update.Install(password, updateLogDir(), names...)
	if err != nil {
		return func() tea.Msg { return installDoneMsg{names: names, err: err} }
	}
	m.running = &running{label: "Install " + strings.Join(names, ", "), install: names, log: log, step: "Starting zypper", percent: -1, started: time.Now(), events: events, cancel: func() {}}
	return tea.Batch(nextEvent(events), m.spinner.Tick)
}

// installReport says how it went: what came in besides the packages asked for.
func installReport(msg installDoneMsg, width int) string {
	var lines []string
	add := func(l ...string) { lines = append(lines, l...) }
	what := strings.Join(msg.names, ", ")
	verb := "is"
	if len(msg.names) > 1 {
		verb = "are"
	}
	r := msg.result
	switch {
	case msg.err != nil:
		add(errorStyle.Render("Couldn't start installing "+what), "", valueStyle.Width(width).Render(msg.err.Error()), "", helpStyle.Render("Nothing was changed. esc to close"))
		return strings.Join(lines, "\n")
	case r.OK:
		add(okStyle.Width(width).Render("✓ " + what + " " + verb + " installed"))
	default:
		add(errorStyle.Width(width).Render("✗ " + what + " " + map[bool]string{true: "aren't", false: "isn't"}[len(msg.names) > 1] + " installed"))
	}
	add(subtitleStyle.Render("After "+r.Took.Round(time.Second).String()+"."), "")
	if r.Note != "" {
		add(updateStyle.Width(width).Render(r.Note), "")
	}
	if c := r.Changes; c != nil && r.OK {
		asked := map[string]bool{}
		for _, n := range msg.names {
			asked[n] = true
		}
		var also []string
		for _, ch := range c.Install {
			if !asked[ch.Name] {
				also = append(also, ch.Name)
			}
		}
		if len(also) > 0 {
			add(titleStyle.Render("Also installed"), valueStyle.Width(width).Render(strings.Join(also, ", ")), helpStyle.Width(width).Render("zypper added these because "+what+" need"+map[bool]string{true: "", false: "s"}[len(msg.names) > 1]+" them."), "")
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
		add(helpStyle.Width(width).Render("Apps among them are listed under Your apps. To undo it, remove them, or boot the snapshot from before it."))
	}
	add("", titleStyle.Render("zypper's log"), helpStyle.Width(width).Render(msg.log), "", helpStyle.Render("esc to close"))
	return strings.Join(lines, "\n")
}

// batch is a list of packages an agent asks to install, waiting for the person's
// one enter: they go in together, in one zypper transaction.
type batch struct {
	names     []string // what the agent asked for
	install   []update.Found
	already   []string // installed before: skipped
	missing   []string // no repository has them: skipped
	ready     bool     // checked against the package list
	refreshed bool     // the package lists were refreshed for it
}

// askBatch opens the list an agent asked for; it's checked once the package list is here.
//
// An agent usually asks for something just published, newer than the package lists,
// or newer than what they say about it: kalango refreshes them first, so it installs
// what's really there now. The person types the password only if sudo asks.
func (m *Model) askBatch(names []string, refreshed bool) tea.Cmd {
	m.closeScreens()
	m.batch = &batch{names: names, refreshed: refreshed}
	if !refreshed {
		m.record("AI", "asked to refresh the repositories first")
		return tea.Batch(m.startPrivileged(refreshPrivileged), loadReposAge)
	}
	if m.packages != nil {
		return tea.Batch(m.checkBatch(), loadReposAge)
	}
	if m.packagesLoading {
		return loadReposAge
	}
	m.packagesLoading = true
	return tea.Batch(loadPackages, loadReposAge, m.spinner.Tick)
}

// checkBatch sorts the asked-for packages: to install, already installed, unknown.
// With nothing left to install, it says so and closes, so no one waits on it.
func (m *Model) checkBatch() tea.Cmd {
	b := m.batch
	byName := map[string]update.Found{}
	for _, p := range m.packages {
		if _, seen := byName[p.Name]; !seen || p.Installed {
			byName[p.Name] = p
		}
	}
	for _, n := range b.names {
		p, ok := byName[n]
		switch {
		case !ok:
			b.missing = append(b.missing, n)
		case p.Installed:
			b.already = append(b.already, n)
		default:
			b.install = append(b.install, p)
		}
	}
	b.ready = true
	// Unknown packages may only be newer than the package lists, however recent:
	// the list stays open, so the person can refresh and look again, or say no
	// Still missing with fresh lists: the list stays open, naming them; the person
	// can refresh again or say no
	if len(b.missing) > 0 {
		return nil
	}
	if len(b.install) == 0 {
		what := "nothing to install"
		if len(b.already) > 0 {
			what += ": already installed: " + strings.Join(b.already, ", ")
		}
		if len(b.missing) > 0 {
			what += "; no repository has: " + strings.Join(b.missing, ", ")
		}
		m.batch, m.aiStarted = nil, false
		m.record("AI", what)
		m.notify(what, "tell the person")
	}
	return nil
}

func (m Model) batchKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	b := m.batch
	switch msg.String() {
	case "ctrl+r":
		m.record("you", "asked to refresh the repositories")
		return m, m.startPrivileged(refreshPrivileged)
	case "esc":
		m.batch, m.aiStarted = nil, false
		m.record("you", "said no to installing "+strings.Join(b.names, ", "))
		m.notify("the person said no to installing "+strings.Join(b.names, ", "), "")
	case "enter":
		if !b.ready || len(b.install) == 0 {
			return m, nil
		}
		var names []string
		for _, p := range b.install {
			names = append(names, p.Name)
		}
		m.installConfirmed = true
		m.record("you", "agreed to install "+strings.Join(names, ", "))
		return m, m.startPrivileged(installPrivileged(names))
	}
	return m, nil
}

func (m Model) batchView(width int) string {
	b := m.batch
	title := "Install"
	if b.ready && len(b.install) > 1 {
		title = fmt.Sprintf("Install %d packages", len(b.install))
	}
	lines := []string{titleStyle.Render(title), subtitleStyle.Width(width).Render("The AI asks to install these, in one go. zypper adds what they need; snapper takes a snapshot before and after."), ""}
	if !b.ready {
		return strings.Join(append(lines, keyStyle.Render(m.spinner.View())+helpStyle.Render(" reading the package list…")), "\n")
	}
	for _, p := range b.install {
		lines = append(lines, ansi.Truncate(nameStyle.Render("• "+p.Name)+helpStyle.Render("  "+p.Summary), width, "…"))
	}
	if len(b.already) > 0 {
		lines = append(lines, "", okStyle.Width(width).Render("✓ already installed, skipped: "+strings.Join(b.already, ", ")))
	}
	if len(b.missing) > 0 {
		lines = append(lines, "", errorStyle.Width(width).Render("✗ not in the package lists, skipped: "+strings.Join(b.missing, ", ")),
			m.listsAge(width))
	}
	if len(b.install) == 0 {
		lines = append(lines, "", keyStyle.Render("ctrl+r")+valueStyle.Render(" to refresh and look again")+helpStyle.Render("    esc to say no"))
		return strings.Join(lines, "\n")
	}
	all := "it"
	if len(b.install) > 1 {
		all = fmt.Sprintf("all %d", len(b.install))
	}
	lines = append(lines, "", keyStyle.Render("enter")+valueStyle.Render(" to install "+all)+helpStyle.Render("    esc to say no"))
	return strings.Join(lines, "\n")
}

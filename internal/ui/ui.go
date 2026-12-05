// Package ui is kalango's terminal interface.
package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/go-nick/kalango-tui/internal/inventory"
)

// item adapts a package to the list.
type item struct{ p inventory.Package }

func (i item) FilterValue() string { return i.p.Name }

// delegate draws one line per package: a bar and the name in neon when selected.
type delegate struct{}

func (delegate) Height() int                         { return 1 }
func (delegate) Spacing() int                        { return 0 }
func (delegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }
func (delegate) Render(w io.Writer, m list.Model, index int, li list.Item) {
	p := li.(item).p
	width := m.Width() - 2
	ver := verStyle.Render(" " + p.Version)
	name := p.Name
	if lipgloss.Width(name)+lipgloss.Width(ver) > width {
		ver = ""
	}
	if index == m.Index() {
		fmt.Fprint(w, barStyle.Render("▌ ")+selNameStyle.Render(name)+ver)
		return
	}
	fmt.Fprint(w, "  "+nameStyle.Render(name)+ver)
}

type loadedMsg struct {
	inv *inventory.Inventory
	err error
}

type requiredByMsg struct {
	name  string
	names []string
}

// Model is the whole app.
type Model struct {
	inv        *inventory.Inventory
	err        error
	spinner    spinner.Model
	lists      []list.Model
	tab        int
	all        bool
	width      int
	height     int
	requiredBy map[string][]string
	started    time.Time
	water      water
	refreshing bool      // reloading on request, with the old list still shown
	loadedAt   time.Time // when the inventory was last read
	status     string    // a problem with the last refresh
}

// New returns the app, which starts by loading the inventory.
func New() Model {
	s := spinner.New()
	s.Spinner = spinner.MiniDot
	s.Style = lipgloss.NewStyle().Foreground(neon)
	return Model{spinner: s, requiredBy: map[string][]string{}, started: time.Now(), water: newWater(0, 0)}
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, load, waterTick())
}

func load() tea.Msg {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	inv, err := inventory.Load(ctx)
	return loadedMsg{inv, err}
}

func fetchRequiredBy(name string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return requiredByMsg{name, inventory.RequiredBy(ctx, name)}
	}
}

var keys = struct {
	next, prev, all, refresh, waves, quit key.Binding
}{
	next:    key.NewBinding(key.WithKeys("tab", "right", "l")),
	prev:    key.NewBinding(key.WithKeys("shift+tab", "left", "h")),
	all:     key.NewBinding(key.WithKeys("a")),
	refresh: key.NewBinding(key.WithKeys("r")),
	waves:   key.NewBinding(key.WithKeys("w")),
	quit:    key.NewBinding(key.WithKeys("q", "ctrl+c")),
}

func (m *Model) buildLists() {
	m.lists = nil
	for _, c := range inventory.Categories {
		var items []list.Item
		for _, p := range m.inv.In(c, m.all) {
			items = append(items, item{p})
		}
		l := list.New(items, delegate{}, 0, 0)
		l.SetShowTitle(false)
		l.SetShowHelp(false)
		l.SetShowStatusBar(false)
		l.SetShowPagination(false)
		l.SetFilteringEnabled(true)
		l.DisableQuitKeybindings()
		l.FilterInput.PromptStyle = lipgloss.NewStyle().Foreground(neon)
		l.FilterInput.Cursor.Style = lipgloss.NewStyle().Foreground(neon)
		l.Styles.NoItems = helpStyle.Padding(0, 2)
		l.Styles.TitleBar = lipgloss.NewStyle()
		l.SetShowFilter(false) // shown only while filtering, so no blank line above the list
		m.lists = append(m.lists, l)
	}
	m.resize()
}

// reselect moves the current list back to a package after a refresh, if it's still there.
func (m *Model) reselect(name string) {
	if name == "" || len(m.lists) == 0 {
		return
	}
	for i, it := range m.lists[m.tab].Items() {
		if it.(item).p.Name == name {
			m.lists[m.tab].Select(i)
			return
		}
	}
}

func (m *Model) resize() {
	_, listW, h := m.layout()
	for i := range m.lists {
		m.lists[i].SetSize(listW-2, h-2)
	}
}

// layout returns the detail width, the list width and the pane height.
func (m Model) layout() (int, int, int) {
	listW := m.width * 2 / 5
	if listW < 28 {
		listW = 28
	}
	detailW := m.width - listW - 5 // outer padding and the gap between panes
	h := m.height - 7              // header, tabs, footer
	if h < 5 {
		h = 5
	}
	return detailW, listW, h
}

func (m Model) selected() (inventory.Package, bool) {
	if len(m.lists) == 0 {
		return inventory.Package{}, false
	}
	it, ok := m.lists[m.tab].SelectedItem().(item)
	return it.p, ok
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.water.resize(msg.Width, msg.Height)
		m.resize()
		return m, nil

	case loadedMsg:
		m.refreshing = false
		if msg.err != nil && m.inv != nil {
			// Keep showing the old list; say why it couldn't be refreshed
			m.status = msg.err.Error()
			return m, nil
		}
		previous, _ := m.selected()
		m.inv, m.err, m.status = msg.inv, msg.err, ""
		if m.err == nil {
			m.loadedAt = time.Now()
			m.requiredBy = map[string][]string{}
			m.buildLists()
			m.reselect(previous.Name)
			return m, m.requiredByCmd()
		}
		return m, nil

	case waterTickMsg:
		m.water.step(m.busy())
		return m, waterTick()

	case requiredByMsg:
		m.requiredBy[msg.name] = msg.names
		return m, nil

	case spinner.TickMsg:
		if (m.inv == nil && m.err == nil) || m.refreshing {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
		return m, nil

	case tea.KeyMsg:
		if m.inv == nil {
			if key.Matches(msg, keys.quit) {
				return m, tea.Quit
			}
			return m, nil
		}
		filtering := m.lists[m.tab].FilterState() == list.Filtering
		if !filtering {
			switch {
			case key.Matches(msg, keys.quit):
				return m, tea.Quit
			case key.Matches(msg, keys.next):
				m.tab = (m.tab + 1) % len(m.lists)
				return m, m.requiredByCmd()
			case key.Matches(msg, keys.prev):
				m.tab = (m.tab + len(m.lists) - 1) % len(m.lists)
				return m, m.requiredByCmd()
			case key.Matches(msg, keys.refresh):
				if !m.refreshing {
					m.refreshing, m.status = true, ""
					return m, tea.Batch(load, m.spinner.Tick)
				}
				return m, nil
			case key.Matches(msg, keys.waves):
				m.water.toggle()
				return m, nil
			case key.Matches(msg, keys.all):
				m.all = !m.all
				m.buildLists()
				return m, m.requiredByCmd()
			}
		}
	}

	if len(m.lists) == 0 {
		return m, nil
	}
	var cmd tea.Cmd
	m.lists[m.tab], cmd = m.lists[m.tab].Update(msg)
	m.lists[m.tab].SetShowFilter(m.lists[m.tab].FilterState() != list.Unfiltered)
	return m, tea.Batch(cmd, m.requiredByCmd())
}

func (m Model) requiredByCmd() tea.Cmd {
	p, ok := m.selected()
	if !ok {
		return nil
	}
	if _, done := m.requiredBy[p.Name]; done {
		return nil
	}
	return fetchRequiredBy(p.Name)
}

const wordmark = "k a l a n g o"

// busy is true while kalango is waiting on zypper or rpm.
func (m Model) busy() bool {
	if (m.inv == nil && m.err == nil) || m.refreshing {
		return true
	}
	if p, ok := m.selected(); ok {
		_, done := m.requiredBy[p.Name]
		return !done
	}
	return false
}

func (m Model) header() string {
	title := gradient(wordmark)
	sub := subtitleStyle.Render("what's on this machine")
	return lipgloss.NewStyle().Padding(1, 2, 0, 2).Render(title + "   " + sub)
}

func (m Model) tabs() string {
	var parts []string
	for i, c := range inventory.Categories {
		n := len(m.inv.In(c, m.all))
		label := fmt.Sprintf("%s %s", c, countStyle.Render(fmt.Sprint(n)))
		if i == m.tab {
			label = fmt.Sprintf("%s %d", c, n)
			parts = append(parts, activeTabStyle.Render(label))
			continue
		}
		parts = append(parts, tabStyle.Render(label))
	}
	mode := helpStyle.Render("  apps")
	if m.all {
		mode = reasonStyle.Render("  every package")
	}
	switch {
	case m.refreshing:
		mode += helpStyle.Render("  ·  ") + keyStyle.Render(m.spinner.View()+" refreshing…")
	case m.status != "":
		mode += helpStyle.Render("  ·  ") + errorStyle.Render("refresh failed: "+m.status)
	case !m.loadedAt.IsZero():
		mode += helpStyle.Render("  ·  read at " + m.loadedAt.Format("15:04:05"))
	}
	return lipgloss.NewStyle().Padding(0, 2).Render(lipgloss.JoinHorizontal(lipgloss.Bottom, append(parts, mode)...))
}

func (m Model) detail(width, height int) string {
	p, ok := m.selected()
	if !ok {
		return paneStyle.Width(width - 2).Height(height - 2).Render(helpStyle.Render("Nothing here"))
	}
	row := func(label, value string) string {
		return labelStyle.Render(label) + valueStyle.Width(width-18).Render(value)
	}
	lines := []string{
		titleStyle.Render(p.Name),
		subtitleStyle.Width(width - 6).Render(p.Summary),
		"",
		row("Version", p.Version+" ("+p.Arch+")"),
		row("Repository", p.Repo),
		row("Vendor", p.Vendor),
		row("Installed", p.InstallTime.Format("2006-01-02 15:04")),
		"",
		labelStyle.Render("Why here"),
		reasonStyle.Width(width - 6).Render(p.Reason),
		"",
		labelStyle.Render("Needed by"),
	}
	if names, done := m.requiredBy[p.Name]; !done {
		lines = append(lines, helpStyle.Render(m.spinner.View()+" asking rpm…"))
	} else if len(names) == 0 {
		lines = append(lines, helpStyle.Render("nothing installed depends on it"))
	} else {
		lines = append(lines, valueStyle.Width(width-6).Render(strings.Join(names, ", ")))
	}
	body := lipgloss.NewStyle().MaxHeight(height - 2).Render(strings.Join(lines, "\n"))
	return paneStyle.Width(width - 2).Height(height - 2).Render(body)
}

func (m Model) footer() string {
	k := func(keys, what string) string { return keyStyle.Render(keys) + " " + helpStyle.Render(what) }
	return lipgloss.NewStyle().Padding(0, 2).Render(strings.Join([]string{
		k("tab/←→", "category"), k("↑↓", "move"), k("/", "filter"), k("a", "apps / every package"), k("r", "refresh"), k("w", "waves: "+m.water.mode.String()), k("q", "quit"),
	}, helpStyle.Render("  ·  ")))
}

// View draws the interface over the water.
func (m Model) View() string {
	if m.width == 0 {
		return ""
	}
	return m.water.under(m.screen())
}

func (m Model) screen() string {
	if m.width == 0 {
		return ""
	}
	page := lipgloss.NewStyle().Width(m.width).Height(m.height).Background(black)
	switch {
	case m.err != nil:
		msg := m.err.Error()
		if errors.Is(m.err, inventory.ErrLocked) {
			msg += "\n\nClose it and start kalango again."
		}
		return page.Render(m.header() + "\n\n" + lipgloss.NewStyle().Padding(0, 2).Render(errorStyle.Render("Can't read what's installed")+"\n\n"+valueStyle.Render(msg)))
	case m.inv == nil:
		wait := fmt.Sprintf("%s asking zypper and rpm what's installed… %s", m.spinner.View(), helpStyle.Render(time.Since(m.started).Truncate(time.Second).String()))
		return page.Render(m.header() + "\n\n" + lipgloss.NewStyle().Padding(0, 2).Render(wait))
	}
	detailW, listW, h := m.layout()
	listPane := focusedPaneStyle.Width(listW - 2).Height(h - 2).Render(m.lists[m.tab].View())
	body := lipgloss.JoinHorizontal(lipgloss.Top, listPane, " ", m.detail(detailW, h))
	return page.Render(lipgloss.JoinVertical(lipgloss.Left,
		m.header(), "", m.tabs(), lipgloss.NewStyle().Padding(0, 2).Render(body), m.footer()))
}

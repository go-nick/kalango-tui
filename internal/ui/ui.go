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
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/go-nick/kalango-tui/internal/control"
	"github.com/go-nick/kalango-tui/internal/inventory"
	"github.com/go-nick/kalango-tui/internal/update"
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
	width := m.Width() - 4
	mark := statusMark(p)
	ver := verStyle.Render(" " + p.Version)
	switch {
	case !p.Installed:
		ver = verStyle.Render(" not installed")
	case p.NewVersion != "":
		ver = updateStyle.Render(" " + p.Version + " → " + p.NewVersion)
	}
	name := p.Name
	if lipgloss.Width(name)+lipgloss.Width(ver) > width {
		ver = ""
	}
	nameS, bar := nameStyle, "  "
	if index == m.Index() {
		nameS, bar = selNameStyle, barStyle.Render("▌ ")
	}
	if !p.Installed {
		nameS = verStyle
	}
	fmt.Fprint(w, bar+mark+" "+nameS.Render(name)+ver)
}

// statusMark is the symbol before a package: ↑ when an update is waiting; for
// kalango's own packages also ✓ up to date and ○ not installed.
func statusMark(p inventory.Package) string {
	switch {
	case !p.Installed:
		return verStyle.Render("○")
	case p.NewVersion != "":
		return updateStyle.Render("↑")
	case p.Category == inventory.Core:
		return okStyle.Render("✓")
	}
	return " "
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
	inv       *inventory.Inventory
	err       error
	spinner   spinner.Model
	lists     []list.Model     // one per category, indexed by inventory.Category
	section   int              // which section of the sidebar is open
	sub       int              // which category within System
	plan      *action          // a button's "what will happen" page, when open
	report    *viewport.Model  // a finished action's report, scrollable, when open
	reportErr string           // why an action couldn't finish
	password  *textinput.Model // asking for the root password, when open
	passErr   string           // why the last password didn't work
	running   *running         // a live action in progress

	// AI agents, through the control socket
	ai               aiMode     // what agents may do; the person sets it with m
	control          string     // the socket's state, for the header
	activities       []activity // what happened lately, by the person or the AI
	banner           string     // the AI's latest action, shown for a few seconds
	bannerUntil      time.Time
	aiStarted        bool            // the open action was started by the AI
	lastPreview      *update.Preview // the latest dry run, for agents
	lastPreviewAt    time.Time
	reportText       string          // the open report, as drawn
	chat             chat            // talking with the AI agent
	pending          *privileged     // a root action waiting for sudo
	picker           *lockPicker     // keeping or releasing packages, from the report
	locks            map[string]bool // packages zypper keeps as they are
	lockNote         string          // the outcome of the last lock change
	locksChanged     time.Time       // when kalango last changed a lock
	planNote         string          // why the plan on screen can't run yet
	dupPreview       *update.Preview // the dry run the running update installs
	dupConfirmed     bool            // the person pressed enter on the update's summary
	finder           *finder         // searching for a package to install
	installConfirmed bool            // the person pressed enter on the package to install
	packages         []update.Found  // every package the repositories offer, read once for the search
	packagesLoading  bool
	batch            *batch    // packages an agent asks to install, waiting for the person
	reposAt          time.Time // when zypper last downloaded the package lists
	consent          bool      // an agent opened kalango and the person hasn't answered yet
	all              bool
	width            int
	height           int
	requiredBy       map[string][]string
	started          time.Time
	water            water
	refreshing       bool      // reloading on request, with the old list still shown
	loadedAt         time.Time // when the inventory was last read
	status           string    // a problem with the last refresh
}

// New returns the app, which starts by loading the inventory.
// New returns the app, which starts by loading the inventory. control says whether
// the control socket is up, for the header: empty when it is, else why not.
func New(control string) Model {
	s := spinner.New()
	s.Spinner = spinner.MiniDot
	s.Style = lipgloss.NewStyle().Foreground(neon)
	return Model{spinner: s, requiredBy: map[string][]string{}, started: time.Now(), water: newWater(0, 0), control: control, chat: chat{input: newChatInput()}}
}

// WithAIRequest starts kalango by asking the person whether the AI that opened it
// may drive, watch, or nothing. Agents open kalango this way (kalango --ask-ai).
func (m Model) WithAIRequest() Model {
	m.consent = true
	return m
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, load, waterTick(), loadLocks)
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

// The sidebar: an overview, then what kalango covers, by who brought it.
type section struct {
	name  string
	about string
	cats  []inventory.Category // lists shown in this section
	acts  []action
}

var sections = []section{
	{name: "Overview", acts: []action{checkRelease, checkHealth, preview, updateAll, install, remove, goBack}},
	{name: "kalango", about: "What kalango builds and ships. kalango tests these together before each release.",
		cats: []inventory.Category{inventory.Core}, acts: []action{checkRelease, checkHealth}},
	{name: "System", about: "What openSUSE installed: the desktop, the boot chain and the system tools.",
		cats: []inventory.Category{inventory.Base, inventory.Boot, inventory.System}, acts: []action{preview, updateAll}},
	{name: "Your apps", about: "What you installed on top. kalango doesn't test these, and never blocks them.",
		cats: []inventory.Category{inventory.Extras}, acts: []action{install, remove}},
	{name: "History", about: "Every update kalango ran, with the snapshots to go back to.",
		acts: []action{goBack}},
}

var keys = struct {
	next, prev, left, right, all, refresh, waves, back, quit key.Binding
}{
	next:    key.NewBinding(key.WithKeys("tab")),
	prev:    key.NewBinding(key.WithKeys("shift+tab")),
	left:    key.NewBinding(key.WithKeys("left")),
	right:   key.NewBinding(key.WithKeys("right")),
	all:     key.NewBinding(key.WithKeys("a")),
	refresh: key.NewBinding(key.WithKeys("ctrl+r")),
	waves:   key.NewBinding(key.WithKeys("w")),
	back:    key.NewBinding(key.WithKeys("esc", "enter")),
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
		l.Styles.NoItems = helpStyle
		l.Styles.TitleBar = lipgloss.NewStyle()
		l.SetShowFilter(false) // shown only while filtering, so no blank line above the list
		m.lists = append(m.lists, l)
	}
	m.resize()
}

// current is the category whose list is on screen, if the section has one.
func (m Model) current() (inventory.Category, bool) {
	cats := sections[m.section].cats
	if len(cats) == 0 || len(m.lists) == 0 {
		return 0, false
	}
	return cats[m.sub%len(cats)], true
}

func (m *Model) currentList() *list.Model {
	c, ok := m.current()
	if !ok {
		return nil
	}
	return &m.lists[c]
}

// reselect moves the current list back to a package after a refresh, if it's still there.
func (m *Model) reselect(name string) {
	l := m.currentList()
	if name == "" || l == nil {
		return
	}
	for i, it := range l.Items() {
		if it.(item).p.Name == name {
			l.Select(i)
			return
		}
	}
}

// Layout sizes
const (
	sidebarW   = 23
	sidebarTop = 4 // header (2 lines), AI strip, top border
)

// body returns the inner width and height of the main pane.
func (m Model) body() (int, int) {
	w := m.width - sidebarW - 3 - 4 // gap, outer padding, border and padding
	h := m.height - 6               // header, AI strip, footer, border
	if m.chat.visible {
		h -= chatHeight
	}
	return max(w, 20), max(h, 5)
}

// listArea returns the list width, the detail width and their height.
func (m Model) listArea() (int, int, int) {
	w, h := m.body()
	listW := max(w*2/5, 24)
	top := 3 // about, buttons, blank
	if len(sections[m.section].cats) > 1 {
		top += 2 // sub-tabs and a blank line
	}
	return listW, w - listW - 3, max(h-top, 3)
}

func (m *Model) resize() {
	listW, _, h := m.listArea()
	for i := range m.lists {
		m.lists[i].SetSize(listW, h)
	}
}

func (m Model) selected() (inventory.Package, bool) {
	c, ok := m.current()
	if !ok {
		return inventory.Package{}, false
	}
	it, ok := m.lists[c].SelectedItem().(item)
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
			m.applyLocks()
			m.reselect(previous.Name)
			return m, tea.Batch(m.requiredByCmd(), loadLocks)
		}
		return m, nil

	case locksMsg:
		if msg.err == nil {
			m.locks = msg.locked
			m.applyLocks()
		}
		return m, nil

	case lockDoneMsg:
		who := "you"
		if m.aiStarted {
			who = "AI"
		}
		m.aiStarted = false
		switch {
		case msg.err != nil:
			m.lockNote = "couldn't change the lock: " + msg.err.Error()
			m.notify("changing the lock on "+msg.name+" failed: "+msg.err.Error(), "tell the person what went wrong")
		case msg.unlock:
			m.locksChanged = time.Now()
			m.lockNote = "released " + msg.name + ": updates may touch it again"
			m.record(who, "released "+msg.name)
			m.notify("released "+msg.name+": updates may touch it again", "")
		default:
			m.locksChanged = time.Now()
			m.lockNote = "🔒 kept " + msg.name + ": zypper won't update or remove it. Press l to run the dry run again without that"
			m.record(who, "locked "+msg.name)
			m.notify("locked "+msg.name+": zypper won't update or remove it", "suggest running the dry run again to see the update without that")
		}
		return m, loadLocks

	case sudoCheckedMsg:
		if !msg.needsPassword {
			cmd := m.runPending("")
			return m, cmd
		}
		in := textinput.New()
		in.EchoMode = textinput.EchoPassword
		in.EchoCharacter = '•'
		in.Prompt = "› "
		in.PromptStyle = keyStyle
		in.Cursor.Style = lipgloss.NewStyle().Foreground(neon)
		in.Width = 30
		in.Focus()
		m.password, m.passErr = &in, ""
		return m, textinput.Blink

	case passwordCheckedMsg:
		if msg.err != nil {
			if errors.Is(msg.err, update.ErrWrongPassword) {
				m.passErr = "That's not the root password. Try again."
			} else {
				m.passErr = msg.err.Error()
			}
			if m.password != nil {
				m.password.SetValue("")
				m.password.Focus()
			}
			return m, nil
		}
		cmd := m.runPending(msg.password)
		return m, cmd

	case dryRunEventMsg:
		if m.running == nil {
			return m, nil
		}
		if !msg.event.Done {
			m.running.step, m.running.percent = msg.event.Step, msg.event.Percent
			return m, nextEvent(m.running.events)
		}
		m.running.cancel()
		r := m.running
		m.running = nil
		if r.dup {
			return m.Update(dupDoneMsg{result: msg.event.Result, err: msg.event.Err, log: r.log})
		}
		if r.refresh {
			return m, m.afterRefresh(msg.event.Err)
		}
		if len(r.install) > 0 {
			return m.Update(installDoneMsg{names: r.install, result: msg.event.Result, err: msg.event.Err, log: r.log})
		}
		return m.Update(dryRunMsg{preview: msg.event.Preview, err: msg.event.Err})

	case packagesMsg:
		m.packagesLoading = false
		if msg.err == nil {
			m.packages = msg.all
		}
		if m.batch != nil && !m.batch.ready {
			if msg.err != nil {
				m.batch, m.aiStarted = nil, false
				m.notify("couldn't read the package list: "+msg.err.Error(), "tell the person")
				return m, nil
			}
			if cmd := m.checkBatch(); cmd != nil {
				return m, cmd
			}
		}
		if f := m.finder; f != nil {
			if msg.err != nil {
				f.err = "Couldn't read the package list: " + msg.err.Error()
				return m, nil
			}
			m.match()
			// An agent asked for this package: open it, for the person's enter
			for _, r := range f.results {
				if f.autoPick != "" && r.Name == f.autoPick {
					f.autoPick = ""
					return m, m.pick(r)
				}
			}
		}
		return m, nil

	case reposAgeMsg:
		if msg.err == nil {
			m.reposAt = msg.at
		}
		return m, nil

	case offersMsg:
		if f := m.finder; f != nil && f.picked != nil && f.picked.Name == msg.name {
			f.busy, f.offers = false, msg.offers
			if msg.err != nil {
				f.err = msg.err.Error()
			}
		}
		return m, nil

	case installDoneMsg:
		who := "you"
		if m.aiStarted {
			who = "AI"
		}
		m.aiStarted = false
		width, height := m.body()
		vp := viewport.New(width, height)
		m.reportText = installReport(msg, width)
		vp.SetContent(m.reportText)
		m.report = &vp
		var what string
		switch {
		case msg.err != nil:
			what = "couldn't start installing " + strings.Join(msg.names, ", ") + ": " + msg.err.Error()
		case msg.result.OK:
			what = "installed " + strings.Join(msg.names, ", ")
		default:
			what = "didn't install " + strings.Join(msg.names, ", ") + ": " + msg.result.Note
		}
		m.record(who, what)
		m.notify(what, "tell the person how it went, in plain words")
		m.packages = nil // what's installed changed
		m.refreshing = true
		return m, tea.Batch(load, loadLocks, m.spinner.Tick)

	case dupDoneMsg:
		who := "you"
		if m.aiStarted {
			who = "AI"
		}
		m.aiStarted = false
		width, height := m.body()
		vp := viewport.New(width, height)
		m.reportText = dupReport(msg, m.dupPreview, width)
		vp.SetContent(m.reportText)
		m.report = &vp
		m.lastPreview, m.dupPreview = nil, nil // installed, or changed: the next update needs a new dry run
		var what string
		switch {
		case msg.err != nil:
			what = "DUP couldn't start: " + msg.err.Error()
		case msg.result.OK:
			what = "finished DUP in " + msg.result.Took.Round(time.Second).String()
			if msg.result.Reboot {
				what += "; restart the computer to finish"
			}
		default:
			what = "DUP didn't finish: " + msg.result.Note
		}
		m.record(who, what)
		m.notify(what, "read kalango_state's report with the person; if it needs a restart, say so")
		m.refreshing = true
		return m, tea.Batch(load, loadLocks, m.spinner.Tick)

	case dryRunMsg:
		m.plan = nil
		who := "you"
		if m.aiStarted {
			who = "AI"
		}
		m.aiStarted = false
		width, height := m.body()
		vp := viewport.New(width, height)
		if msg.err != nil {
			m.reportErr = msg.err.Error()
			m.reportText = errorStyle.Render("DUP --dry-run didn't finish") + "\n\n" + valueStyle.Width(width).Render(m.reportErr) + "\n\n" + helpStyle.Render("esc to go back")
			m.record(who, "DUP --dry-run didn't finish: "+m.reportErr)
			m.notify("DUP --dry-run didn't finish: "+m.reportErr, "tell the person what went wrong, in plain words")
		} else {
			m.reportText = dryRunReport(msg.preview, m.inv, width)
			m.lastPreview, m.lastPreviewAt = msg.preview, time.Now()
			m.record(who, fmt.Sprintf("finished DUP --dry-run: %s", plural(msg.preview.Changes(), "change")))
			warns := 0
			for _, f := range update.Review(msg.preview, m.inv) {
				if f.Level == update.Warn {
					warns++
				}
			}
			m.notify(fmt.Sprintf("DUP --dry-run finished: %s, %s to look at", plural(msg.preview.Changes(), "change"), plural(warns, "warning")),
				"read kalango_report and go through its watchOut with the person, warnings first")
		}
		vp.SetContent(m.reportText)
		m.report = &vp
		return m, nil

	case ControlMsg:
		// Listening waits for the person; it's answered later, from submit
		if msg.Req.Method == "listen" {
			if err := m.chatAllowed(); err != "" {
				msg.Reply <- control.Response{ID: msg.Req.ID, Error: err}
				return m, nil
			}
			m.listen(msg)
			if m.chatPending() {
				return m, m.spinner.Tick
			}
			return m, nil
		}
		mm, cmd, resp := m.handleControl(msg.Req)
		msg.Reply <- resp
		return mm, cmd

	case waterTickMsg:
		m.water.step(m.busy(), m.ai == aiDrive)
		return m, waterTick()

	case requiredByMsg:
		m.requiredBy[msg.name] = msg.names
		return m, nil

	case spinner.TickMsg:
		if (m.inv == nil && m.err == nil) || m.refreshing || m.running != nil || (m.password != nil && m.passErr == "checking…") || m.chatPending() || (m.finder != nil && m.finder.busy) || m.packagesLoading {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
		return m, nil

	case tea.MouseMsg:
		if m.inv == nil || m.consent || msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
			return m, nil
		}
		// Click a section in the sidebar: rows start below the header, the AI
		// strip and the border
		if m.plan == nil && msg.X <= sidebarW+1 {
			if row := msg.Y - sidebarTop; row >= 0 && row < len(sections) {
				m.openSection(row)
				m.record("you", "opened "+sections[m.section].name)
				return m, m.requiredByCmd()
			}
		}
		// Click the chat drawer to type in it
		if m.chat.visible && !m.chat.focused && m.password == nil && msg.X > sidebarW+1 {
			_, h := m.body()
			if msg.Y >= sidebarTop-1+h+2 {
				return m, m.toggleChat()
			}
		}
		return m, nil

	case tea.KeyMsg:
		// An agent opened kalango: the person decides first
		if m.consent {
			switch msg.String() {
			case "d":
				m.ai, m.consent = aiDrive, false
				m.record("you", "let the AI drive")
			case "w":
				m.ai, m.consent = aiWatch, false
				m.record("you", "let the AI watch")
			case "n", "esc":
				m.ai, m.consent = aiOff, false
				m.record("you", "kept AI access off")
			case "ctrl+c":
				return m, tea.Quit
			}
			return m, nil
		}
		if m.inv == nil {
			if key.Matches(msg, keys.quit) {
				return m, tea.Quit
			}
			return m, nil
		}
		// Typing in the chat
		if m.chat.focused && m.password == nil {
			if msg.String() == "ctrl+c" {
				return m, tea.Quit
			}
			return m.chatKey(msg)
		}
		// t reaches the chat from anywhere: a report, a plan, a running action.
		// Only typing a password or a filter keeps the letter for itself.
		if msg.String() == "t" && m.password == nil && (m.finder == nil || m.finder.picked != nil) {
			if l := m.currentList(); l == nil || l.FilterState() != list.Filtering || m.report != nil || m.plan != nil {
				return m, m.toggleChat()
			}
		}
		// A button's plan is open: only going back or quitting
		// Typing the root password
		if m.password != nil {
			switch msg.String() {
			case "esc":
				m.password, m.passErr, m.pending, m.dupConfirmed, m.installConfirmed = nil, "", nil, false, false
				return m, nil
			case "enter":
				if m.password.Value() == "" {
					return m, nil
				}
				m.passErr = "checking…"
				m.password.Blur()
				return m, tea.Batch(checkPassword(m.password.Value()), m.spinner.Tick)
			}
			var cmd tea.Cmd
			*m.password, cmd = m.password.Update(msg)
			return m, cmd
		}
		// zypper is working: the dry run can be cancelled, a real update can't
		if m.running != nil {
			if msg.String() == "esc" && !m.running.dup {
				m.running.cancel()
			}
			return m, nil
		}
		// Packages an agent asks to install: one enter for all
		if m.batch != nil {
			if msg.String() == "ctrl+c" {
				return m, tea.Quit
			}
			return m.batchKey(msg)
		}
		// Searching for a package to install
		if m.finder != nil {
			if msg.String() == "ctrl+c" {
				return m, tea.Quit
			}
			return m.finderKey(msg)
		}
		// Keeping or releasing packages, from the report
		if m.picker != nil {
			return m.pickerKey(msg)
		}
		// A report is open: scroll it, keep or release packages, run it again, close it
		if m.report != nil {
			switch {
			case msg.String() == "k":
				m.picker = m.newPicker()
				return m, nil
			case msg.String() == "l":
				m.report, m.reportErr, m.lockNote = nil, "", ""
				m.record("you", "ran DUP --dry-run again")
				cmd := m.run(preview)
				return m, cmd
			case msg.String() == "u" && m.lastPreview != nil:
				m.report, m.reportErr, m.lockNote, m.planNote = nil, "", "", ""
				a := updateAll
				m.plan = &a
				return m, nil
			case msg.String() == "esc":
				m.report, m.reportErr, m.lockNote = nil, "", ""
			case key.Matches(msg, keys.quit):
				return m, tea.Quit
			default:
				var cmd tea.Cmd
				*m.report, cmd = m.report.Update(msg)
				return m, cmd
			}
			return m, nil
		}
		if m.plan != nil {
			switch {
			case msg.String() == "l" && m.plan.key == updateAll.key:
				m.plan, m.planNote = nil, ""
				m.record("you", "started DUP --dry-run")
				cmd := m.run(preview)
				return m, cmd
			case msg.String() == "enter" && m.plan.live:
				if m.plan.key == updateAll.key {
					if why := m.updateBlocked(); why != "" {
						m.planNote = why
						return m, nil
					}
				}
				m.aiStarted = false
				m.record("you", "started "+m.plan.label)
				if m.plan.key == updateAll.key {
					m.dupConfirmed = true
				}
				m.notify("the person started "+m.plan.label, "wait for it to finish; you'll get an event")
				cmd := m.run(*m.plan)
				return m, cmd
			case key.Matches(msg, keys.back):
				m.plan, m.planNote, m.aiStarted = nil, "", false
			case key.Matches(msg, keys.quit):
				return m, tea.Quit
			}
			return m, nil
		}
		l := m.currentList()
		if l == nil || l.FilterState() != list.Filtering {
			switch {
			case key.Matches(msg, keys.quit):
				return m, tea.Quit
			case len(msg.String()) == 1 && msg.String() >= "1" && msg.String() <= fmt.Sprint(len(sections)):
				m.openSection(int(msg.String()[0] - '1'))
				m.record("you", "opened "+sections[m.section].name)
				return m, m.requiredByCmd()
			case key.Matches(msg, keys.next):
				m.openSection((m.section + 1) % len(sections))
				m.record("you", "opened "+sections[m.section].name)
				return m, m.requiredByCmd()
			case key.Matches(msg, keys.prev):
				m.openSection((m.section + len(sections) - 1) % len(sections))
				m.record("you", "opened "+sections[m.section].name)
				return m, m.requiredByCmd()
			case msg.String() == "m":
				m.ai = (m.ai + 1) % 3
				m.record("you", "set AI access to "+m.ai.String())
				return m, nil
			case key.Matches(msg, keys.right) && len(sections[m.section].cats) > 1:
				m.sub = (m.sub + 1) % len(sections[m.section].cats)
				return m, m.requiredByCmd()
			case key.Matches(msg, keys.left) && len(sections[m.section].cats) > 1:
				n := len(sections[m.section].cats)
				m.sub = (m.sub + n - 1) % n
				return m, m.requiredByCmd()
			case key.Matches(msg, keys.refresh):
				if !m.refreshing {
					m.refreshing, m.status = true, ""
					m.record("you", "refreshed the lists")
					return m, tea.Batch(load, m.spinner.Tick)
				}
				return m, nil
			case key.Matches(msg, keys.waves):
				m.water.toggle()
				return m, nil
			case key.Matches(msg, keys.all) && l != nil:
				m.all = !m.all
				m.buildLists()
				return m, m.requiredByCmd()
			}
			// A button of this section
			for _, a := range sections[m.section].acts {
				if msg.String() == a.key && a.key == install.key {
					m.record("you", "opened Install")
					return m, m.openFinder("")
				}
				if msg.String() == a.key {
					a := a
					m.plan = &a
					m.record("you", "opened "+a.label)
					return m, nil
				}
			}
		}
		if l == nil {
			return m, nil
		}
	}

	l := m.currentList()
	if l == nil {
		return m, nil
	}
	var cmd tea.Cmd
	*l, cmd = l.Update(msg)
	l.SetShowFilter(l.FilterState() != list.Unfiltered)
	return m, tea.Batch(cmd, m.requiredByCmd())
}

// openSection switches the main pane to section i.
func (m *Model) openSection(i int) {
	m.section, m.sub = i, 0
	m.resize()
}

func (m Model) requiredByCmd() tea.Cmd {
	p, ok := m.selected()
	if !ok {
		return nil
	}
	if _, done := m.requiredBy[p.Name]; done || !p.Installed {
		return nil
	}
	return fetchRequiredBy(p.Name)
}

const wordmark = "k a l a n g o"

// busy is true while kalango is waiting on zypper or rpm.
func (m Model) busy() bool {
	if (m.inv == nil && m.err == nil) || m.refreshing || m.running != nil || !m.chat.thinkingSince.IsZero() {
		return true
	}
	if p, ok := m.selected(); ok && p.Installed {
		_, done := m.requiredBy[p.Name]
		return !done
	}
	return false
}

func (m Model) header() string {
	title := gradient(wordmark)
	sub := subtitleStyle.Render("what's on this machine")
	state := ""
	switch {
	case m.refreshing:
		state = keyStyle.Render(m.spinner.View() + " refreshing…")
	case m.status != "":
		state = errorStyle.Render("refresh failed: " + m.status)
	case !m.loadedAt.IsZero():
		state = helpStyle.Render("read at " + m.loadedAt.Format("15:04:05"))
	}
	return lipgloss.NewStyle().Padding(1, 2, 0, 2).Render(title + "   " + sub + "      " + state)
}

// aiStrip is the full-width line under the header that says what the AI may do,
// and for a few seconds what it just did. Driving is gold and hard to miss;
// watching is quiet; off shows nothing.
func (m Model) aiStrip() string {
	line := lipgloss.NewStyle().Width(m.width).Padding(0, 2)
	recent := time.Now().Before(m.bannerUntil)
	switch {
	case m.control != "":
		return line.Render(helpStyle.Render("AI: " + m.control))
	case m.ai == aiDrive && recent:
		return line.Background(solar).Foreground(black).Bold(true).Render("◆ AI: " + m.banner)
	case m.ai == aiDrive:
		return line.Background(solar).Foreground(black).Bold(true).Render("◆ AI is driving · press m to take back control")
	case m.ai == aiWatch && recent:
		return line.Render(updateStyle.Render("◇ AI: " + m.banner))
	case m.ai == aiWatch:
		return line.Render(helpStyle.Render("◇ AI is watching · press m to change"))
	}
	return ""
}

// paneBorder is the panes' border colour: gold while the AI drives.
func (m Model) paneBorder(focused bool) lipgloss.TerminalColor {
	switch {
	case m.ai == aiDrive:
		return solar
	case focused:
		return neon
	}
	return sunk
}

// historyView lists what the AI did, from its log, until kalango runs updates.
func (m Model) historyView(width int) string {
	lines := []string{helpStyle.Width(width).Render("No updates yet. After kalango's first update, it shows here with the snapshots taken before and after it."), ""}
	log := readAILog(15)
	if len(log) == 0 {
		return strings.Join(append(lines, helpStyle.Render("Nothing done by an AI yet.")), "\n")
	}
	lines = append(lines, titleStyle.Render("What the AI did"))
	for i := len(log) - 1; i >= 0; i-- {
		lines = append(lines, helpStyle.Render(log[i].Time.Format("2006-01-02 15:04  "))+valueStyle.Render(log[i].What))
	}
	return strings.Join(lines, "\n")
}

func (m Model) sidebar(height int) string {
	var rows []string
	for i, s := range sections {
		count := ""
		switch s.name {
		case "kalango":
			installed, all := m.coreCounts()
			count = fmt.Sprintf("%d/%d", installed, all)
		case "Your apps":
			count = fmt.Sprint(len(m.inv.In(s.cats[0], false)))
		case "System":
			count = "↑" + fmt.Sprint(m.inv.Updates(inventory.Base, inventory.Boot, inventory.System))
		}
		num := keyStyle.Render(fmt.Sprint(i+1)) + " "
		name := lipgloss.NewStyle().Width(sidebarW - 14).Render(s.name)
		if i == m.section {
			rows = append(rows, barStyle.Render("▌ ")+num+selNameStyle.Render(name)+countStyle.Render(fmt.Sprintf("%6s", count)))
			continue
		}
		rows = append(rows, "  "+num+nameStyle.Render(name)+countStyle.Render(fmt.Sprintf("%6s", count)))
	}
	return paneStyle.BorderForeground(m.paneBorder(false)).Width(sidebarW - 2).Height(height).Render(strings.Join(rows, "\n"))
}

// button draws a key cap and a label: [u] Update…
func button(a action) string {
	return keyStyle.Render("["+a.key+"]") + " " + valueStyle.Render(a.label)
}

func (m Model) overview(width int) string {
	ago := func(t time.Time) string {
		if t.IsZero() {
			return "never"
		}
		days := int(time.Since(t).Hours() / 24)
		switch days {
		case 0:
			return t.Format("2006-01-02") + " (today)"
		case 1:
			return t.Format("2006-01-02") + " (yesterday)"
		}
		return fmt.Sprintf("%s (%d days ago)", t.Format("2006-01-02"), days)
	}
	sys := []inventory.Category{inventory.Base, inventory.Boot, inventory.System}
	type card struct {
		title, state string
		acts         []action
	}
	cards := []card{
		{"kalango", m.coreState(),
			[]action{checkRelease, checkHealth}},
		{"System", fmt.Sprintf("%s waiting · last changed %s", plural(m.inv.Updates(sys...), "update"), ago(m.inv.LastChanged(sys...))),
			[]action{preview, updateAll}},
		{"Your apps", fmt.Sprintf("%d installed by you · %s waiting", len(m.inv.In(inventory.Extras, false)), plural(m.inv.Updates(inventory.Extras), "update")),
			[]action{install, remove}},
		{"History", "no updates through kalango yet",
			[]action{goBack}},
	}
	indent := lipgloss.NewStyle().PaddingLeft(13)
	var out []string
	for _, c := range cards {
		out = append(out, titleStyle.Width(13).Render(c.title)+valueStyle.Render(c.state))
		for _, a := range c.acts {
			out = append(out, indent.Render(button(a)))
			out = append(out, indent.Render("    "+helpStyle.Width(width-17).Render(a.explain)))
		}
		out = append(out, "")
	}
	return strings.Join(out, "\n")
}

// planView is a button's page: what will happen, how to undo it, and for now that
// it isn't available yet.
func (m Model) planView(a action, width int) string {
	var steps []string
	for i, s := range a.steps {
		steps = append(steps, lipgloss.JoinHorizontal(lipgloss.Top, keyStyle.Width(3).Render(fmt.Sprintf("%d.", i+1)), valueStyle.Width(width-3).Render(s)))
	}
	var summary []string
	if a.key == updateAll.key {
		summary = append(m.updateSummary(width), "")
	}
	lines := append([]string{titleStyle.Render(a.label), subtitleStyle.Width(width).Render(a.explain), ""}, summary...)
	lines = append(lines,
		labelStyle.Width(width).Render("What will happen"),
		strings.Join(steps, "\n"),
		"",
		labelStyle.Width(width).Render("How to undo it"),
		valueStyle.Width(width).Render(a.undo),
		"",
		m.planFooter(a, width),
	)
	return strings.Join(lines, "\n")
}

func (m Model) subTabs() string {
	var parts []string
	for i, c := range sections[m.section].cats {
		label := fmt.Sprintf("%s %d", c, len(m.inv.In(c, m.all)))
		if i == m.sub%len(sections[m.section].cats) {
			parts = append(parts, activeTabStyle.UnsetBorderStyle().Render(label))
			continue
		}
		parts = append(parts, tabStyle.UnsetBorderStyle().Render(label))
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, parts...)
}

func (m Model) detail(width int) string {
	p, ok := m.selected()
	if !ok {
		return helpStyle.Render("Nothing here")
	}
	row := func(label, value string) string {
		return labelStyle.Render(label) + valueStyle.Width(max(width-12, 10)).Render(value)
	}
	status := okStyle.Render("Up to date")
	switch {
	case p.Locked:
		status = updateStyle.Render("🔒 Locked: zypper keeps it as it is")
	case !p.Installed:
		status = updateStyle.Render("Not installed. kalango ships " + p.Version)
	case p.NewVersion != "":
		status = updateStyle.Render("Update available: " + p.NewVersion)
	case p.Category != inventory.Core && strings.HasPrefix(p.Repo, "none"):
		status = helpStyle.Render("No repository offers it")
	}
	lines := []string{
		titleStyle.Render(p.Name),
		subtitleStyle.Width(width).Render(p.Summary),
		"",
		labelStyle.Render("Status") + status,
		row("Version", strings.TrimSuffix(p.Version+" ("+p.Arch+")", " ()")),
		row("Repository", p.Repo),
	}
	if p.Installed {
		lines = append(lines, row("Vendor", p.Vendor), row("Installed", p.InstallTime.Format("2006-01-02 15:04")))
	}
	lines = append(lines,
		"",
		labelStyle.Render("Why here"),
		reasonStyle.Width(width).Render(p.Reason),
		"",
		labelStyle.Render("Needed by"),
	)
	if !p.Installed {
		lines = append(lines, helpStyle.Render("not installed"))
	} else if names, done := m.requiredBy[p.Name]; !done {
		lines = append(lines, helpStyle.Render(m.spinner.View()+" asking rpm…"))
	} else if len(names) == 0 {
		lines = append(lines, helpStyle.Render("nothing installed depends on it"))
	} else {
		lines = append(lines, valueStyle.Width(width).Render(strings.Join(names, ", ")))
	}
	return strings.Join(lines, "\n")
}

// page is the main pane for the open section.
func (m Model) page() string {
	width, height := m.body()
	s := sections[m.section]
	var content string
	switch {
	case m.consent:
		content = consentView(width)
	case m.running != nil:
		content = m.runningView(width)
	case m.password != nil:
		content = m.passwordView(width)
	case m.batch != nil:
		content = m.batchView(width)
	case m.finder != nil:
		content = m.finderView(width, height)
	case m.picker != nil:
		content = m.pickerView(width)
	case m.report != nil:
		content = m.report.View()
		if m.lockNote != "" {
			content = updateStyle.Width(width).Render(m.lockNote) + "\n\n" + content
		}
	case m.plan != nil:
		content = m.planView(*m.plan, width)
	case s.name == "Overview":
		content = m.overview(width)
	default:
		var buttons []string
		for _, a := range s.acts {
			buttons = append(buttons, button(a))
		}
		top := []string{subtitleStyle.Width(width).Render(s.about), strings.Join(buttons, "    "), ""}
		if len(s.cats) > 1 {
			top = append(top, m.subTabs(), "")
		}
		var body string
		if l := m.currentList(); l != nil {
			listW, detailW, h := m.listArea()
			listCol := lipgloss.NewStyle().Width(listW).Height(h).Render(l.View())
			divider := helpStyle.Render(strings.TrimSuffix(strings.Repeat(" ┊ \n", h), "\n"))
			detailCol := lipgloss.NewStyle().Width(detailW).Height(h).MaxHeight(h).Render(m.detail(detailW))
			body = lipgloss.JoinHorizontal(lipgloss.Top, listCol, divider, detailCol)
		} else {
			body = m.historyView(width)
		}
		content = strings.Join(top, "\n") + "\n" + body
	}
	content = lipgloss.NewStyle().Width(width).Height(height).MaxHeight(height).Render(content)
	return paneStyle.BorderForeground(m.paneBorder(true)).Render(content)
}

func (m Model) footer() string {
	k := func(keys, what string) string { return keyStyle.Render(keys) + " " + helpStyle.Render(what) }
	var parts []string
	if m.consent {
		parts = []string{k("d", "let it drive"), k("w", "let it watch"), k("n", "keep it off")}
	} else if m.chat.focused && m.password == nil {
		parts = []string{k("enter", "send"), k("/done", "end the chat"), k("esc", "back to kalango")}
	} else if m.running != nil && m.running.dup {
		parts = []string{helpStyle.Render("installing: it can't be stopped halfway, and keeps going if this terminal closes")}
	} else if m.running != nil {
		parts = []string{k("esc", "cancel")}
	} else if m.password != nil {
		parts = []string{k("enter", "check the password"), k("esc", "cancel")}
	} else if m.batch != nil {
		parts = []string{k("enter", "install"), k("ctrl+r", "refresh the package lists"), k("esc", "say no")}
	} else if f := m.finder; f != nil && f.picked != nil {
		parts = []string{k("enter", "install"), k("esc", "back to the results")}
	} else if f != nil {
		parts = []string{helpStyle.Render("type to search"), k("↑↓", "choose"), k("enter", "look at it"), k("ctrl+r", "refresh"), k("esc", "close")}
	} else if m.report != nil {
		parts = []string{k("↑↓ pgup pgdn", "scroll"), k("k", "keep or release packages"), k("l", "run the dry run again")}
		if m.lastPreview != nil {
			parts = append(parts, k("u", "update"))
		}
		parts = append(parts, k("esc", "close"), k("q", "quit"))
	} else if m.plan != nil && m.plan.key == updateAll.key {
		parts = []string{k("enter", "update"), k("l", "run the dry run again"), k("esc", "go back"), k("q", "quit")}
	} else if m.plan != nil && m.plan.live {
		parts = []string{k("enter", "run it"), k("esc", "go back"), k("q", "quit")}
	} else if m.plan != nil {
		parts = []string{k("esc", "go back"), k("q", "quit")}
	} else {
		parts = []string{k("1–"+fmt.Sprint(len(sections))+" or tab", "sections"), k("letters", "run a button")}
		if len(sections[m.section].cats) > 1 {
			parts = append(parts, k("←→", strings.Join(catNames(sections[m.section].cats), " / ")))
		}
		if len(sections[m.section].cats) > 0 {
			parts = append(parts, k("↑↓", "move"), k("/", "filter"), k("a", "all packages"))
		}
		parts = append(parts, k("t", "chat"), k("m", "AI: "+m.ai.String()), k("ctrl+r", "refresh"), k("w", "waves: "+m.water.mode.String()), k("q", "quit"))
	}
	// Narrow terminal: drop the least needed hints, keep quit
	line := strings.Join(parts, helpStyle.Render("  ·  "))
	for lipgloss.Width(line) > m.width-4 && len(parts) > 2 {
		parts = append(parts[:len(parts)-2], parts[len(parts)-1])
		line = strings.Join(parts, helpStyle.Render("  ·  "))
	}
	return lipgloss.NewStyle().Padding(0, 2).Render(line)
}

func catNames(cats []inventory.Category) []string {
	var names []string
	for _, c := range cats {
		names = append(names, c.String())
	}
	return names
}

// View draws the interface over the water.
func (m Model) View() string {
	if m.width == 0 {
		return ""
	}
	return m.water.under(m.screen())
}

func (m Model) screen() string {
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
	width, height := m.body()
	right := m.page()
	sideHeight := height
	if m.chat.visible {
		right = lipgloss.JoinVertical(lipgloss.Left, right, m.chatView(width+2))
		sideHeight += chatHeight
	}
	body := lipgloss.JoinHorizontal(lipgloss.Top, m.sidebar(sideHeight), " ", right)
	return page.Render(lipgloss.JoinVertical(lipgloss.Left,
		m.header(), m.aiStrip(), lipgloss.NewStyle().Padding(0, 1).Render(body), m.footer()))
}

// coreCounts is how many of kalango's packages are installed, out of all it ships.
func (m Model) coreCounts() (installed, all int) {
	for _, p := range m.inv.In(inventory.Core, true) {
		all++
		if p.Installed {
			installed++
		}
	}
	return installed, all
}

// coreState sums up kalango's own packages in one line.
func (m Model) coreState() string {
	installed, all := m.coreCounts()
	state := fmt.Sprintf("%d of %d apps kalango ships are installed", installed, all)
	if n := m.inv.Updates(inventory.Core); n > 0 {
		return state + updateStyle.Render(" · "+plural(n, "update")+" waiting")
	}
	if installed == all {
		state += " · " + okStyle.Render("all up to date")
	}
	return state + " · no kalango release on this machine yet"
}

// plural writes "1 update", "2 updates".
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func (m Model) planFooter(a action, width int) string {
	if a.key == updateAll.key && m.planNote != "" {
		return errorStyle.Width(width).Render(m.planNote) + "\n\n" + helpStyle.Render("l to run the dry run · esc to go back")
	}
	if a.key == updateAll.key && m.aiStarted {
		return updateStyle.Render("The AI asks to install this update. ") + keyStyle.Render("enter") + valueStyle.Render(" to go ahead") + helpStyle.Render("    esc to say no")
	}
	if a.key == updateAll.key {
		return keyStyle.Render("enter") + valueStyle.Render(" to update") + helpStyle.Render("    l to run the dry run again    esc to go back")
	}
	if a.live {
		return keyStyle.Render("enter") + valueStyle.Render(" to run it") + helpStyle.Render("    esc to go back")
	}
	return reasonStyle.Width(width).Render("Not available yet: this is how it will work. This version doesn't run it.") + "\n\n" + helpStyle.Render("esc to go back")
}

type dryRunMsg struct {
	preview *update.Preview
	err     error
}

// sudoCheckedMsg says whether sudo needs the password before the dry run.
type sudoCheckedMsg struct{ needsPassword bool }

// passwordCheckedMsg is sudo's verdict on the password typed into kalango.
type passwordCheckedMsg struct {
	password string
	err      error
}

// dryRunEventMsg is one step zypper reports while it works.
type dryRunEventMsg struct{ event update.Event }

// running is a live action in progress: what zypper is doing right now.
type running struct {
	install []string // the packages being installed
	refresh bool     // downloading the package lists
	label   string
	dup     bool   // the real update: can't be cancelled
	log     string // where the real update's output is kept
	step    string
	percent int
	started time.Time
	events  <-chan update.Event
	cancel  context.CancelFunc
}

// run starts a live action. kalango first checks whether sudo needs the password,
// so it asks only when it has to, in its own screen.
func (m *Model) run(a action) tea.Cmd {
	switch a.key {
	case preview.key:
		return m.startPrivileged(dryRunPrivileged)
	case updateAll.key:
		if why := m.updateBlocked(); why != "" {
			m.planNote = why
			return nil
		}
		return m.startPrivileged(dupPrivileged)
	}
	return nil
}

// applyLocks marks locked packages, so lists and details show it.
func (m *Model) applyLocks() {
	if m.inv == nil {
		return
	}
	for i := range m.inv.Packages {
		m.inv.Packages[i].Locked = m.locks[m.inv.Packages[i].Name]
	}
	previous, _ := m.selected()
	m.buildLists()
	m.reselect(previous.Name)
}

func checkPassword(password string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return passwordCheckedMsg{password, update.CheckPassword(ctx, password)}
	}
}

// startDryRun runs zypper in the background and listens for its steps.
func (m *Model) startDryRun(password string) tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	events := update.DryRun(ctx, password)
	m.running = &running{label: "DUP --dry-run", step: "Starting zypper", percent: -1, started: time.Now(), events: events, cancel: cancel}
	m.plan, m.password = nil, nil
	return tea.Batch(nextEvent(events), m.spinner.Tick)
}

func nextEvent(events <-chan update.Event) tea.Cmd {
	return func() tea.Msg {
		e, ok := <-events
		if !ok {
			return dryRunEventMsg{update.Event{Done: true, Err: fmt.Errorf("zypper stopped without an answer")}}
		}
		return dryRunEventMsg{e}
	}
}

// passwordView asks for the root password inside kalango.
func (m Model) passwordView(width int) string {
	p := dryRunPrivileged
	if m.pending != nil {
		p = *m.pending
	}
	lines := []string{
		titleStyle.Render(p.label),
		subtitleStyle.Width(width).Render(p.explain),
		"",
	}
	if p.dup {
		lines = append(append(lines, m.updateSummary(width)...), "")
	}
	lines = append(lines, []string{
		valueStyle.Width(width).Render("zypper needs root for this. openSUSE asks for the root password, not yours."),
		helpStyle.Width(width).Render("kalango hands it to sudo once, and doesn't keep or write it anywhere."),
		"",
		labelStyle.Width(width).Render("Root password"),
		m.password.View(),
	}...)
	switch {
	case m.passErr == "checking…":
		lines = append(lines, "", keyStyle.Render(m.spinner.View())+helpStyle.Render(" checking with sudo…"))
	case m.passErr != "":
		lines = append(lines, "", errorStyle.Render(m.passErr))
	}
	return strings.Join(lines, "\n")
}

// runningView shows what zypper is doing, so waiting never looks like hanging.
func (m Model) runningView(width int) string {
	r := m.running
	// One line, always: zypper's steps change length many times a second, and a
	// wrapping line makes the screen jump
	step := valueStyle.Render(ansi.Truncate(r.step, max(width-4, 10), "…"))
	if r.percent >= 0 {
		bar := progressBar(r.percent, min(30, width-10))
		step += "\n" + bar + helpStyle.Render(fmt.Sprintf(" %d%%", r.percent))
	} else {
		step += "\n" // keep the bar's line, so nothing below jumps
	}
	if r.dup {
		return strings.Join([]string{
			titleStyle.Render("DUP"),
			subtitleStyle.Width(width).Render("Installing the update. snapper took a snapshot first."),
			"",
			keyStyle.Render(m.spinner.View()) + " " + step,
			"",
			helpStyle.Render(time.Since(r.started).Truncate(time.Second).String() + " so far"),
			helpStyle.Width(width).Render("It keeps going even if this terminal closes."),
			helpStyle.Render(ansi.Truncate("zypper's log: "+r.log, width, "…")),
		}, "\n")
	}
	return strings.Join([]string{
		titleStyle.Render("DUP --dry-run"),
		subtitleStyle.Width(width).Render("Asking zypper what \"zypper dup\" would change. Nothing is installed."),
		"",
		keyStyle.Render(m.spinner.View()) + " " + step,
		"",
		helpStyle.Width(width).Render(fmt.Sprintf("%s so far. Refreshing the repositories and working out a big update can take a minute or two.", time.Since(r.started).Truncate(time.Second))),
	}, "\n")
}

// progressBar draws a neon bar of the given width, filled to percent.
func progressBar(percent, width int) string {
	filled := width * min(max(percent, 0), 100) / 100
	return okStyle.Render(strings.Repeat("━", filled)) + helpStyle.Render(strings.Repeat("━", width-filled))
}

// consentView asks the person what the AI that opened kalango may do.
func consentView(width int) string {
	return strings.Join([]string{
		titleStyle.Render("An AI opened kalango"),
		"",
		valueStyle.Width(width).Render("It asks to see what kalango shows and to work through it with you. You'll see every step it takes, and it can never type or see your password."),
		"",
		keyStyle.Render("[d]") + valueStyle.Render(" let it drive: open sections, run actions, talk with you here"),
		keyStyle.Render("[w]") + valueStyle.Render(" let it watch: read what's on screen and talk with you, nothing else"),
		keyStyle.Render("[n]") + valueStyle.Render(" keep it off"),
		"",
		helpStyle.Width(width).Render("You can change this any time with m."),
	}, "\n")
}

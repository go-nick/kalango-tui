package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/go-nick/kalango-tui/internal/control"
	"github.com/go-nick/kalango-tui/internal/inventory"
	"github.com/go-nick/kalango-tui/internal/update"
)

// aiMode is how much an AI agent may do through the control socket. The person
// chooses it with m; it starts off every time kalango opens.
type aiMode int

const (
	aiOff   aiMode = iota // agents get nothing
	aiWatch               // agents may read what's on screen
	aiDrive               // agents may also press buttons
)

func (a aiMode) String() string {
	switch a {
	case aiWatch:
		return "watching"
	case aiDrive:
		return "driving"
	}
	return "off"
}

// ControlMsg carries one request from the control socket into the app. The reply
// goes back on Reply, which must be buffered.
type ControlMsg struct {
	Req   control.Request
	Reply chan control.Response
}

// activity is one thing that happened, by the person or by an agent.
type activity struct {
	Time time.Time `json:"time"`
	Who  string    `json:"who"` // "you" or "AI"
	What string    `json:"what"`
}

const keepActivities = 30

// record notes what happened, so an agent can follow along and History can show
// what the AI did. AI actions are also appended to a log file.
func (m *Model) record(who, what string) {
	a := activity{Time: time.Now(), Who: who, What: what}
	m.activities = append(m.activities, a)
	if len(m.activities) > keepActivities {
		m.activities = m.activities[len(m.activities)-keepActivities:]
	}
	if who == "AI" {
		m.banner, m.bannerUntil = what, time.Now().Add(6*time.Second)
		appendAILog(a)
	}
}

// aiLogPath is where every AI action is kept: ~/.local/state/kalango/ai.log.
func aiLogPath() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "kalango", "ai.log")
}

func appendAILog(a activity) {
	path := aiLogPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	line, _ := json.Marshal(a)
	f.Write(append(line, '\n'))
}

// readAILog returns the last n AI actions from the log, newest last.
func readAILog(n int) []activity {
	data, err := os.ReadFile(aiLogPath())
	if err != nil {
		return nil
	}
	var out []activity
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var a activity
		if json.Unmarshal([]byte(line), &a) == nil {
			out = append(out, a)
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out
}

// State is what an agent sees: the same as the screen, as data. It never holds a
// password, only whether kalango is waiting for one.
type State struct {
	AI               string        `json:"ai"`
	Section          string        `json:"section"`
	Tab              string        `json:"tab,omitempty"`
	Selected         *pkgBrief     `json:"selected,omitempty"`
	Screen           string        `json:"screen"` // section, plan, password, running, report
	Plan             string        `json:"plan,omitempty"`
	WaitingFor       string        `json:"waitingFor,omitempty"`
	Running          *runBrief     `json:"running,omitempty"`
	Report           string        `json:"report,omitempty"` // the report as plain text, as shown
	Counts           counts        `json:"counts"`
	ReadAt           time.Time     `json:"readAt,omitzero"`
	RecentActivities []activity    `json:"recentActivities"`
	Buttons          []buttonBrief `json:"buttons"`
	Chat             chatBrief     `json:"chat"`
	Note             string        `json:"note,omitempty"`            // the outcome of the last lock change
	Locked           []string      `json:"locked"`                    // packages zypper keeps as they are
	ListsFrom        time.Time     `json:"packageListsFrom,omitzero"` // when the package lists were last downloaded
}

type pkgBrief struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Category string `json:"category"`
	Status   string `json:"status"`
}

type runBrief struct {
	Action  string `json:"action"`
	Step    string `json:"step"`
	Percent int    `json:"percent"`
	Seconds int    `json:"seconds"`
}

type counts struct {
	KalangoInstalled int `json:"kalangoInstalled"`
	KalangoShipped   int `json:"kalangoShipped"`
	SystemUpdates    int `json:"systemUpdates"`
	YourApps         int `json:"yourApps"`
	YourAppsUpdates  int `json:"yourAppsUpdates"`
}

type chatBrief struct {
	Visible      bool `json:"visible"`
	Closed       bool `json:"closed"` // the person typed /done
	Messages     int  `json:"messages"`
	PersonTyping bool `json:"personTyping"`
}

type buttonBrief struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	What  string `json:"what"`
	Live  bool   `json:"live"`
}

func (m Model) state() State {
	s := State{AI: m.ai.String(), Section: sections[m.section].name, Screen: "section", RecentActivities: m.activities, ReadAt: m.loadedAt}
	if c, ok := m.current(); ok && len(sections[m.section].cats) > 1 {
		s.Tab = c.String()
	}
	if p, ok := m.selected(); ok {
		status := "up to date"
		switch {
		case !p.Installed:
			status = "not installed"
		case p.NewVersion != "":
			status = "update available: " + p.NewVersion
		}
		s.Selected = &pkgBrief{p.Name, p.Version, p.Category.String(), status}
	}
	s.Note = plain(m.lockNote)
	s.ListsFrom = m.reposAt
	s.Locked = []string{}
	for name := range m.locks {
		s.Locked = append(s.Locked, name)
	}
	sort.Strings(s.Locked)
	s.Chat = chatBrief{Visible: m.chat.visible, Closed: m.chat.closed, Messages: len(m.chat.messages), PersonTyping: m.chat.focused && m.chat.input.Value() != ""}
	switch {
	case m.consent:
		s.Screen = "consent"
		s.WaitingFor = "the person to decide whether the AI may drive, watch or nothing"
	case m.running != nil:
		s.Screen = "running"
		s.Running = &runBrief{m.running.label, m.running.step, m.running.percent, int(time.Since(m.running.started).Seconds())}
	case m.password != nil:
		s.Screen = "password"
		s.WaitingFor = "the person at the computer to type the root password in kalango. Agents can't do this"
	case m.batch != nil:
		s.Screen = "install"
		s.Plan = strings.Join(m.batch.names, ", ")
		s.WaitingFor = "the person to press enter to install them"
	case m.finder != nil && m.finder.picked != nil:
		s.Screen = "install"
		s.Plan = m.finder.picked.Name
		s.WaitingFor = "the person to press enter to install it"
	case m.finder != nil:
		s.Screen = "search"
	case m.picker != nil:
		s.Screen = "locks"
	case m.report != nil:
		s.Screen = "report"
		s.Report = "read it with kalango_report"
	case m.plan != nil:
		s.Screen = "plan"
		s.Plan = m.plan.label
	}
	if m.inv != nil {
		s.Counts.KalangoInstalled, s.Counts.KalangoShipped = m.coreCounts()
		s.Counts.SystemUpdates = m.inv.Updates(inventory.Base, inventory.Boot, inventory.System)
		s.Counts.YourApps = len(m.inv.In(inventory.Extras, false))
		s.Counts.YourAppsUpdates = m.inv.Updates(inventory.Extras)
	}
	for _, a := range sections[m.section].acts {
		s.Buttons = append(s.Buttons, buttonBrief{a.key, a.label, a.explain, a.live})
	}
	if s.RecentActivities == nil {
		s.RecentActivities = []activity{}
	}
	return s
}

// plain strips colours, so the report reads as text.
func plain(s string) string {
	var b strings.Builder
	esc := false
	for _, r := range s {
		switch {
		case r == '\x1b':
			esc = true
		case esc && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'):
			esc = false
		case !esc:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// handleControl answers one request from an agent. Reading needs watch or drive;
// changing anything needs drive. Nothing here can type a password.
func (m Model) handleControl(req control.Request) (Model, tea.Cmd, control.Response) {
	resp := control.Response{ID: req.ID}
	fail := func(format string, args ...any) (Model, tea.Cmd, control.Response) {
		resp.Error = fmt.Sprintf(format, args...)
		return m, nil, resp
	}
	ok := func(v any) (Model, tea.Cmd, control.Response) {
		resp.Result, _ = json.Marshal(v)
		return m, nil, resp
	}
	if err := m.chatAllowed(); err != "" {
		return fail("%s", err)
	}
	// Reading and talking need watch; changing anything needs drive
	reading := map[string]bool{"state": true, "inventory": true, "report": true, "say": true}
	if !reading[req.Method] && m.ai != aiDrive {
		return fail("kalango lets the AI watch but not drive. The person at the computer can allow driving by pressing m in kalango")
	}
	if m.inv == nil {
		return fail("kalango is still reading what's installed; try again in a few seconds")
	}

	var params struct {
		Category string   `json:"category"`
		All      bool     `json:"all"`
		Section  string   `json:"section"`
		Tab      string   `json:"tab"`
		Package  string   `json:"package"`
		Action   string   `json:"action"`
		Upgrades bool     `json:"upgrades"`
		Packages []string `json:"packages"`
	}
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return fail("the request's parameters aren't readable: %v", err)
		}
	}

	switch req.Method {
	case "state":
		return ok(m.state())

	case "say":
		var p struct {
			Text string `json:"text"`
		}
		json.Unmarshal(req.Params, &p)
		if strings.TrimSpace(p.Text) == "" {
			return fail("say needs some text")
		}
		m.say(p.Text)
		return ok(map[string]string{"shown": "The person sees your message in kalango's chat. Use listen to wait for the reply."})

	case "inventory":
		var out []inventory.Package
		if params.Category == "" {
			for _, p := range m.inv.Packages {
				if params.All || p.App {
					out = append(out, p)
				}
			}
		} else {
			c, known := inventory.ParseCategory(params.Category)
			if !known {
				return fail("no category %q; use Core, Base, Boot, System or Extras", params.Category)
			}
			out = m.inv.In(c, params.All)
		}
		brief := []invBrief{}
		for _, p := range out {
			brief = append(brief, invBrief{p.Name, p.Version, p.NewVersion, p.Category.String(), p.Summary, p.UserInstalled, p.Locked})
		}
		return ok(brief)

	case "report":
		if m.lastPreview == nil {
			return fail("there's no dry-run report yet; run the dry-run action first")
		}
		p := m.lastPreview
		r := reportBrief{At: m.lastPreviewAt, WatchOut: nonNil(update.Review(p, m.inv)),
			DownloadSize: p.DownloadSize, NeedReboot: p.NeedReboot, Problems: p.Problems,
			Remove: p.Remove, Install: p.Install, Downgrade: p.Downgrade}
		r.Counts.Upgrade, r.Counts.Install, r.Counts.Remove, r.Counts.Downgrade = len(p.Upgrade), len(p.Install), len(p.Remove), len(p.Downgrade)
		if params.Upgrades {
			r.Upgrade = p.Upgrade
		}
		return ok(r)

	case "open":
		for i, s := range sections {
			if !strings.EqualFold(s.name, params.Section) {
				continue
			}
			m.closeScreens()
			m.openSection(i)
			if params.Tab != "" {
				found := false
				for j, c := range s.cats {
					if strings.EqualFold(c.String(), params.Tab) {
						m.sub, found = j, true
					}
				}
				if !found {
					return fail("%s has no tab %q", s.name, params.Tab)
				}
			}
			what := "opened " + s.name
			if params.Tab != "" {
				what += " › " + params.Tab
			}
			m.record("AI", what)
			mm, _, r := ok(m.state())
			return mm, m.requiredByCmd(), r
		}
		return fail("no section %q; use Overview, kalango, System, Your apps or History", params.Section)

	case "select":
		for _, p := range m.inv.Packages {
			if p.Name != params.Package {
				continue
			}
			m.closeScreens()
			for i, s := range sections {
				for j, c := range s.cats {
					if c != p.Category {
						continue
					}
					m.openSection(i)
					m.sub = j
					if !p.App {
						// Libraries only show in the full list
						m.all = true
						m.buildLists()
					}
					l := &m.lists[c]
					l.ResetFilter()
					for k, it := range l.Items() {
						if it.(item).p.Name == p.Name {
							l.Select(k)
						}
					}
					m.record("AI", "selected "+p.Name)
					mm, _, r := ok(m.state())
					return mm, m.requiredByCmd(), r
				}
			}
		}
		return fail("%q isn't installed or shipped by kalango", params.Package)

	case "run":
		var act *action
		for _, a := range allActions {
			if a.key == params.Action || strings.EqualFold(a.label, params.Action) || (params.Action == "dry-run" && a.key == preview.key) || (params.Action == "update" && a.key == updateAll.key) {
				a := a
				act = &a
			}
		}
		if act == nil {
			return fail("no action %q; the dry run is \"dry-run\"", params.Action)
		}
		if !act.live {
			return fail("%s isn't available yet in this version of kalango", act.label)
		}
		if act.key == install.key {
			return fail("to install, find the package with kalango_search, then use kalango_install")
		}
		if m.running != nil || m.password != nil {
			return fail("kalango is busy with another action; check state")
		}
		if act.key == updateAll.key {
			if why := m.updateBlocked(); why != "" {
				return fail("%s", why)
			}
		}
		m.closeScreens()
		m.plan = act
		m.aiStarted = true
		if act.key == updateAll.key {
			// Installing needs the person's own go-ahead: sudo may remember the
			// password, so it can't be the only one
			m.record("AI", "asked to update: waiting for your enter")
			mm, _, r := ok(map[string]string{"waiting": "DUP", "next": "kalango shows the person the update's summary; it starts only when they press enter there, and may ask for the root password. Wait for the event in kalango_listen, or poll kalango_state."})
			return mm, nil, r
		}
		m.record("AI", "started "+act.label)
		cmd := m.run(*act)
		mm, _, r := ok(map[string]string{"started": act.label, "next": "If sudo needs it, kalango now asks the person at the computer for the root password. Poll state until screen is \"report\"."})
		return mm, cmd, r

	case "install":
		names := params.Packages
		if params.Package != "" {
			names = append([]string{params.Package}, names...)
		}
		if len(names) == 0 {
			return fail("install needs package names")
		}
		if m.running != nil || m.password != nil || m.pending != nil {
			return fail("kalango is busy with another action; check state")
		}
		m.aiStarted = true
		what := strings.Join(names, ", ")
		m.record("AI", "asked to install "+what+": waiting for your enter")
		cmd := m.askBatch(names)
		if m.batch == nil { // nothing left to install: the agent hears it now, not as an event
			m.chat.events = m.chat.events[:max(len(m.chat.events)-1, 0)]
			return fail("nothing to install: %s are already installed or no repository has them", what)
		}
		mm, _, r := ok(map[string]string{"waiting": "install " + what, "next": "kalango lists them for the person; they're installed together, only when the person presses enter there, and sudo may ask for the root password. Wait for the event in kalango_listen, or poll kalango_state."})
		return mm, cmd, r

	case "lock", "unlock":
		if params.Package == "" {
			return fail("%s needs a package name", req.Method)
		}
		if m.running != nil || m.password != nil || m.pending != nil {
			return fail("kalango is busy with another action; check state")
		}
		unlock := req.Method == "unlock"
		if unlock && !m.locks[params.Package] {
			return fail("%s isn't locked", params.Package)
		}
		m.picker = nil
		m.aiStarted = true
		m.record("AI", "asked to "+map[bool]string{true: "release ", false: "keep "}[unlock]+params.Package)
		cmd := m.startPrivileged(lockPrivileged(params.Package, unlock))
		mm, _, r := ok(map[string]string{"started": req.Method + " " + params.Package, "next": "If sudo needs it, kalango asks the person for the root password. Then check state: its note says how it went."})
		return mm, cmd, r

	case "refresh":
		if m.refreshing {
			return fail("already refreshing")
		}
		m.refreshing, m.status = true, ""
		m.record("AI", "refreshed the lists")
		mm, _, r := ok(map[string]string{"refreshing": "kalango is reading what's installed again"})
		return mm, tea.Batch(load, m.spinner.Tick), r

	case "close":
		if m.password != nil {
			return fail("the password screen is the person's: only they can close it")
		}
		if m.running != nil {
			m.running.cancel()
		}
		m.closeScreens()
		m.record("AI", "closed the open page")
		return ok(m.state())
	}
	return fail("unknown method %q", req.Method)
}

// chatAllowed says why an agent may not read or talk right now, or "" if it may.
func (m Model) chatAllowed() string {
	switch {
	case m.consent:
		return "kalango is asking the person whether the AI may drive, watch or nothing; try again in a few seconds"
	case m.ai == aiOff:
		return "AI access is off in kalango. The person at the computer can allow it by pressing m in kalango"
	}
	return ""
}

// closeScreens closes a plan or report, back to the section.
func (m *Model) closeScreens() {
	m.plan, m.report, m.reportErr, m.finder, m.batch = nil, nil, "", nil, nil
	if l := m.currentList(); l != nil && l.FilterState() != list.Unfiltered {
		l.ResetFilter()
	}
}

func nonNil(f []update.Finding) []update.Finding {
	if f == nil {
		return []update.Finding{}
	}
	return f
}

// invBrief is a package as agents get it in a list: enough to talk about it, small
// enough for an agent to read hundreds.
type invBrief struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	NewVersion    string `json:"newVersion,omitempty"`
	Category      string `json:"category"`
	Summary       string `json:"summary"`
	UserInstalled bool   `json:"userInstalled,omitempty"`
	Locked        bool   `json:"locked,omitempty"`
}

// reportBrief is the dry run as agents get it: the judgement first, then what
// matters in the raw lists. A Tumbleweed update upgrades over a thousand
// packages, so upgrades are counted, and listed only when asked.
type reportBrief struct {
	At       time.Time        `json:"at"`
	WatchOut []update.Finding `json:"watchOut"`
	Counts   struct {
		Upgrade   int `json:"upgrade"`
		Install   int `json:"install"`
		Remove    int `json:"remove"`
		Downgrade int `json:"downgrade"`
	} `json:"counts"`
	DownloadSize int64           `json:"downloadSize"`
	NeedReboot   bool            `json:"needReboot"`
	Problems     []string        `json:"problems"`
	Remove       []update.Change `json:"remove"`
	Install      []update.Change `json:"install"`
	Downgrade    []update.Change `json:"downgrade"`
	Upgrade      []update.Change `json:"upgrade,omitempty"`
}

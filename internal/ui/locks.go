package ui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/go-nick/kalango-tui/internal/update"
)

// Locking keeps a package as it is: zypper never updates or removes it. From the
// dry-run report, the person can keep a package the update would remove, or
// release one they locked before. Both need root, through the same password screen
// as the dry run.

// privileged is a root action waiting for sudo: the dry run, or a lock change.
type privileged struct {
	label   string // what the password screen says it's for
	explain string
	lock    string // package to lock or unlock
	unlock  bool
	dup     bool     // the real update
	install []string // packages to install, in one go
	refresh bool     // download the package lists again
}

func (p privileged) isDryRun() bool {
	return p.lock == "" && !p.dup && len(p.install) == 0 && !p.refresh
}

func installPrivileged(names []string) privileged {
	what := strings.Join(names, ", ")
	return privileged{label: "Install " + what, explain: "zypper installs " + what + ", with what they need.", install: names}
}

var dupPrivileged = privileged{label: "DUP", explain: "Install the update: zypper dup, exactly what the dry run showed.", dup: true}

var dryRunPrivileged = privileged{label: "DUP --dry-run", explain: "What would change: asks zypper what an update would do. Installs nothing."}

func lockPrivileged(name string, unlock bool) privileged {
	if unlock {
		return privileged{label: "Release " + name, explain: "Unlock it: zypper may update or remove " + name + " again.", lock: name, unlock: true}
	}
	return privileged{label: "Keep " + name, explain: "Lock it: zypper won't update or remove " + name + " until you release it.", lock: name}
}

type locksMsg struct {
	locked map[string]bool
	err    error
}

type lockDoneMsg struct {
	name   string
	unlock bool
	err    error
}

func loadLocks() tea.Msg {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	locked, err := update.Locks(ctx)
	return locksMsg{locked, err}
}

// startPrivileged asks sudo whether it needs the password, for the action given.
func (m *Model) startPrivileged(p privileged) tea.Cmd {
	m.pending = &p
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return sudoCheckedMsg{update.NeedsPassword(ctx)}
	}
}

// runPending runs the waiting root action, with the password or sudo's memory of it.
func (m *Model) runPending(password string) tea.Cmd {
	p := m.pending
	m.pending = nil
	if p == nil { // nothing was asked for
		return nil
	}
	if p.isDryRun() {
		return m.startDryRun(password)
	}
	if p.refresh {
		return m.startRefreshRepos(password)
	}
	if len(p.install) > 0 {
		if !m.installConfirmed { // never without the person's enter on the package
			return nil
		}
		m.installConfirmed = false
		return m.startInstall(password, p.install)
	}
	if p.dup {
		if !m.dupConfirmed { // never without the person's enter on the summary
			return nil
		}
		m.dupConfirmed = false
		return m.startDup(password)
	}
	m.plan, m.password, m.picker = nil, nil, nil
	m.lockNote = fmt.Sprintf("%s %s…", map[bool]string{true: "releasing", false: "locking"}[p.unlock], p.lock)
	name, unlock := p.lock, p.unlock
	return tea.Batch(m.spinner.Tick, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return lockDoneMsg{name, unlock, update.SetLock(ctx, password, name, !unlock)}
	})
}

// lockPicker lists what the person can keep or release from the report: packages
// the update would remove, and packages already locked.
type lockPicker struct {
	items []pickItem
	index int
}

type pickItem struct {
	name   string
	locked bool
	why    string
}

func (m Model) newPicker() *lockPicker {
	p := &lockPicker{}
	seen := map[string]bool{}
	if m.lastPreview != nil {
		for _, c := range m.lastPreview.Remove {
			if !m.locks[c.Name] {
				p.items = append(p.items, pickItem{c.Name, false, "the update would remove it"})
				seen[c.Name] = true
			}
		}
	}
	var locked []string
	for name := range m.locks {
		if !seen[name] {
			locked = append(locked, name)
		}
	}
	sort.Strings(locked)
	for _, name := range locked {
		p.items = append(p.items, pickItem{name, true, "locked: zypper keeps it as it is"})
	}
	return p
}

func (m Model) pickerKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	p := m.picker
	switch msg.String() {
	case "esc":
		m.picker = nil
	case "up", "k":
		if p.index > 0 {
			p.index--
		}
	case "down", "j":
		if p.index < len(p.items)-1 {
			p.index++
		}
	case "enter":
		if len(p.items) == 0 {
			return m, nil
		}
		it := p.items[p.index]
		m.record("you", map[bool]string{true: "asked to release ", false: "asked to keep "}[it.locked]+it.name)
		return m, m.startPrivileged(lockPrivileged(it.name, it.locked))
	}
	return m, nil
}

func (m Model) pickerView(width int) string {
	lines := []string{
		titleStyle.Render("Keep or release packages"),
		subtitleStyle.Width(width).Render("A locked package stays as it is: zypper won't update or remove it. Release it to let updates touch it again. Both ask for the root password."),
		"",
	}
	if len(m.picker.items) == 0 {
		lines = append(lines, helpStyle.Render("The update removes nothing, and nothing is locked."))
	}
	for i, it := range m.picker.items {
		mark, verb := "  ", "keep it"
		if it.locked {
			mark, verb = "🔒", "release it"
		}
		line := mark + " " + it.name + helpStyle.Render("  "+it.why+" · enter to "+verb)
		if i == m.picker.index {
			lines = append(lines, barStyle.Render("▌")+selNameStyle.Render(line))
		} else {
			lines = append(lines, " "+nameStyle.Render(line))
		}
	}
	return strings.Join(lines, "\n")
}

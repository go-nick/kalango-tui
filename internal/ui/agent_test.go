package ui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/go-nick/kalango-tui/internal/control"
	"github.com/go-nick/kalango-tui/internal/inventory"
	"github.com/go-nick/kalango-tui/internal/update"
)

// fakeModel is the app with a small made-up inventory, sized like a terminal.
func fakeModel(t *testing.T, mode aiMode) Model {
	t.Setenv("XDG_STATE_HOME", t.TempDir()) // keep the AI log out of the real one
	inv := &inventory.Inventory{Packages: []inventory.Package{
		{Name: "quickshell", Version: "0.3.2-1.1", Repo: "kalango", Category: inventory.Core, App: true, Installed: true},
		{Name: "MozillaFirefox", Version: "158.0.1-1.1", Category: inventory.Base, App: true, Installed: true, NewVersion: "161.0-1.1"},
		{Name: "libfoo1", Version: "1.0-1.1", Category: inventory.Base, Installed: true},
		{Name: "kernel-default", Version: "7.3.5-2.2", Category: inventory.Boot, App: true, Installed: true},
		{Name: "gh", Version: "2.102.0-1.1", Category: inventory.Extras, App: true, Installed: true, UserInstalled: true, Repo: "Main Repository (OSS)"},
	}}
	var m tea.Model = New("")
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	m, _ = m.Update(loadedMsg{inv: inv})
	mm := m.(Model)
	mm.ai = mode
	return mm
}

func ask(t *testing.T, m Model, method string, params any) (Model, control.Response) {
	t.Helper()
	req := control.Request{ID: 1, Method: method}
	if params != nil {
		req.Params, _ = json.Marshal(params)
	}
	mm, _, resp := m.handleControl(req)
	return mm, resp
}

func TestAIOffRefusesEverything(t *testing.T) {
	m := fakeModel(t, aiOff)
	if _, r := ask(t, m, "state", nil); !strings.Contains(r.Error, "pressing m") {
		t.Fatalf("got %+v", r)
	}
}

func TestWatchReadsButCantDrive(t *testing.T) {
	m := fakeModel(t, aiWatch)
	_, r := ask(t, m, "state", nil)
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	var s State
	json.Unmarshal(r.Result, &s)
	if s.Section != "Overview" || s.AI != "watching" || s.Counts.SystemUpdates != 1 {
		t.Fatalf("state %+v", s)
	}
	if _, r := ask(t, m, "open", map[string]string{"section": "System"}); !strings.Contains(r.Error, "not drive") {
		t.Fatalf("watch mode let the AI drive: %+v", r)
	}
}

func TestDriveOpensAndSelects(t *testing.T) {
	m := fakeModel(t, aiDrive)
	m, r := ask(t, m, "open", map[string]string{"section": "system", "tab": "boot"})
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	if sections[m.section].name != "System" {
		t.Fatalf("section %s", sections[m.section].name)
	}
	if c, _ := m.current(); c != inventory.Boot {
		t.Fatalf("tab %v", c)
	}
	if m.banner != "opened System › boot" {
		t.Fatalf("banner %q", m.banner)
	}

	// A library only shows in the full list: selecting it switches to that
	m, r = ask(t, m, "select", map[string]string{"package": "libfoo1"})
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	if p, _ := m.selected(); p.Name != "libfoo1" || !m.all {
		t.Fatalf("selected %q, all %v", p.Name, m.all)
	}
	if _, r := ask(t, m, "select", map[string]string{"package": "nope"}); r.Error == "" {
		t.Fatal("unknown packages should fail")
	}
}

func TestRunStopsAtThePersonsPassword(t *testing.T) {
	m := fakeModel(t, aiDrive)
	if _, r := ask(t, m, "run", map[string]string{"action": "Remove…"}); !strings.Contains(r.Error, "isn't available yet") {
		t.Fatalf("placeholder ran: %+v", r)
	}
	m, r := ask(t, m, "run", map[string]string{"action": "dry-run"})
	if r.Error != "" || !m.aiStarted {
		t.Fatalf("dry run not started: %+v", r)
	}
	// sudo needs a password: the password screen opens, for the person
	var mm tea.Model = m
	mm, _ = mm.Update(sudoCheckedMsg{needsPassword: true})
	m = mm.(Model)
	_, r = ask(t, m, "state", nil)
	var s State
	json.Unmarshal(r.Result, &s)
	if s.Screen != "password" || !strings.Contains(s.WaitingFor, "Agents can't do this") {
		t.Fatalf("state %+v", s)
	}
	// The AI can't close the person's password screen, nor start anything else
	if _, r := ask(t, m, "close", nil); !strings.Contains(r.Error, "person's") {
		t.Fatalf("AI closed the password screen: %+v", r)
	}
	if _, r := ask(t, m, "run", map[string]string{"action": "dry-run"}); !strings.Contains(r.Error, "busy") {
		t.Fatalf("second run allowed: %+v", r)
	}
	// Nothing in the state carries what's typed
	for _, ch := range "hunter2" {
		mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{ch}})
	}
	_, r = ask(t, mm.(Model), "state", nil)
	if strings.Contains(string(r.Result), "hunter2") {
		t.Fatal("the typed password leaked into the state")
	}
}

func TestPersonsActionsAreFollowed(t *testing.T) {
	m := fakeModel(t, aiWatch)
	var mm tea.Model = m
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("4")})
	_, r := ask(t, mm.(Model), "state", nil)
	var s State
	json.Unmarshal(r.Result, &s)
	last := s.RecentActivities[len(s.RecentActivities)-1]
	if last.Who != "you" || last.What != "opened Your apps" || s.Selected.Name != "gh" {
		t.Fatalf("activities %+v, selected %+v", s.RecentActivities, s.Selected)
	}
}

func TestDrivingIsVisible(t *testing.T) {
	m := fakeModel(t, aiDrive)
	if !strings.Contains(plain(m.aiStrip()), "AI is driving · press m to take back control") {
		t.Fatalf("strip %q", plain(m.aiStrip()))
	}
	if m.paneBorder(true) != solar || m.paneBorder(false) != solar {
		t.Fatal("panes aren't gold while the AI drives")
	}
	m, _ = ask(t, m, "open", map[string]string{"section": "History"})
	if !strings.Contains(plain(m.aiStrip()), "AI: opened History") {
		t.Fatalf("the strip doesn't show the AI's action: %q", plain(m.aiStrip()))
	}
	m.ai = aiWatch
	if !strings.Contains(plain(m.aiStrip()), "◇ AI: opened History") || m.paneBorder(true) != neon {
		t.Fatalf("watching: strip %q", plain(m.aiStrip()))
	}
	m.ai, m.bannerUntil = aiOff, m.bannerUntil.AddDate(-1, 0, 0)
	if m.aiStrip() != "" {
		t.Fatalf("off should show no strip: %q", m.aiStrip())
	}
}

func TestAIActionsAreLogged(t *testing.T) {
	m := fakeModel(t, aiDrive)
	ask(t, m, "open", map[string]string{"section": "History"})
	log := readAILog(10)
	if len(log) != 1 || log[0].What != "opened History" || log[0].Who != "AI" {
		t.Fatalf("log %+v", log)
	}
}

func listenMsg(id int) (ControlMsg, chan control.Response) {
	reply := make(chan control.Response, 1)
	return ControlMsg{Req: control.Request{ID: id, Method: "listen"}, Reply: reply}, reply
}

func typeAndSend(t *testing.T, m Model, text string) Model {
	t.Helper()
	var mm tea.Model = m
	for _, r := range text {
		mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyEnter})
	return mm.(Model)
}

func TestChatSayAndListen(t *testing.T) {
	m := fakeModel(t, aiWatch) // talking only needs watch
	m, r := ask(t, m, "say", map[string]string{"text": "Shall we look at the update together?"})
	if r.Error != "" || !m.chat.visible || !m.chat.focused {
		t.Fatalf("say: %+v, visible %v focused %v", r, m.chat.visible, m.chat.focused)
	}
	// The agent listens before the person answers: it waits
	msg, reply := listenMsg(7)
	var mm tea.Model = m
	mm, _ = mm.Update(msg)
	select {
	case <-reply:
		t.Fatal("listen answered before the person replied")
	default:
	}
	// The person answers: the waiting agent gets it
	m = typeAndSend(t, mm.(Model), "yes, go")
	got := <-reply
	if got.ID != 7 || !strings.Contains(string(got.Result), `"status":"replied"`) || !strings.Contains(string(got.Result), "yes, go") {
		t.Fatalf("reply %s", got.Result)
	}
	if !strings.Contains(plain(m.chatView(80)), "yes, go") {
		t.Fatal("the person's reply isn't shown in the chat")
	}
}

func TestChatReplyKeptWhenNobodyListens(t *testing.T) {
	m := fakeModel(t, aiWatch)
	m, _ = ask(t, m, "say", map[string]string{"text": "Hi"})
	m = typeAndSend(t, m, "first")
	m = typeAndSend(t, m, "second")
	msg, reply := listenMsg(1)
	var mm tea.Model = m
	mm, _ = mm.Update(msg)
	got := <-reply
	if !strings.Contains(string(got.Result), "first") || !strings.Contains(string(got.Result), "second") {
		t.Fatalf("queued replies lost: %s", got.Result)
	}
	// Collected once only
	msg, reply = listenMsg(2)
	mm.Update(msg)
	select {
	case r := <-reply:
		t.Fatalf("replies handed out twice: %s", r.Result)
	default:
	}
}

func TestChatDoneClosesIt(t *testing.T) {
	m := fakeModel(t, aiWatch)
	m, _ = ask(t, m, "say", map[string]string{"text": "Hi"})
	msg, reply := listenMsg(3)
	var mm tea.Model = m
	mm, _ = mm.Update(msg)
	typeAndSend(t, mm.(Model), "/done")
	if got := <-reply; !strings.Contains(string(got.Result), `"status":"closed"`) {
		t.Fatalf("got %s", got.Result)
	}
}

func TestChatNeedsAccess(t *testing.T) {
	m := fakeModel(t, aiOff)
	if _, r := ask(t, m, "say", map[string]string{"text": "Hi"}); !strings.Contains(r.Error, "pressing m") {
		t.Fatalf("say while off: %+v", r)
	}
	msg, reply := listenMsg(1)
	var mm tea.Model = m
	mm.Update(msg)
	if r := <-reply; !strings.Contains(r.Error, "pressing m") {
		t.Fatalf("listen while off: %+v", r)
	}
}

func TestConsentWhenAnAgentOpensKalango(t *testing.T) {
	m := fakeModel(t, aiOff).WithAIRequest()
	if _, r := ask(t, m, "state", nil); !strings.Contains(r.Error, "asking the person") {
		t.Fatalf("state during consent: %+v", r)
	}
	if !strings.Contains(plain(m.screen()), "An AI opened kalango") {
		t.Fatal("no consent question on screen")
	}
	// Other keys do nothing until the person answers
	var mm tea.Model = m
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("4")})
	if mm.(Model).section != 0 || !mm.(Model).consent {
		t.Fatal("keys went through during the consent question")
	}
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	if m := mm.(Model); m.consent || m.ai != aiDrive {
		t.Fatalf("consent %v ai %v", m.consent, m.ai)
	}
}

// Regression: after the dry run's report opened, esc left the chat and t couldn't
// get back to it while the report was open.
func TestChatReachableFromAReport(t *testing.T) {
	m := fakeModel(t, aiDrive)
	m, _ = ask(t, m, "say", map[string]string{"text": "Here's the report"})
	var mm tea.Model = m
	mm, _ = mm.Update(dryRunMsg{preview: samplePreview()})
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyEsc}) // leaves the chat to look around
	if mm.(Model).chat.focused || mm.(Model).report == nil {
		t.Fatal("esc should leave the chat and keep the report open")
	}
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyDown}) // scrolls the report
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
	if !mm.(Model).chat.focused {
		t.Fatal("t didn't reach the chat while the report was open")
	}
	m = typeAndSend(t, mm.(Model), "what about bitwarden?")
	if len(m.chat.unsent) != 1 || m.chat.unsent[0].Text != "what about bitwarden?" {
		t.Fatalf("unsent %+v", m.chat.unsent)
	}
}

func TestTStillFiltersALists(t *testing.T) {
	m := fakeModel(t, aiOff)
	var mm tea.Model = m
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("4")})
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
	if mm.(Model).chat.focused {
		t.Fatal("t typed into a filter opened the chat")
	}
}

func TestClicks(t *testing.T) {
	m := fakeModel(t, aiOff)
	var mm tea.Model = m
	click := func(x, y int) {
		mm, _ = mm.Update(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	}
	click(5, sidebarTop+3)
	if sections[mm.(Model).section].name != "Your apps" {
		t.Fatalf("clicked row 4, got %s", sections[mm.(Model).section].name)
	}
	m = mm.(Model)
	m.say("hello")
	m.chat.focused = false
	mm = m
	click(60, m.height-3) // inside the chat drawer
	if !mm.(Model).chat.focused {
		t.Fatal("clicking the chat drawer didn't focus it")
	}
}

func samplePreview() *update.Preview {
	return &update.Preview{Upgrade: []update.Change{{Name: "gh", Old: "2.102.0-1.1", New: "2.106.0-1.1"}}}
}

func TestChatShowsTheAIThinking(t *testing.T) {
	m := fakeModel(t, aiWatch)
	m, _ = ask(t, m, "say", map[string]string{"text": "Hi"})
	m = typeAndSend(t, m, "check bitwarden")
	if !strings.Contains(plain(m.chatView(100)), "waiting for the AI to read it") {
		t.Fatalf("no sign the reply waits for the agent:\n%s", plain(m.chatView(100)))
	}
	msg, reply := listenMsg(1)
	var mm tea.Model = m
	mm, _ = mm.Update(msg)
	<-reply
	if v := plain(mm.(Model).chatView(100)); !strings.Contains(v, "the AI is thinking") || !mm.(Model).busy() {
		t.Fatalf("no thinking sign after the agent took the reply:\n%s", v)
	}
	m, _ = ask(t, mm.(Model), "say", map[string]string{"text": "It's fine"})
	if strings.Contains(plain(m.chatView(100)), "thinking") {
		t.Fatal("still thinking after the AI answered")
	}
}

func reportWithRemoval(t *testing.T, mode aiMode) Model {
	m := fakeModel(t, mode)
	var mm tea.Model = m
	mm, _ = mm.Update(dryRunMsg{preview: &update.Preview{Remove: []update.Change{{Name: "gh", New: "2.102.0-1.1"}}}})
	return mm.(Model)
}

func TestKeepAPackageFromTheReport(t *testing.T) {
	m := reportWithRemoval(t, aiOff)
	var mm tea.Model = m
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")})
	m = mm.(Model)
	if m.picker == nil || len(m.picker.items) != 1 || m.picker.items[0].name != "gh" || m.picker.items[0].locked {
		t.Fatalf("picker %+v", m.picker)
	}
	mm, cmd := mm.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = mm.(Model)
	if m.pending == nil || m.pending.lock != "gh" || m.pending.unlock || cmd == nil {
		t.Fatalf("pending %+v", m.pending)
	}
	// sudo needs the password: the person's screen says what it's for
	mm, _ = mm.Update(sudoCheckedMsg{needsPassword: true})
	if v := plain(mm.(Model).screen()); !strings.Contains(v, "Keep gh") {
		t.Fatalf("password screen doesn't say what it's for:\n%s", v)
	}
	// Done: the report says so, and the package shows as locked
	mm, _ = mm.Update(lockDoneMsg{name: "gh"})
	mm, _ = mm.Update(locksMsg{locked: map[string]bool{"gh": true}})
	m = mm.(Model)
	if !strings.Contains(m.lockNote, "kept gh") {
		t.Fatalf("note %q", m.lockNote)
	}
	for _, p := range m.inv.Packages {
		if p.Name == "gh" && !p.Locked {
			t.Fatal("gh isn't marked locked")
		}
	}
	// Now it's offered for release
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyEsc}) // close the password-free picker state, if any
	m = mm.(Model)
	m.picker = m.newPicker()
	if len(m.picker.items) != 1 || !m.picker.items[0].locked {
		t.Fatalf("locked package not offered for release: %+v", m.picker.items)
	}
}

func TestAILocksThroughThePersonsPassword(t *testing.T) {
	m := reportWithRemoval(t, aiWatch)
	if _, r := ask(t, m, "lock", map[string]string{"package": "gh"}); !strings.Contains(r.Error, "not drive") {
		t.Fatalf("watch mode locked: %+v", r)
	}
	m.ai = aiDrive
	if _, r := ask(t, m, "unlock", map[string]string{"package": "gh"}); !strings.Contains(r.Error, "isn't locked") {
		t.Fatalf("unlocking an unlocked package: %+v", r)
	}
	m, r := ask(t, m, "lock", map[string]string{"package": "gh"})
	if r.Error != "" || m.pending == nil || m.pending.lock != "gh" {
		t.Fatalf("lock: %+v, pending %+v", r, m.pending)
	}
	var mm tea.Model = m
	mm, _ = mm.Update(sudoCheckedMsg{needsPassword: true})
	_, r = ask(t, mm.(Model), "state", nil)
	if !strings.Contains(string(r.Result), `"screen":"password"`) {
		t.Fatalf("state %s", r.Result)
	}
}

func TestImportantEventsWakeTheAgent(t *testing.T) {
	m := fakeModel(t, aiWatch)
	msg, reply := listenMsg(1)
	var mm tea.Model = m
	mm, _ = mm.Update(msg) // the agent listens; nothing yet
	// The person runs the dry run, which finishes with an app of theirs being removed
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("l")})
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyEnter})
	got := <-reply
	if !strings.Contains(string(got.Result), `"status":"event"`) || !strings.Contains(string(got.Result), "the person started DUP --dry-run") {
		t.Fatalf("start: %s", got.Result)
	}
	mm, _ = mm.Update(dryRunMsg{preview: &update.Preview{Remove: []update.Change{{Name: "gh"}}}})
	msg, reply = listenMsg(2)
	mm, _ = mm.Update(msg)
	got = <-reply
	if !strings.Contains(string(got.Result), "1 warning to look at") || !strings.Contains(string(got.Result), "kalango_report") {
		t.Fatalf("finish: %s", got.Result)
	}
	// The report's watch-out tells the agent why
	_, r := ask(t, mm.(Model), "report", nil)
	if !strings.Contains(string(r.Result), `"package":"gh"`) || !strings.Contains(string(r.Result), "removes an app you installed yourself") {
		t.Fatalf("report: %s", r.Result)
	}
}

func TestNoEventsWhenAIIsOff(t *testing.T) {
	m := fakeModel(t, aiOff)
	m.notify("something", "")
	if len(m.chat.events) != 0 {
		t.Fatal("events queued with AI access off")
	}
}

func TestUpdateOnlyAfterAFreshDryRun(t *testing.T) {
	m := fakeModel(t, aiDrive)
	if _, r := ask(t, m, "run", map[string]string{"action": "update"}); !strings.Contains(r.Error, "Run DUP --dry-run first") {
		t.Fatalf("updated without a dry run: %+v", r)
	}
	m = reportWithRemoval(t, aiDrive)
	// Locks changed after the dry run: review again first
	m.locksChanged = time.Now().Add(time.Second)
	if _, r := ask(t, m, "run", map[string]string{"action": "update"}); !strings.Contains(r.Error, "Locks changed") {
		t.Fatalf("updated after locks changed: %+v", r)
	}
	m.locksChanged = time.Time{}
	m.lastPreviewAt = time.Now().Add(-2 * time.Hour)
	if _, r := ask(t, m, "run", map[string]string{"action": "update"}); !strings.Contains(r.Error, "over an hour old") {
		t.Fatalf("updated from an old dry run: %+v", r)
	}
	m.lastPreviewAt = time.Now()
	m, r := ask(t, m, "run", map[string]string{"action": "update"})
	if r.Error != "" || m.pending != nil || m.plan == nil || m.plan.key != updateAll.key {
		t.Fatalf("the AI's update didn't wait for the person: %+v, pending %+v", r, m.pending)
	}
	if v := plain(m.screen()); !strings.Contains(v, "The AI asks to install this update") {
		t.Fatalf("plan:\n%s", v)
	}
	// Even when sudo remembers the password, nothing starts before the person's enter
	var mm tea.Model = m
	if mm, _ = mm.Update(sudoCheckedMsg{needsPassword: false}); mm.(Model).running != nil {
		t.Fatal("the update started without the person's enter")
	}
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m = mm.(Model); m.pending == nil || !m.pending.dup || !m.dupConfirmed {
		t.Fatalf("enter didn't start it: %+v", m.pending)
	}
	// The password screen shows what the person agrees to, warnings included
	mm, _ = mm.Update(sudoCheckedMsg{needsPassword: true})
	v := plain(mm.(Model).screen())
	for _, want := range []string{"DUP", "1 change", "✗ gh · removes an app you installed yourself"} {
		if !strings.Contains(v, want) {
			t.Fatalf("password screen misses %q:\n%s", want, v)
		}
	}
}

func TestUpdateFromTheReport(t *testing.T) {
	m := reportWithRemoval(t, aiOff)
	var mm tea.Model = m
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("u")})
	m = mm.(Model)
	if m.plan == nil || m.plan.key != updateAll.key {
		t.Fatalf("u didn't open the update: %+v", m.plan)
	}
	if v := plain(m.screen()); !strings.Contains(v, "From the dry run at") || !strings.Contains(v, "enter to update") {
		t.Fatalf("plan:\n%s", v)
	}
	mm, cmd := mm.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m = mm.(Model); m.pending == nil || !m.pending.dup || cmd == nil {
		t.Fatalf("enter didn't start the update: %+v", m.pending)
	}
}

func TestRunningUpdateCantBeCancelled(t *testing.T) {
	m := reportWithRemoval(t, aiWatch)
	m.report = nil
	cancelled := false
	m.running = &running{label: "DUP", dup: true, log: "/tmp/x", percent: 40, step: "(400/1000) Installing: vim", started: time.Now(), cancel: func() { cancelled = true }}
	var mm tea.Model = m
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyEsc})
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cancelled || mm.(Model).running == nil {
		t.Fatal("the running update was stopped")
	}
	if v := plain(mm.(Model).View()); !strings.Contains(v, "can't be stopped halfway") || !strings.Contains(v, "(400/1000) Installing: vim") {
		t.Fatalf("view:\n%s", v)
	}
	// It finishes: the report says so, the dry run is used up, a listening agent hears
	m = mm.(Model)
	m.dupPreview = m.lastPreview
	mm = m
	mm, _ = mm.Update(dupDoneMsg{result: &update.Result{OK: true, Reboot: true, Took: 3 * time.Minute}, log: "/tmp/x"})
	m = mm.(Model)
	v := plain(m.reportText)
	if !strings.Contains(v, "the update is installed") || !strings.Contains(v, "Restart the computer") || m.lastPreview != nil {
		t.Fatalf("report:\n%s", v)
	}
	if len(m.chat.events) == 0 || !strings.Contains(m.chat.events[len(m.chat.events)-1].What, "finished DUP") {
		t.Fatalf("events %+v", m.chat.events)
	}
}

func TestInstallFromSearch(t *testing.T) {
	m := fakeModel(t, aiOff)
	m.openSection(3) // Your apps
	var mm tea.Model = m
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("i")})
	m = mm.(Model)
	if m.finder == nil || !m.packagesLoading {
		t.Fatalf("i didn't open the search: %+v", m.finder)
	}
	mm, _ = mm.Update(packagesMsg{all: []update.Found{{Name: "krohnkite", Summary: "A dynamic tiling extension for KWin 6"}, {Name: "kronometer"}, {Name: "gh", Installed: true}}})
	// Results as you type, no enter: t and k go into the box, not to the chat or the list
	for _, r := range "tk" {
		mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if m = mm.(Model); m.finder.input.Value() != "tk" || m.chat.focused {
		t.Fatalf("typing: %q, chat %v", m.finder.input.Value(), m.chat.focused)
	}
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	for _, r := range "kron" {
		mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m = mm.(Model)
	if v := plain(m.screen()); !strings.Contains(v, "kronometer") || !strings.Contains(v, "krohnkite  A dynamic tiling") {
		t.Fatalf("results:\n%s", v)
	}
	// kronometer starts with kron, so it's first: ↓ to krohnkite
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyDown})
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyEnter})
	mm, _ = mm.Update(offersMsg{name: "krohnkite", offers: []update.Offer{{Version: "0.9.10.0-1.1", Repo: "Main Repository (OSS)"}}})
	if v := plain(mm.(Model).screen()); !strings.Contains(v, "0.9.10.0-1.1") || !strings.Contains(v, "enter to install") {
		t.Fatalf("package:\n%s", v)
	}
	mm, cmd := mm.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m = mm.(Model); m.pending == nil || strings.Join(m.pending.install, ",") != "krohnkite" || !m.installConfirmed || cmd == nil {
		t.Fatalf("enter didn't start installing: %+v", m.pending)
	}
	if mm, _ = mm.Update(sudoCheckedMsg{needsPassword: true}); !strings.Contains(plain(mm.(Model).screen()), "Install krohnkite") {
		t.Fatal("the password screen doesn't say what it's for")
	}
	// Done: the report names what came along
	mm, _ = mm.Update(installDoneMsg{names: []string{"krohnkite"}, log: "/tmp/x", result: &update.Result{OK: true, Changes: &update.Preview{Install: []update.Change{{Name: "krohnkite"}, {Name: "p7zip"}}}}})
	v := plain(mm.(Model).reportText)
	if !strings.Contains(v, "✓ krohnkite is installed") || !strings.Contains(v, "Also installed") || !strings.Contains(v, "p7zip") {
		t.Fatalf("report:\n%s", v)
	}
}

func TestAIInstallsSeveralWithOneEnter(t *testing.T) {
	m := fakeModel(t, aiWatch)
	if _, r := ask(t, m, "install", map[string][]string{"packages": {"krohnkite"}}); !strings.Contains(r.Error, "not drive") {
		t.Fatalf("watch mode installed: %+v", r)
	}
	m.ai = aiDrive
	m.packages = []update.Found{{Name: "jetbrains-mono-fonts", Summary: "Typeface for developers"}, {Name: "fira-code-fonts"}, {Name: "hack-fonts", Installed: true}}
	m.reposAt = time.Now() // fresh lists: unknown packages are just skipped
	// Nothing left to install: the agent hears it at once, nothing waits
	if _, r := ask(t, m, "install", map[string][]string{"packages": {"hack-fonts"}}); !strings.Contains(r.Error, "nothing to install") {
		t.Fatalf("all skipped: %+v", r)
	}
	m, r := ask(t, m, "install", map[string][]string{"packages": {"jetbrains-mono-fonts", "fira-code-fonts", "hack-fonts", "nope"}})
	if r.Error != "" || m.batch == nil || len(m.batch.install) != 2 {
		t.Fatalf("install: %+v, batch %+v", r, m.batch)
	}
	v := plain(m.screen())
	for _, want := range []string{"Install 2 packages", "jetbrains-mono-fonts  Typeface for developers", "already installed, skipped: hack-fonts", "not in the package lists, skipped: nope", "enter to install all 2"} {
		if !strings.Contains(v, want) {
			t.Fatalf("screen misses %q:\n%s", want, v)
		}
	}
	// A stray sudo answer can't install them; the person's one enter does, all together
	var mm tea.Model = m
	if mm, _ = mm.Update(sudoCheckedMsg{needsPassword: false}); mm.(Model).running != nil {
		t.Fatal("installed without the person's enter")
	}
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m = mm.(Model); m.pending == nil || strings.Join(m.pending.install, ",") != "jetbrains-mono-fonts,fira-code-fonts" || !m.installConfirmed {
		t.Fatalf("enter: %+v", m.pending)
	}
}

func TestAIInstallWaitsForThePackageList(t *testing.T) {
	m := fakeModel(t, aiDrive)
	m, r := ask(t, m, "install", map[string][]string{"packages": {"krohnkite"}})
	if r.Error != "" || m.batch == nil || m.batch.ready || !m.packagesLoading {
		t.Fatalf("install: %+v", r)
	}
	var mm tea.Model = m
	mm, _ = mm.Update(packagesMsg{all: []update.Found{{Name: "krohnkite", Installed: true}}})
	// Already installed: closed, and a listening agent is told
	if m = mm.(Model); m.batch != nil || len(m.chat.events) == 0 || !strings.Contains(m.chat.events[len(m.chat.events)-1].What, "already installed: krohnkite") {
		t.Fatalf("batch %+v, events %+v", m.batch, m.chat.events)
	}
}

func TestRefreshFindsANewPackage(t *testing.T) {
	m := fakeModel(t, aiDrive)
	m.packages = []update.Found{{Name: "krohnkite"}}
	m.reposAt = time.Now().Add(-10 * time.Minute) // however recent, the package may be newer
	// The agent asks for a package newer than the lists: the list stays open for a refresh
	m, r := ask(t, m, "install", map[string][]string{"packages": {"kalango-wallpapers"}})
	if r.Error != "" || m.batch == nil {
		t.Fatalf("install: %+v, batch %+v", r, m.batch)
	}
	v := plain(m.screen())
	for _, want := range []string{"not in the package lists, skipped: kalango-wallpapers", "Package lists from 10 min ago", "ctrl+r to refresh and look again"} {
		if !strings.Contains(v, want) {
			t.Fatalf("screen misses %q:\n%s", want, v)
		}
	}
	var mm tea.Model = m
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	if m = mm.(Model); m.pending == nil || !m.pending.refresh {
		t.Fatalf("ctrl+r: %+v", m.pending)
	}
	mm, _ = mm.Update(sudoCheckedMsg{needsPassword: true})
	if !strings.Contains(plain(mm.(Model).screen()), "Refresh repositories") {
		t.Fatal("the password screen doesn't say what it's for")
	}
	// Refreshed: the list is read again, and now the package is there
	m = mm.(Model)
	m.password = nil
	m.running = &running{refresh: true, cancel: func() {}}
	mm = m
	mm, _ = mm.Update(dryRunEventMsg{update.Event{Done: true}})
	if m = mm.(Model); m.packages != nil || m.batch == nil || m.batch.ready || !m.packagesLoading {
		t.Fatalf("after refresh: packages %v, batch %+v", m.packages, m.batch)
	}
	mm, _ = mm.Update(reposAgeMsg{at: time.Now()})
	mm, _ = mm.Update(packagesMsg{all: []update.Found{{Name: "kalango-wallpapers", Summary: "Wallpapers of kalango"}}})
	if v := plain(mm.(Model).screen()); !strings.Contains(v, "kalango-wallpapers  Wallpapers of kalango") || !strings.Contains(v, "enter to install it") {
		t.Fatalf("after refresh:\n%s", v)
	}
}

func TestSearchSaysHowOldTheListsAre(t *testing.T) {
	m := fakeModel(t, aiOff)
	m.packages = []update.Found{{Name: "krohnkite"}}
	m.openFinder("")
	m.reposAt = time.Now().Add(-50 * time.Hour)
	if v := plain(m.screen()); !strings.Contains(v, "Package lists from 2 days ago · ctrl+r to refresh: newer packages may be missing") {
		t.Fatalf("screen:\n%s", v)
	}
}

func TestOneRefreshKey(t *testing.T) {
	m := fakeModel(t, aiOff)
	var mm tea.Model = m
	if mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")}); mm.(Model).refreshing {
		t.Fatal("r still refreshes")
	}
	if mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyCtrlR}); !mm.(Model).refreshing {
		t.Fatal("ctrl+r doesn't refresh the main screen")
	}
}

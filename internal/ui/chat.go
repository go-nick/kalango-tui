package ui

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/go-nick/kalango-tui/internal/control"
)

// The chat lets the agent connected through MCP talk with the person while it
// drives. kalango is not an AI: it shows the agent's messages and hands the
// person's replies back. The conversation lives in the agent's own session.

const chatHeight = 10 // the chat drawer, borders included

type chatMessage struct {
	Time time.Time `json:"time"`
	Who  string    `json:"who"` // "AI" or "you"
	Text string    `json:"text"`
}

// chatEvent is something important an agent should know without the person
// writing: a dry run finished, a lock changed, something failed.
type chatEvent struct {
	Time time.Time `json:"time"`
	What string    `json:"what"`
	Next string    `json:"next,omitempty"` // what the agent can do about it
}

const keepEvents = 20

// notify queues an important event for the agent, and hands it over at once if
// it's listening. Only when an AI may at least watch.
func (m *Model) notify(what, next string) {
	if m.ai == aiOff {
		return
	}
	m.chat.events = append(m.chat.events, chatEvent{time.Now(), what, next})
	if len(m.chat.events) > keepEvents {
		m.chat.events = m.chat.events[len(m.chat.events)-keepEvents:]
	}
	m.answerListener()
}

// listener is an agent waiting for the person's reply, until a moment before its
// request gives up, so a late reply waits for the next one instead of being lost.
type listener struct {
	id    int
	reply chan control.Response
	until time.Time
}

type chat struct {
	visible  bool
	focused  bool
	closed   bool // the person ended the chat with /done
	messages []chatMessage
	unsent   []chatMessage // replies the agent hasn't collected yet
	events   []chatEvent   // important things that happened, not yet collected
	waiting  *listener
	// thinkingSince is when the agent collected the person's reply and hasn't
	// answered yet: kalango shows it's working on it, so the wait never looks broken
	thinkingSince time.Time
	input         textinput.Model
}

func newChatInput() textinput.Model {
	in := textinput.New()
	in.Prompt = "› "
	in.PromptStyle = keyStyle
	in.Placeholder = "reply to the AI; /done ends the chat"
	in.Cursor.Style = lipgloss.NewStyle().Foreground(neon)
	in.CharLimit = 2000
	return in
}

// listenWindow is how long an agent's listen request waits for a reply. The socket
// gives up a little later (ListenWait) and answers "still waiting"; the agent then
// simply asks again. A reply that arrives in between waits for that next request.
const (
	listenWindow = 50 * time.Second
	ListenWait   = 55 * time.Second
)

// say shows a message from the agent and opens the chat, ready for a reply.
func (m *Model) say(text string) {
	m.chat.messages = append(m.chat.messages, chatMessage{time.Now(), "AI", text})
	m.chat.closed = false
	m.chat.thinkingSince = time.Time{}
	if !m.chat.visible {
		m.chat.visible = true
		m.resize()
	}
	if m.password == nil && m.consent == false {
		m.chat.focused = true
		m.chat.input.Focus()
	}
}

// submit sends what the person typed to the agent: right away if it's listening,
// otherwise when it next listens.
func (m *Model) submit() {
	text := strings.TrimSpace(m.chat.input.Value())
	m.chat.input.SetValue("")
	if text == "" {
		return
	}
	if text == "/done" {
		m.chat.closed = true
		m.chat.focused = false
		m.chat.input.Blur()
		m.chat.messages = append(m.chat.messages, chatMessage{time.Now(), "you", "(ended the chat)"})
		m.answerListener()
		return
	}
	msg := chatMessage{time.Now(), "you", text}
	m.chat.messages = append(m.chat.messages, msg)
	m.chat.unsent = append(m.chat.unsent, msg)
	m.answerListener()
}

// answerListener hands waiting replies, or the end of the chat, to a listening
// agent whose request is still open.
func (m *Model) answerListener() {
	l := m.chat.waiting
	if l == nil || time.Now().After(l.until) {
		m.chat.waiting = nil
		return
	}
	if !m.handOver(l.id, l.reply) {
		return
	}
	m.chat.waiting = nil
}

// handOver gives a listening agent whatever is waiting: the end of the chat, the
// person's replies, important events. It reports whether there was anything.
func (m *Model) handOver(id int, reply chan control.Response) bool {
	switch {
	case m.chat.closed:
		reply <- listenAnswer(id, "closed", nil, nil)
	case len(m.chat.unsent) > 0:
		reply <- listenAnswer(id, "replied", m.chat.unsent, m.chat.events)
		m.chat.thinkingSince = time.Now()
		m.chat.unsent, m.chat.events = nil, nil
	case len(m.chat.events) > 0:
		reply <- listenAnswer(id, "event", nil, m.chat.events)
		m.chat.events = nil
	default:
		return false
	}
	return true
}

func listenAnswer(id int, status string, msgs []chatMessage, events []chatEvent) control.Response {
	if msgs == nil {
		msgs = []chatMessage{}
	}
	if events == nil {
		events = []chatEvent{}
	}
	out, _ := json.Marshal(struct {
		Status   string        `json:"status"`
		Messages []chatMessage `json:"messages"`
		Events   []chatEvent   `json:"events"`
	}{status, msgs, events})
	return control.Response{ID: id, Result: out}
}

// listen answers an agent's listen request now if it can, or keeps it waiting for
// the person. It reports whether the request was answered.
func (m *Model) listen(msg ControlMsg) bool {
	if m.handOver(msg.Req.ID, msg.Reply) {
		return true
	}
	m.chat.waiting = &listener{msg.Req.ID, msg.Reply, time.Now().Add(listenWindow)}
	return false
}

// chatKey handles a key while the person is typing in the chat.
func (m Model) chatKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.chat.focused = false
		m.chat.input.Blur()
		return m, nil
	case "enter":
		m.submit()
		// Keep the "sent" and "thinking" spinner turning
		return m, m.spinner.Tick
	}
	var cmd tea.Cmd
	m.chat.input, cmd = m.chat.input.Update(msg)
	return m, cmd
}

// toggleChat opens the chat to type in, or hides it when it's empty.
func (m *Model) toggleChat() tea.Cmd {
	if m.chat.visible && m.chat.focused {
		m.chat.focused = false
		m.chat.input.Blur()
		return nil
	}
	if !m.chat.visible {
		m.chat.visible = true
		m.resize()
	}
	m.chat.focused = true
	return m.chat.input.Focus()
}

// chatView draws the chat drawer: the latest messages, then the input line.
func (m Model) chatView(width int) string {
	inner := width - 4
	var lines []string
	for _, c := range m.chat.messages {
		who := updateStyle.Bold(true).Render("AI  ")
		if c.Who == "you" {
			who = keyStyle.Render("you ")
		}
		text := valueStyle.Width(inner - 4).Render(c.Text)
		lines = append(lines, lipgloss.JoinHorizontal(lipgloss.Top, who, text))
	}
	if len(lines) == 0 {
		lines = append(lines, helpStyle.Render("No messages yet. When an AI is connected, it can talk with you here."))
	}
	// Keep the newest messages that fit above the input line
	body := strings.Join(lines, "\n")
	all := strings.Split(body, "\n")
	room := chatHeight - 4
	if len(all) > room {
		all = all[len(all)-room:]
	}
	status := ""
	switch {
	case m.chat.closed:
		status = helpStyle.Render("chat ended · t to reply again")
	case !m.chat.thinkingSince.IsZero():
		// The agent has the reply and is working on its answer
		status = updateStyle.Render(m.spinner.View()+" the AI is thinking") + helpStyle.Render(" · "+time.Since(m.chat.thinkingSince).Truncate(time.Second).String())
	case len(m.chat.unsent) > 0:
		// Sent, but the agent hasn't picked it up yet
		status = helpStyle.Render(m.spinner.View() + " sent · waiting for the AI to read it")
	case m.chat.waiting != nil && time.Now().Before(m.chat.waiting.until):
		status = helpStyle.Render("the AI is waiting for your reply")
	}
	input := m.chat.input.View()
	if !m.chat.focused {
		input = helpStyle.Render("t to reply")
	}
	content := strings.Join(all, "\n") + "\n" + input
	if status != "" {
		content += "  " + status
	}
	return paneStyle.BorderForeground(m.paneBorder(m.chat.focused)).Width(width).Height(chatHeight - 2).MaxHeight(chatHeight).Render(content)
}

// chatPending is true while a reply waits for the agent, or the agent thinks.
func (m Model) chatPending() bool {
	return !m.chat.thinkingSince.IsZero() || len(m.chat.unsent) > 0
}

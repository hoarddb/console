package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/hoarddb/hoarddb-go/ring"
)

const (
	// dialTimeout leaves room for the server's login rate-limit delay, which grows
	// with repeated failed attempts and can make a short timeout look like a
	// dropped connection.
	dialTimeout = 60 * time.Second
	inputWidth  = 48
	labelWidth  = 13
)

var labels = []string{"Address", "User", "Password", "Fingerprint", "Database"}

func newInput(placeholder, value string, password bool) textinput.Model {
	t := textinput.New()
	t.Placeholder = placeholder
	t.CharLimit = 512
	t.Width = inputWidth
	if password {
		t.EchoMode = textinput.EchoPassword
		t.EchoCharacter = '•'
	}
	if value != "" {
		t.SetValue(value)
	}
	return styledInput(t)
}

// Focus order on the connect screen: the text inputs, the Insecure and known
// servers toggles, then the Submit and Cancel buttons.
func (m model) toggleIndex() int { return len(m.inputs) }
func (m model) knownIndex() int  { return len(m.inputs) + 1 }
func (m model) submitIndex() int { return len(m.inputs) + 2 }
func (m model) cancelIndex() int { return len(m.inputs) + 3 }
func (m model) focusCount() int  { return len(m.inputs) + 4 }

func (m *model) setFocus(next int) tea.Cmd {
	if next < 0 {
		next = m.focusCount() - 1
	}
	if next >= m.focusCount() {
		next = 0
	}
	m.focus = next
	for i := range m.inputs {
		if i == m.focus {
			continue
		}
		m.inputs[i].Blur()
	}
	if m.focus < len(m.inputs) {
		return m.inputs[m.focus].Focus()
	}
	return nil
}

type dialResultMsg struct {
	client    *ring.Client
	databases []ring.DatabaseSummary
	warning   string
	err       error
}

type databasesMsg struct {
	databases []ring.DatabaseSummary
	err       error
}

func dialCmd(addr, user, password, fingerprint string, insecure, useKnown bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
		defer cancel()

		opts := ring.Options{
			Addr:        addr,
			User:        user,
			Password:    password,
			Fingerprint: fingerprint,
			Insecure:    insecure,
		}
		if useKnown {
			home, err := os.UserHomeDir()
			if err != nil {
				return dialResultMsg{err: fmt.Errorf("cannot locate ~/.hoarddb/known_servers: %w", err)}
			}
			opts.KnownServers = filepath.Join(home, ".hoarddb", "known_servers")
		}
		client, err := ring.Dial(ctx, opts)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "i/o timeout") {
				err = fmt.Errorf("%w\n\nThe server did not answer the login in %s. After several failed logins a node delays them (more each time); wait a minute before retrying, and check the user name and password", err, dialTimeout)
			}
			return dialResultMsg{err: err}
		}

		// The driver connects to a node; the databases are listed on that same
		// connection so a requested one can be opened straight away.
		result := dialResultMsg{client: client}
		result.databases, err = listDatabaseSummaries(ctx, client)
		if err != nil {
			result.warning = "connected, but listing databases failed: " + err.Error()
		}
		return result
	}
}

// listDatabaseSummaries reads every page of ShowDatabases.
func listDatabaseSummaries(ctx context.Context, client *ring.Client) ([]ring.DatabaseSummary, error) {
	var databases []ring.DatabaseSummary
	var cursor []byte
	for {
		answer, err := client.ShowDatabases(ctx, ring.PageRequest{Limit: 100, Cursor: cursor})
		if err != nil {
			return databases, err
		}
		databases = append(databases, answer.Databases...)
		if !answer.More {
			return databases, nil
		}
		cursor = answer.Cursor
	}
}

func listDatabasesCmd(client *ring.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()

		databases, err := listDatabaseSummaries(ctx, client)
		return databasesMsg{databases: databases, err: err}
	}
}

func (m model) updateConnect(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.connecting {
		return m, nil
	}

	switch msg.Type {
	case tea.KeyTab, tea.KeyDown:
		return m, m.setFocus(m.focus + 1)
	case tea.KeyShiftTab, tea.KeyUp:
		return m, m.setFocus(m.focus - 1)
	case tea.KeyEnter:
		// Enter moves down through the controls; only the Submit button
		// starts a login attempt.
		switch {
		case m.focus == m.submitIndex():
			return m.submit()
		case m.focus == m.cancelIndex():
			return m, tea.Quit
		default:
			return m, m.setFocus(m.focus + 1)
		}
	}

	// Escape activates Cancel from anywhere on the dialog.
	if msg.String() == "esc" {
		return m, tea.Quit
	}

	// The toggle rows have no text input; Space flips them and other keys are swallowed.
	if m.focus == m.toggleIndex() {
		if msg.Type == tea.KeySpace || msg.String() == " " {
			m.insecure = !m.insecure
		}
		return m, nil
	}
	if m.focus == m.knownIndex() {
		if msg.Type == tea.KeySpace || msg.String() == " " {
			m.useKnown = !m.useKnown
		}
		return m, nil
	}

	// The buttons take no text.
	if m.focus >= m.submitIndex() {
		return m, nil
	}

	var cmd tea.Cmd
	m.inputs[m.focus], cmd = m.inputs[m.focus].Update(msg)
	return m, cmd
}

func (m model) submit() (tea.Model, tea.Cmd) {
	addr := strings.TrimSpace(m.inputs[0].Value())
	user := strings.TrimSpace(m.inputs[1].Value())
	password := m.inputs[2].Value()
	fingerprint := strings.TrimSpace(m.inputs[3].Value())

	switch {
	case addr == "":
		m.errMsg = "Address is required (host:port of the node's TCP listener)."
		return m, nil
	case user == "":
		m.errMsg = "User is required."
		return m, nil
	case password == "":
		m.errMsg = "Password is required."
		return m, nil
	case fingerprint == "" && !m.insecure && !m.useKnown:
		m.errMsg = "Fingerprint is required. Paste the SHA256:... value the server printed, or enable Insecure (local server) or Known servers (~/.hoarddb/known_servers)."
		return m, nil
	}

	m.errMsg = ""
	m.connecting = true
	return m, tea.Batch(dialCmd(addr, user, password, fingerprint, m.insecure, m.useKnown), m.spinner.Tick)
}

// renderButton draws one of the connect screen's buttons: the focused one is
// filled with the accent colour, or inverted when the theme has no colours.
func renderButton(label string, focused, disabled bool) string {
	if disabled {
		return dimStyle.Padding(0, 1).Render(label)
	}
	if focused && cliAccent == "" {
		return lipgloss.NewStyle().Bold(true).Reverse(true).Padding(0, 1).Render(label)
	}
	if focused {
		return lipgloss.NewStyle().Bold(true).
			Foreground(lipgloss.Color("#1c1b18")).
			Background(lipgloss.Color(cliAccent)).
			Padding(0, 1).Render(label)
	}
	return whiteStyle.Padding(0, 1).Render(label)
}

// viewConnect is the standalone login window: a centred dialog with its own
// title and help line, without the application's top and bottom menu bars.
func (m model) viewConnect() string {
	help := "Tab/↑/↓ move · Space toggle · Enter next field or button · Esc cancel · Ctrl+C quit"
	if m.connecting {
		help = "Waiting for the node... Ctrl+C quit"
	}

	var b strings.Builder
	b.WriteString(brandStyle.Render("["))
	b.WriteString(titleStyle.Render("h"))
	b.WriteString(brandStyle.Render("]oard"))
	b.WriteString(titleStyle.Render("DB"))
	b.WriteString(" ")
	b.WriteString(titleStyle.Render("console"))
	b.WriteString("\n")
	b.WriteString(dimStyle.Render("Connect to a node; optionally name a database to open directly"))
	b.WriteString("\n\n")

	for i, input := range m.inputs {
		style := labelStyle
		if m.focus == i && !m.connecting {
			style = focusStyle
		}
		b.WriteString(lipgloss.NewStyle().Width(labelWidth).Inherit(style).Render(labels[i]))
		b.WriteString(" ")
		b.WriteString(input.View())
		b.WriteString("\n")
	}

	toggleStyle := labelStyle
	if m.focus == m.toggleIndex() && !m.connecting {
		toggleStyle = focusStyle
	}
	check := "[ ]"
	if m.insecure {
		check = "[x]"
	}
	b.WriteString(lipgloss.NewStyle().Width(labelWidth).Inherit(toggleStyle).Render("Trust"))
	b.WriteString(" ")
	b.WriteString(textStyle.Render(check))
	b.WriteString(" ")
	b.WriteString(dimStyle.Render("Insecure (skip TLS verification; local development only)"))
	b.WriteString("\n")

	knownStyle := labelStyle
	if m.focus == m.knownIndex() && !m.connecting {
		knownStyle = focusStyle
	}
	knownCheck := "[ ]"
	if m.useKnown {
		knownCheck = "[x]"
	}
	b.WriteString(lipgloss.NewStyle().Width(labelWidth).Inherit(knownStyle).Render("Known"))
	b.WriteString(" ")
	b.WriteString(textStyle.Render(knownCheck))
	b.WriteString(" ")
	b.WriteString(dimStyle.Render("Use ~/.hoarddb/known_servers (the CLI's trusted servers file)"))
	b.WriteString("\n")

	if m.connecting {
		b.WriteString("\n")
		b.WriteString(m.spinner.View())
		b.WriteString(" Connecting to ")
		b.WriteString(strings.TrimSpace(m.inputs[0].Value()))
		b.WriteString("...\n")
	}

	if m.errMsg != "" {
		b.WriteString("\n")
		b.WriteString(errStyle.Render(wrap(m.errMsg, max(40, min(76, m.width-20)))))
		b.WriteString("\n")
	}

	// Buttons at the bottom of the dialog.
	b.WriteString("\n")
	b.WriteString(renderButton("Submit", m.focus == m.submitIndex(), m.connecting))
	b.WriteString("  ")
	b.WriteString(renderButton("Cancel", m.focus == m.cancelIndex(), m.connecting))
	b.WriteString("\n\n")
	b.WriteString(wrapHelpPlain(help, max(40, min(76, m.width-20))))

	return m.centre(boxStyle.Render(strings.TrimRight(b.String(), "\n")))
}

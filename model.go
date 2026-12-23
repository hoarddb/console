package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/hoarddb/hoarddb-go/ring"
)

type screen int

const (
	screenConnect screen = iota
	screenDatabases
	screenBuckets
	screenDocs
	screenStores
	screenUsers
	screenNode
)

type overlayKind int

const (
	overlayNone overlayKind = iota
	overlayHelp
	overlayInput
	overlayLogout
	overlayInfo
)

// writeIdleTimeout is how long write mode stays armed without a key press.
const writeIdleTimeout = 2 * time.Minute

type writeIdleMsg struct{}

type inputOverlay struct {
	title    string
	prompt   string
	guide    string
	value    string
	mask     bool
	onSubmit func(m model, value string) (tea.Model, tea.Cmd)
}

type model struct {
	screen        screen
	nav           int // counts view changes; see scopedMsg
	width, height int
	infoTitle     string
	infoBody      string

	// connect
	inputs     []textinput.Model
	focus      int
	insecure   bool
	useKnown   bool
	connecting bool
	errMsg     string
	spinner    spinner.Model

	client *ring.Client
	addr   string
	user   string
	note   string

	// databases
	databases     []ring.DatabaseSummary
	dbCursor      int
	dbInfo        ring.DatabaseDescription
	dbInfoFor     string
	dbInfoLoading bool

	// overlays and status
	overlay      overlayKind
	input        inputOverlay
	logoutFocus  int // 0 = Cancel, 1 = Log out
	busy         bool
	status       string
	errLine      string
	writeMode    bool // read-only by default; w toggles, with confirmation
	writeTouched time.Time

	// child screens
	buckets bucketsModel
	docs    docsModel
	stores  storesModel
	leases  map[storeRef][16]byte // active queue leases, kept while browsing
	users   usersModel
	node    nodeModel
}

func newModel() model {
	m := model{
		screen:  screenConnect,
		spinner: spinner.New(spinner.WithSpinner(spinner.Dot)),
		leases:  map[storeRef][16]byte{},
	}
	m.inputs = []textinput.Model{
		newInput("127.0.0.1:7433", envOr("HOARDDB_ADDR", defaultAddr), false),
		newInput("admin", envOr("HOARDDB_ROOT_USER", "admin"), false),
		newInput("password", "", true),
		newInput("SHA256:...", envOr("HOARDDB_FINGERPRINT", ""), false),
		newInput("optional: open this database", envOr("HOARDDB_DATABASE", ""), false),
	}
	m.inputs[0].Focus()
	return m
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func (m model) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, m.spinner.Tick)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case scopedMsg:
		if msg.nav == m.nav {
			return m.Update(msg.msg)
		}
		// The user has left the view that asked. A late listing is dropped; the
		// outcome of a write is still reported.
		if op, ok := msg.msg.(opResultMsg); ok {
			m.settle(op)
		}
		return m, nil

	case dialResultMsg:
		m.connecting = false
		if msg.err != nil {
			m.errMsg = msg.err.Error()
			return m, nil
		}
		m.client = msg.client
		m.addr = strings.TrimSpace(m.inputs[0].Value())
		m.user = strings.TrimSpace(m.inputs[1].Value())
		m.note = msg.warning
		m.errMsg = ""
		m.inputs[2].SetValue("")
		m.databases = msg.databases

		// A database named on the connect screen is opened directly; the
		// driver itself connects to the node and the database is chosen over
		// that connection.
		wanted := strings.TrimSpace(m.inputs[4].Value())
		if wanted != "" {
			for i, db := range msg.databases {
				if db.Name == wanted {
					m.dbCursor = i
					return m.openDatabase(wanted)
				}
			}
		}
		m.show(screenDatabases)
		next, cmd := m.selectDatabase(0)
		m = next.(model)
		if wanted != "" {
			m.errLine = fmt.Sprintf("database %q was not found on this node; pick one from the list below.", wanted)
		}
		return m, cmd

	case databasesMsg:
		m.busy = false
		if msg.err != nil {
			m.errLine = msg.err.Error()
			return m, nil
		}
		m.databases = msg.databases
		m.dbCursor = clampCursor(m.dbCursor, len(m.databases))
		m.dbInfo = ring.DatabaseDescription{}
		m.dbInfoFor = ""
		m.dbInfoLoading = false
		if len(m.databases) > 0 {
			return m.selectDatabase(m.dbCursor)
		}
		return m, nil

	case dbDescMsg:
		if m.dbInfoFor != msg.database {
			return m, nil // the selection moved on
		}
		m.dbInfoLoading = false
		if msg.err != nil {
			m.errLine = msg.err.Error()
			return m, nil
		}
		m.dbInfo = msg.desc
		return m, nil

	case bucketDescMsg:
		if m.buckets.infoFor != msg.bucket {
			return m, nil // the selection moved on
		}
		m.buckets.infoLoading = false
		if msg.err != nil {
			m.errLine = msg.err.Error()
			return m, nil
		}
		m.buckets.info = msg.info
		return m, nil

	case usersMsg:
		return m.handleUsersMsg(msg)

	case nodeMsg:
		return m.handleNodeMsg(msg)

	case bucketsMsg:
		return m.handleBucketsMsg(msg)

	case docsMsg:
		return m.handleDocsMsg(msg)

	case scanPage[ring.Entry]:
		return m.handleDocScanMsg(msg)

	case storesMsg:
		return m.handleStoresMsg(msg)

	case scanPage[storeElement]:
		return m.handleStoreScanMsg(msg)

	case writeIdleMsg:
		if !m.writeMode {
			return m, nil
		}
		if left := writeIdleTimeout - time.Since(m.writeTouched); left > 0 {
			return m, writeIdleTick(left)
		}
		m.writeMode = false
		m.status = "Write mode off after inactivity: read-only."
		return m, nil

	case opResultMsg:
		m.busy = false
		m.settle(msg)
		if msg.err != nil || msg.after == nil {
			return m, nil
		}
		return msg.after(m)

	case tea.KeyMsg:
		if msg.Type == tea.KeyCtrlC {
			m.closeClient()
			return m, tea.Quit
		}
		if m.writeMode {
			m.writeTouched = time.Now()
		}
		if m.overlay != overlayNone {
			return m.updateOverlay(msg)
		}
		if m.screen == screenConnect {
			return m.updateConnect(msg)
		}
		if m.screen == screenDatabases {
			return m.updateDatabases(msg)
		}
		return m.updateChild(msg)
	}
	return m, nil
}

func (m *model) closeClient() {
	if m.client != nil {
		_ = m.client.Close()
		m.client = nil
	}
}

// show switches to a view. Replies still on their way to the previous view are
// recognised as stale from here on.
func (m *model) show(next screen) {
	m.screen = next
	m.nav++
	m.busy = false
	m.errLine = ""
	m.status = ""
}

func writeIdleTick(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return writeIdleMsg{} })
}

// denyWrite is what a mutating key does in read-only mode: nothing is changed
// and the status line says how to enable writes.
func (m model) denyWrite() (tea.Model, tea.Cmd) {
	m.errLine = ""
	m.status = "Read-only mode: press w to enable write mode."
	return m, nil
}

// toggleWriteMode turns write mode off immediately, or asks for confirmation
// before turning it on. It is available on the list screens, not in forms.
func (m model) toggleWriteMode() (tea.Model, tea.Cmd) {
	if m.busy {
		return m, nil
	}
	if m.writeMode {
		m.writeMode = false
		m.writeTouched = time.Time{}
		m.errLine = ""
		m.status = "Write mode off: read-only."
		return m, nil
	}
	return m.openInput("Enable write mode",
		"Write mode allows inserting, editing and deleting documents, dropping buckets and changing store elements for this session. Type \"enable\" to confirm.",
		"", false,
		func(mm model, value string) (tea.Model, tea.Cmd) {
			if strings.TrimSpace(value) != "enable" {
				mm.errLine = `Write mode not enabled; still read-only. Type "enable" to confirm.`
				return mm, nil
			}
			mm.writeMode = true
			mm.writeTouched = time.Now()
			mm.errLine = ""
			mm.status = "Write mode enabled for this session."
			return mm, writeIdleTick(writeIdleTimeout)
		})
}

// askLogout opens the Log out confirmation pop-up instead of returning to the
// login screen straight away.
func (m model) askLogout() (tea.Model, tea.Cmd) {
	m.overlay = overlayLogout
	m.logoutFocus = 0 // Cancel is focused by default
	return m, nil
}

// logout closes the client and exits the application.
func (m model) logout() (tea.Model, tea.Cmd) {
	m.closeClient()
	m.overlay = overlayNone
	return m, tea.Quit
}

func (m model) updateOverlay(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.overlay == overlayLogout {
		switch msg.String() {
		case "esc", "n", "N":
			m.overlay = overlayNone
			return m, nil
		case "left", "right", "tab", "shift+tab":
			m.logoutFocus = 1 - m.logoutFocus
			return m, nil
		case "enter":
			if m.logoutFocus == 0 {
				m.overlay = overlayNone
				return m, nil
			}
			return m.logout()
		case "y", "Y":
			return m.logout()
		}
		return m, nil
	}
	if m.overlay == overlayInfo {
		m.overlay = overlayNone
		return m, nil
	}
	switch msg.String() {
	case "esc":
		m.overlay = overlayNone
		m.input.value = ""
		return m, nil
	case "ctrl+u":
		if m.overlay == overlayInput {
			m.input.value = ""
		}
		return m, nil
	case "enter":
		if m.overlay == overlayInput {
			value := m.input.value
			m.overlay = overlayNone
			m.input.value = ""
			if m.input.onSubmit == nil {
				return m, nil
			}
			return m.input.onSubmit(m, value)
		}
		m.overlay = overlayNone
		return m, nil
	case "?":
		if m.overlay == overlayHelp {
			m.overlay = overlayNone
			return m, nil
		}
	case "backspace":
		if m.overlay == overlayInput {
			r := []rune(m.input.value)
			if len(r) > 0 {
				m.input.value = string(r[:len(r)-1])
			}
		}
		return m, nil
	}
	// Bubble Tea reports a typed space as its own key type.
	if m.overlay == overlayInput && (msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace) {
		m.input.value += string(msg.Runes)
	}
	return m, nil
}

func (m model) openInput(title, prompt, initial string, mask bool, onSubmit func(model, string) (tea.Model, tea.Cmd)) (tea.Model, tea.Cmd) {
	return m.openInputWithGuide(title, prompt, "", initial, mask, onSubmit)
}

// openInputWithGuide opens a text prompt with a reference guide shown inside
// the dialog below the input, such as the role descriptions on role dialogs.
func (m model) openInputWithGuide(title, prompt, guide, initial string, mask bool, onSubmit func(model, string) (tea.Model, tea.Cmd)) (tea.Model, tea.Cmd) {
	m.overlay = overlayInput
	m.input = inputOverlay{title: title, prompt: prompt, guide: guide, value: initial, mask: mask, onSubmit: onSubmit}
	return m, nil
}

// promptStep is one question of a multi-step prompt. accept checks the trimmed
// answer and stores it where the caller wants it.
type promptStep struct {
	prompt  func() string
	initial string
	accept  func(value string) error
}

// ask puts the steps to the user one pop-up at a time, then calls done. A
// refused answer ends the sequence with its error on the status line.
func (m model) ask(title string, steps []promptStep, done func(model) (tea.Model, tea.Cmd)) (tea.Model, tea.Cmd) {
	if len(steps) == 0 {
		return done(m)
	}
	step := steps[0]
	return m.openInput(title, step.prompt(), step.initial, false, func(mm model, value string) (tea.Model, tea.Cmd) {
		if err := step.accept(strings.TrimSpace(value)); err != nil {
			mm.errLine = err.Error()
			return mm, nil
		}
		return mm.ask(title, steps[1:], done)
	})
}

// ---- databases screen ----

type dbDescMsg struct {
	database string
	desc     ring.DatabaseDescription
	err      error
}

func describeDatabaseCmd(client *ring.Client, database string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()
		desc, err := client.DescribeDatabase(ctx, database, ring.PageRequest{Limit: 100})
		return dbDescMsg{database: database, desc: desc, err: err}
	}
}

// selectDatabase moves the cursor to next and asks the node for that
// database's description.
func (m model) selectDatabase(next int) (tea.Model, tea.Cmd) {
	if len(m.databases) == 0 {
		return m, nil
	}
	next = clampCursor(next, len(m.databases))
	m.dbCursor = next
	name := m.databases[next].Name
	m.dbInfo = ring.DatabaseDescription{}
	m.dbInfoFor = name
	m.dbInfoLoading = true
	m.errLine = ""
	return m, m.scoped(describeDatabaseCmd(m.client, name))
}

// openDatabase enters the buckets screen of the named database.
func (m model) openDatabase(name string) (tea.Model, tea.Cmd) {
	m.show(screenBuckets)
	m.buckets = newBucketsModel(name)
	return m.reloadBuckets()
}

func (m model) reloadDatabases() (tea.Model, tea.Cmd) {
	m.busy = true
	return m, m.scoped(listDatabasesCmd(m.client))
}

// askNewDatabase collects a database's name and settings, then creates it.
func (m model) askNewDatabase() (tea.Model, tea.Cmd) {
	var (
		name, storage string
		rf            int32
		buffered      bool
	)
	steps := []promptStep{
		{
			prompt: func() string { return "Database name" },
			accept: func(value string) error {
				name = value
				if name == "" {
					return errors.New("database name is required")
				}
				return nil
			},
		},
		{
			prompt:  func() string { return fmt.Sprintf("Replication factor for %s (default 1)", name) },
			initial: "1",
			accept: func(value string) error {
				n, err := strconv.ParseInt(value, 10, 32)
				if err != nil || n < 1 {
					return errors.New("replication factor must be a whole number (1 or more)")
				}
				rf = int32(n)
				return nil
			},
		},
		{
			prompt: func() string { return fmt.Sprintf("Storage for %s: disk or memory (empty = disk)", name) },
			accept: func(value string) error {
				storage = strings.ToLower(value)
				switch storage {
				case "", "disk", "memory":
					return nil
				}
				return errors.New("storage must be disk or memory")
			},
		},
		{
			prompt: func() string {
				return fmt.Sprintf("Durability for %s: durable or buffered (buffered keeps one copy; empty = durable)", name)
			},
			accept: func(value string) error {
				switch strings.ToLower(value) {
				case "", "durable":
					return nil
				case "buffered":
					buffered = true
					return nil
				}
				return errors.New("durability must be durable or buffered")
			},
		},
	}
	client := m.client
	return m.ask("New database", steps, func(mm model) (tea.Model, tea.Cmd) {
		return mm.runWrite(func(ctx context.Context) (string, error) {
			var err error
			switch {
			case buffered:
				_, err = client.CreateDatabaseBuffered(ctx, name, rf, storage)
			case storage != "":
				_, err = client.CreateDatabaseWithStorage(ctx, name, rf, storage)
			default:
				_, err = client.CreateDatabase(ctx, name, rf)
			}
			return "created database " + name, err
		}, model.reloadDatabases)
	})
}

func (m model) updateDatabases(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.busy {
		return m, nil
	}
	if next, ok := navMove(msg.String(), m.dbCursor, len(m.databases), 10); ok {
		return m.selectDatabase(next)
	}
	switch msg.String() {
	case "up", "k":
		return m.selectDatabase(m.dbCursor - 1)
	case "down", "j":
		return m.selectDatabase(m.dbCursor + 1)
	case "r":
		m.errLine = ""
		m.status = ""
		return m.reloadDatabases()
	case "w", "W":
		return m.toggleWriteMode()
	case "n":
		if !m.writeMode {
			return m.denyWrite()
		}
		return m.askNewDatabase()
	case "u":
		m.show(screenUsers)
		m.users = usersModel{}
		return m.reloadUsers()
	case "i":
		m.show(screenNode)
		m.node = nodeModel{}
		return m.reloadNode()
	case "?":
		m.overlay = overlayHelp
	case "esc", "q":
		return m.askLogout()
	case "enter":
		if len(m.databases) == 0 {
			return m, nil
		}
		return m.openDatabase(m.databases[m.dbCursor].Name)
	}
	return m, nil
}

const databasesHelp = "↑/↓ move · Enter buckets · n new · u users · i node · r refresh · w write mode · ? help · Esc log out"

// databaseDetails renders the selected database's description into the data
// display screen.
func (m model) databaseDetails(innerWidth int) string {
	if m.dbInfoLoading {
		return m.spinner.View() + " loading database details..."
	}
	if m.dbInfoFor == "" {
		return ""
	}
	d := m.dbInfo
	var b strings.Builder
	b.WriteString(labelStyle.Render(truncate(d.Name, innerWidth)) + "\n")
	line := func(label, value string) {
		plain := label + ": "
		room := innerWidth - lipgloss.Width(plain)
		if room < 4 {
			room = 4
		}
		b.WriteString(dimStyle.Render(plain) + whiteStyle.Render(truncate(value, room)) + "\n")
	}
	line("id", fmt.Sprintf("%d", d.ID))
	line("replication factor", fmt.Sprintf("%d", d.RF))
	storage := d.Storage
	if storage == "" {
		storage = "disk"
	}
	line("storage", storage)
	durability := d.Durability
	if durability == "" {
		durability = "durable"
	}
	line("durability", durability)
	if d.CopiesTotal > 0 {
		line("copies ready", fmt.Sprintf("%d of %d", d.CopiesReady, d.CopiesTotal))
	}
	if d.MemoryBytes > 0 || d.MemoryCapBytes > 0 {
		mem := humanBytes(d.MemoryBytes) + " used"
		if d.MemoryCapBytes > 0 {
			mem += " of " + humanBytes(d.MemoryCapBytes)
		}
		line("memory", mem)
	}
	bucketsLabel := fmt.Sprintf("%d", len(d.Buckets))
	if d.More {
		bucketsLabel += " (more)"
	}
	line("buckets", bucketsLabel)
	for _, bucket := range d.Buckets {
		b.WriteString(textStyle.Render("  "+truncate(bucket.Name, max(4, innerWidth-2))) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m model) viewDatabases() string {
	header := renderTopBar("", "databases", fmt.Sprintf("%s  user=%s", m.addr, m.user), m.modeLabel(), m.width)
	footer := m.footer()
	bodyHeight := layoutBodyHeight(m.width, m.height, footer, databasesHelp)

	var body string
	switch {
	case len(m.databases) == 0:
		body = dimStyle.Render("No databases yet. Press n to create one, or r to refresh.")
	default:
		leftWidth, rightWidth := splitWidths(m.width)
		innerWidth := max(8, rightWidth-2)
		rows := make([]string, len(m.databases))
		for i, db := range m.databases {
			rows[i] = fmt.Sprintf("%-22s  rf=%d", db.Name, db.RF)
		}
		left := renderList(rows, m.dbCursor, bodyHeight, leftWidth)
		body = joinPanes(left, m.databaseDetails(innerWidth), leftWidth, rightWidth, bodyHeight)
	}
	return renderLayout(m.width, m.height, header, body, footer, databasesHelp)
}

func (m model) modeLabel() string {
	if m.writeMode {
		return "WRITE"
	}
	return "READ-ONLY"
}

func (m model) footer() string {
	if m.errLine != "" {
		return errStyle.Render(wrap(m.errLine, max(40, m.width-4)))
	}
	if m.status != "" {
		return okStyle.Render(wrap(m.status, max(40, m.width-4)))
	}
	if m.note != "" {
		return warnStyle.Render(wrap(m.note, max(40, m.width-4)))
	}
	if m.busy && (m.docs.form.active || m.docs.rawForm.active || m.stores.form.active) {
		return dimStyle.Render("Waiting for the server...")
	}
	return ""
}

// ---- shared command helpers ----

// scopedMsg tags a reply with the view that asked for it, so a reply arriving
// after the user has moved on cannot be mistaken for the current view's data.
type scopedMsg struct {
	nav int
	msg tea.Msg
}

func (m model) scoped(cmd tea.Cmd) tea.Cmd {
	nav := m.nav
	return func() tea.Msg { return scopedMsg{nav: nav, msg: cmd()} }
}

// opResultMsg is the outcome of one operation. record runs on success even if
// the user has left the view; after runs only while the view is still open.
type opResultMsg struct {
	text   string
	err    error
	record func(*model)
	after  func(model) (tea.Model, tea.Cmd)
}

// settle reports an operation's outcome on the status line.
func (m *model) settle(msg opResultMsg) {
	if msg.err != nil {
		m.status = ""
		m.errLine = describeError(msg.err)
		return
	}
	if msg.record != nil {
		msg.record(m)
	}
	m.errLine = ""
	m.status = msg.text
}

type operation func(ctx context.Context) (string, error)

// run performs a read-only operation.
func (m model) run(op operation, after func(model) (tea.Model, tea.Cmd)) (tea.Model, tea.Cmd) {
	return m.launch(op, nil, after)
}

// runWrite performs a mutating operation. Write mode is checked here as well as
// when the prompt opens, because it can expire while a prompt is waiting.
func (m model) runWrite(op operation, after func(model) (tea.Model, tea.Cmd)) (tea.Model, tea.Cmd) {
	return m.runRecordedWrite(op, nil, after)
}

func (m model) runRecordedWrite(op operation, record func(*model), after func(model) (tea.Model, tea.Cmd)) (tea.Model, tea.Cmd) {
	if !m.writeMode {
		return m.denyWrite()
	}
	return m.launch(op, record, after)
}

func (m model) launch(op operation, record func(*model), after func(model) (tea.Model, tea.Cmd)) (tea.Model, tea.Cmd) {
	if m.busy {
		return m, nil
	}
	m.busy = true
	m.errLine = ""
	m.status = ""
	return m, m.scoped(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()
		text, err := op(ctx)
		return opResultMsg{text: text, err: err, record: record, after: after}
	})
}

func describeError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, ring.ErrNotFound) {
		return "not found: " + err.Error()
	}
	return err.Error()
}

// ---- overlays ----

func (m model) viewOverlay() string {
	switch m.overlay {
	case overlayHelp:
		content := m.helpContent()
		return modalStyle.Render(content)
	case overlayLogout:
		var b strings.Builder
		b.WriteString(titleStyle.Render("Log out"))
		b.WriteString("\n\n")
		b.WriteString(textStyle.Render(fmt.Sprintf("Log out of %s@%s and close the console?", m.user, m.addr)))
		b.WriteString("\n\n")
		b.WriteString(renderButton("Cancel", m.logoutFocus == 0, false))
		b.WriteString("  ")
		b.WriteString(renderButton("Log out", m.logoutFocus == 1, false))
		b.WriteString("\n\n")
		b.WriteString(helpStyle.Render("←/→ or Tab select · Enter choose · Esc cancel (stay logged in)"))
		return modalStyle.Width(min(80, max(50, m.width-8))).Render(b.String())
	case overlayInfo:
		width := min(100, max(50, m.width-8))
		lines := strings.Split(m.infoBody, "\n")
		maxLines := max(6, m.height-12)
		if len(lines) > maxLines {
			lines = lines[:maxLines]
			lines = append(lines, dimStyle.Render("… (truncated)"))
		}
		body := make([]string, len(lines))
		for i, line := range lines {
			body[i] = textStyle.Render(truncate(line, width-4))
		}
		var b strings.Builder
		b.WriteString(titleStyle.Render(m.infoTitle))
		b.WriteString("\n\n")
		b.WriteString(strings.Join(body, "\n"))
		b.WriteString("\n\n")
		b.WriteString(helpStyle.Render("Any key closes"))
		return modalStyle.Width(width).Render(b.String())
	case overlayInput:
		boxWidth := min(88, max(50, m.width-8))
		innerWidth := max(20, boxWidth-6)
		var b strings.Builder
		b.WriteString(titleStyle.Render(m.input.title))
		b.WriteString("\n\n")
		b.WriteString(textStyle.Render(wrap(m.input.prompt, innerWidth)))
		b.WriteString("\n\n")
		shown := m.input.value
		if m.input.mask {
			shown = strings.Repeat("•", len([]rune(shown)))
		}
		b.WriteString(titleStyle.Render("> "))
		b.WriteString(textStyle.Render(shown))
		b.WriteString(titleStyle.Render("█"))
		if m.input.guide != "" {
			b.WriteString("\n\n")
			var guideLines []string
			for i, line := range strings.Split(m.input.guide, "\n") {
				style := helpStyle
				if i == 0 {
					style = dimStyle
				}
				for _, wrapped := range wrapLine(line, innerWidth) {
					guideLines = append(guideLines, style.Render(wrapped))
				}
			}
			b.WriteString(strings.Join(guideLines, "\n"))
		}
		b.WriteString("\n\n")
		b.WriteString(helpStyle.Render("Enter confirm · Esc cancel · Ctrl+U clear"))
		box := modalStyle.Width(boxWidth).Render(b.String())
		return box
	}
	return ""
}

func (m model) helpContent() string {
	switch m.screen {
	case screenUsers:
		return titleStyle.Render("Keys") + "\n\n" +
			"↑/k ↓/j   move selection\n" +
			"r         refresh\n" +
			"n         create user (write mode)\n" +
			"a         change password (write mode)\n" +
			"e         enable / disable user (write mode)\n" +
			"g / R     grant / revoke role (write mode)\n" +
			"d         drop user (write mode)\n" +
			"w         toggle write mode\n" +
			"Esc       back\n" +
			"?         close help"
	case screenNode:
		return titleStyle.Render("Keys") + "\n\n" +
			"r         refresh\n" +
			"w         toggle write mode\n" +
			"Esc       back\n" +
			"?         close help"
	case screenDatabases:
		return titleStyle.Render("Keys") + "\n\n" +
			"↑/k ↓/j   move selection\n" +
			"Enter     open buckets\n" +
			"n         create database (write mode)\n" +
			"u         users and roles\n" +
			"i         node / cluster status\n" +
			"r         refresh\n" +
			"w         toggle write mode (read-only by default)\n" +
			"Esc/q     log out and close the console (asks to confirm first)\n" +
			"Ctrl+C    quit\n" +
			"?         close help"
	case screenBuckets:
		return titleStyle.Render("Keys") + "\n\n" +
			"↑/k ↓/j   move selection\n" +
			"Enter     open documents\n" +
			"Ctrl+S    search buckets by id or name (pop-up)\n" +
			"Esc       close pop-up, or go back\n" +
			"n         new bucket (write mode)\n" +
			"a         alter bucket fields (write mode)\n" +
			"d         drop bucket (write mode)\n" +
			"r         refresh\n" +
			"w         toggle write mode (read-only by default)\n" +
			"?         close help"
	case screenDocs:
		return titleStyle.Render("Keys") + "\n\n" +
			"↑/k ↓/j   move selection\n" +
			"Enter/e   edit document in a field form (write mode)\n" +
			"Ctrl+S    search the whole bucket (scans every page)\n" +
			"f         equality filter field=value, field2=value2\n" +
			"t         toggle pretty / compact JSON\n" +
			"y         copy the selected document's JSON\n" +
			"Esc       close pop-up, or go back\n" +
			"n         new document (write mode)\n" +
			"J / N     edit / insert as raw Extended JSON (write mode)\n" +
			"s         open the document's stores\n" +
			"d         delete document (write mode)\n" +
			"r         refresh\n" +
			"l         load more documents\n" +
			"Home/End / PgUp/PgDn jump through the list\n" +
			"w         toggle write mode (read-only by default)\n" +
			"?         close help"
	}

	// screenStores: verbs depend on the store engine.
	fifo := "p         push element (write mode)\n" +
		"o         pop elements (write mode)\n" +
		"c         claim elements into a lease (write mode)\n" +
		"a / x     ack / release the active lease (write mode)\n" +
		"e         extend the active lease (write mode)\n" +
		"v         read the active lease's elements\n" +
		"m         bulk push elements from a JSON array (write mode)\n" +
		"A         read the store description / aggregates\n"
	keyed := "p         put element under key (write mode)\n" +
		"g         get element by key\n" +
		"o         take element by key (write mode)\n" +
		"i         increment numbers under a key (write mode)\n" +
		"m         bulk put elements from a JSON object (write mode)\n" +
		"A         read the store description / aggregates\n"
	heap := "p         push heap entry (id, priority, element) (write mode)\n" +
		"g         get element by entry id\n" +
		"o         pop heap entries (write mode)\n" +
		"m         bulk push heap entries from a JSON array (write mode)\n" +
		"A         read the store description / aggregates\n"
	verbs := fifo
	switch m.stores.engine {
	case "hashStore", "btreeStore":
		verbs = keyed
	case "heapStore":
		verbs = heap
	case "blobStore":
		verbs = ""
	}
	return titleStyle.Render("Keys") + "\n\n" +
		"↑/k ↓/j   select a store (left) or an element (right)\n" +
		"Tab/←/→   move focus between store list and element list\n" +
		"Enter     open the highlighted element's pretty JSON (Esc back)\n" +
		"t / y     toggle pretty/compact JSON · copy element JSON\n" +
		"Ctrl+S    search the whole store (scans every element)\n" +
		"Home/End  PgUp/PgDn jump through the list\n" +
		verbs +
		"l         load more elements\n" +
		"r         refresh\n" +
		"w         toggle write mode (read-only by default)\n" +
		"Esc       leave detail / element list, then back\n" +
		"?         close help"
}

func (m model) updateChild(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.screen {
	case screenBuckets:
		return m.updateBuckets(msg)
	case screenDocs:
		return m.updateDocs(msg)
	case screenStores:
		return m.updateStores(msg)
	case screenUsers:
		return m.updateUsers(msg)
	case screenNode:
		return m.updateNode(msg)
	}
	return m, nil
}

// centre places a dialog in the middle of the terminal.
func (m model) centre(box string) string {
	if m.width == 0 || m.height == 0 {
		return box
	}
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

func (m model) placeOverlay(base string) string {
	modal := m.viewOverlay()
	if modal == "" || m.width == 0 || m.height == 0 {
		return base
	}
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, modal,
		lipgloss.WithWhitespaceChars(" "), lipgloss.WithWhitespaceForeground(lipgloss.Color("238")))
}

func (m model) View() string {
	if m.width > 0 && m.width < 60 {
		return "hoarddb-console needs a terminal at least 60 columns wide.\n"
	}
	var base string
	switch m.screen {
	case screenConnect:
		base = m.viewConnect()
	case screenDatabases:
		base = m.viewDatabases()
	case screenBuckets:
		base = m.viewBuckets()
	case screenDocs:
		base = m.viewDocs()
	case screenStores:
		base = m.viewStores()
	case screenUsers:
		base = m.viewUsers()
	case screenNode:
		base = m.viewNode()
	}
	if m.overlay != overlayNone {
		return m.placeOverlay(base)
	}
	return base
}

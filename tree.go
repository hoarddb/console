package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/hoarddb/hoarddb-go/ring"
)

// ---- buckets screen (one database) ----

type bucketsModel struct {
	database    string
	buckets     []ring.BucketSummary
	cursor      int
	loading     bool
	search      bucketSearch
	info        ring.BucketInfo
	infoFor     string
	infoLoading bool
}

// bucketSearch is the Ctrl+S pop-up on the buckets screen: it filters every
// bucket of the database (ShowBuckets has already loaded them all) by id or
// name.
type bucketSearch struct {
	active bool
	input  textinput.Model
	query  string
	sel    int
}

func newBucketsModel(database string) bucketsModel {
	return bucketsModel{database: database}
}

func newBucketSearch() bucketSearch {
	in := styledInput(textinput.New())
	in.Placeholder = "bucket id or name"
	in.CharLimit = 128
	in.Width = 48
	return bucketSearch{active: true, input: in}
}

// filterBuckets returns the buckets matching query: a bucket matches when its
// numeric id or its name contains the text.
func filterBuckets(buckets []ring.BucketSummary, query string) []ring.BucketSummary {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return buckets
	}
	out := make([]ring.BucketSummary, 0, len(buckets))
	for _, bucket := range buckets {
		id := strconv.FormatUint(bucket.ID, 10)
		if strings.Contains(id, q) || strings.Contains(strings.ToLower(bucket.Name), q) {
			out = append(out, bucket)
		}
	}
	return out
}

type bucketsMsg struct {
	buckets []ring.BucketSummary
	err     error
}

type bucketDescMsg struct {
	database string
	bucket   string
	info     ring.BucketInfo
	err      error
}

func describeBucketCmd(client *ring.Client, database, bucket string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()
		info, err := client.DescribeBucket(ctx, database, bucket)
		return bucketDescMsg{database: database, bucket: bucket, info: info, err: err}
	}
}

func listBucketsCmd(client *ring.Client, database string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()

		var buckets []ring.BucketSummary
		var cursor []byte
		for {
			answer, err := client.ShowBuckets(ctx, database, ring.PageRequest{Limit: 100, Cursor: cursor})
			if err != nil {
				return bucketsMsg{err: err}
			}
			buckets = append(buckets, answer.Buckets...)
			if !answer.More {
				return bucketsMsg{buckets: buckets}
			}
			cursor = answer.Cursor
		}
	}
}

func (m model) handleBucketsMsg(msg bucketsMsg) (tea.Model, tea.Cmd) {
	m.busy = false
	m.buckets.loading = false
	if msg.err != nil {
		m.errLine = msg.err.Error()
		return m, nil
	}
	m.buckets.buckets = msg.buckets
	m.buckets.cursor = clampCursor(m.buckets.cursor, len(m.buckets.buckets))
	m.buckets.info = ring.BucketInfo{}
	m.buckets.infoFor = ""
	m.buckets.infoLoading = false
	if len(m.buckets.buckets) > 0 {
		return m.selectBucket(m.buckets.cursor)
	}
	return m, nil
}

func (m model) reloadBuckets() (tea.Model, tea.Cmd) {
	m.busy = true
	m.buckets.loading = true
	return m, m.scoped(listBucketsCmd(m.client, m.buckets.database))
}

// selectBucket moves the bucket cursor to next and asks the node for the
// bucket declaration shown on the data display screen.
func (m model) selectBucket(next int) (tea.Model, tea.Cmd) {
	b := &m.buckets
	if len(b.buckets) == 0 {
		return m, nil
	}
	next = clampCursor(next, len(b.buckets))
	b.cursor = next
	name := b.buckets[next].Name
	b.info = ring.BucketInfo{}
	b.infoFor = name
	b.infoLoading = true
	return m, m.scoped(describeBucketCmd(m.client, b.database, name))
}

// parseFieldDecls parses "Name string, Purchases fifoStore, ..." into bucket
// fields. Each entry is a field name followed by its type word.
func parseFieldDecls(text string) ([]ring.FieldDecl, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	var decls []ring.FieldDecl
	for _, part := range strings.Split(text, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		pieces := strings.Fields(part)
		if len(pieces) != 2 {
			return nil, fmt.Errorf("field %q must be written as: Name type (for example Title string or Purchases fifoStore)", part)
		}
		decls = append(decls, ring.FieldDecl{Name: pieces[0], Type: pieces[1]})
	}
	return decls, nil
}

// parseAlterSpec parses an alter expression such as "+Email string, -OldField":
// entries starting with - drop a field, the rest are added.
func parseAlterSpec(text string) (add []ring.FieldDecl, drop []string, err error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil, fmt.Errorf("nothing to alter: write +Name type to add a field, or -Field to drop one")
	}
	for _, part := range strings.Split(text, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.HasPrefix(part, "-") {
			name := strings.TrimSpace(strings.TrimPrefix(part, "-"))
			if name == "" {
				return nil, nil, fmt.Errorf("a drop entry needs a field name: -OldField")
			}
			drop = append(drop, name)
			continue
		}
		entry := strings.TrimSpace(strings.TrimPrefix(part, "+"))
		decls, err := parseFieldDecls(entry)
		if err != nil {
			return nil, nil, err
		}
		add = append(add, decls...)
	}
	if len(add) == 0 && len(drop) == 0 {
		return nil, nil, fmt.Errorf("nothing to alter")
	}
	return add, drop, nil
}

// openBucket enters the documents screen of summary.
func (m model) openBucket(summary ring.BucketSummary) (tea.Model, tea.Cmd) {
	database := m.buckets.database
	m.show(screenDocs)
	m.docs = newDocsModel(database, summary.Name)
	return m.reloadDocs()
}

// updateBucketSearch handles keys while the Ctrl+S buckets pop-up is open.
func (m model) updateBucketSearch(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	b := &m.buckets
	s := &b.search
	switch msg.Type {
	case tea.KeyEsc:
		s.active = false
		s.input.Blur()
		return m, nil
	case tea.KeyUp:
		s.sel = moveCursor(s.sel, -1, len(filterBuckets(b.buckets, s.query)))
		return m, nil
	case tea.KeyDown:
		s.sel = moveCursor(s.sel, 1, len(filterBuckets(b.buckets, s.query)))
		return m, nil
	case tea.KeyEnter:
		matches := filterBuckets(b.buckets, s.query)
		if len(matches) == 0 {
			return m, nil
		}
		chosen := matches[s.sel]
		s.active = false
		s.input.Blur()
		return m.openBucket(chosen)
	case tea.KeyCtrlU:
		s.input.SetValue("")
		s.query = ""
		s.sel = 0
		return m, nil
	}
	var cmd tea.Cmd
	s.input, cmd = s.input.Update(msg)
	s.query = strings.TrimSpace(s.input.Value())
	s.sel = 0
	return m, cmd
}

// askNewBucket collects a bucket's name and fields, then creates it.
func (m model) askNewBucket() (tea.Model, tea.Cmd) {
	var (
		name  string
		decls []ring.FieldDecl
	)
	client, database := m.client, m.buckets.database
	steps := []promptStep{
		{
			prompt: func() string { return "Bucket name in " + database },
			accept: func(value string) error {
				name = value
				if name == "" {
					return errors.New("bucket name is required")
				}
				return nil
			},
		},
		{
			prompt: func() string {
				return fmt.Sprintf("Fields for %s: comma-separated Name type (for example Name string, Age int, Purchases fifoStore)", name)
			},
			initial: "Name string",
			accept: func(value string) (err error) {
				decls, err = parseFieldDecls(value)
				return err
			},
		},
	}
	return m.ask("New bucket", steps, func(mm model) (tea.Model, tea.Cmd) {
		return mm.runWrite(func(ctx context.Context) (string, error) {
			_, err := client.CreateBucket(ctx, database, name, decls)
			return fmt.Sprintf("created bucket %s.%s (%d field(s))", database, name, len(decls)), err
		}, model.reloadBuckets)
	})
}

func (m model) updateBuckets(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	b := &m.buckets

	// The Ctrl+S search pop-up owns keys while it is open.
	if b.search.active {
		return m.updateBucketSearch(msg)
	}

	switch msg.String() {
	case "q":
		if m.busy {
			return m, nil
		}
		return m.askLogout()
	case "?":
		m.overlay = overlayHelp
		return m, nil
	case "esc":
		m.show(screenDatabases)
		m.buckets = bucketsModel{}
		return m.selectDatabase(m.dbCursor)
	}
	if m.busy {
		return m, nil
	}
	if next, ok := navMove(msg.String(), b.cursor, len(b.buckets), 10); ok {
		return m.selectBucket(next)
	}
	switch msg.String() {
	case "w", "W":
		return m.toggleWriteMode()
	case "ctrl+s":
		b.search = newBucketSearch()
		b.search.input.Focus()
		return m, textinput.Blink
	case "up", "k":
		return m.selectBucket(b.cursor - 1)
	case "down", "j":
		return m.selectBucket(b.cursor + 1)
	case "r":
		m.errLine = ""
		m.status = ""
		return m.reloadBuckets()
	case "n":
		if !m.writeMode {
			return m.denyWrite()
		}
		return m.askNewBucket()
	case "a":
		if !m.writeMode {
			return m.denyWrite()
		}
		if len(b.buckets) == 0 {
			return m, nil
		}
		name := b.buckets[b.cursor].Name
		database := b.database
		return m.openInput("Alter bucket", fmt.Sprintf("Alter %s: +Name type to add a field, -Field to drop (for example +Email string, -OldField)", name), "", false,
			func(mm model, spec string) (tea.Model, tea.Cmd) {
				add, drop, err := parseAlterSpec(spec)
				if err != nil {
					mm.errLine = err.Error()
					return mm, nil
				}
				return mm.runWrite(func(ctx context.Context) (string, error) {
					info, err := mm.client.AlterBucket(ctx, database, name, ring.AlterChange{Add: add, Drop: drop})
					if err != nil {
						return "", err
					}
					return fmt.Sprintf("altered bucket %s.%s: %d field(s), declaration version %d", database, name, len(info.Fields), info.DeclVersion), nil
				}, model.reloadBuckets)
			})
	case "d":
		if len(b.buckets) == 0 {
			return m, nil
		}
		if !m.writeMode {
			return m.denyWrite()
		}
		name := b.buckets[b.cursor].Name
		database := b.database
		return m.openInput("Drop bucket", fmt.Sprintf("Type the bucket name %q to confirm. This cannot be undone.", name), "", false,
			func(mm model, confirm string) (tea.Model, tea.Cmd) {
				if confirm != name {
					mm.errLine = fmt.Sprintf("Confirmation %q does not match %q; nothing was dropped.", confirm, name)
					return mm, nil
				}
				return mm.runWrite(func(ctx context.Context) (string, error) {
					err := mm.client.DropBucket(ctx, database, name, name)
					return fmt.Sprintf("dropped bucket %s.%s", database, name), err
				}, model.reloadBuckets)
			})
	case "enter":
		if len(b.buckets) == 0 {
			return m, nil
		}
		return m.openBucket(b.buckets[b.cursor])
	}
	return m, nil
}

const bucketsHelp = "↑/↓ move · Enter open · Ctrl+S search · n new · a alter · d drop · r refresh · w write mode · ? help · Esc back"

func (m model) bucketLines(buckets []ring.BucketSummary) []string {
	lines := make([]string, len(buckets))
	for i, bucket := range buckets {
		state := ""
		if bucket.State != "" && bucket.State != "active" {
			state = "  [" + bucket.State + "]"
		}
		lines[i] = fmt.Sprintf("%-22s  id=%d%s", bucket.Name, bucket.ID, state)
	}
	return lines
}

// bucketDetails renders the selected bucket's declaration into the data
// display screen.
func (m model) bucketDetails(innerWidth int) string {
	b := m.buckets
	if b.infoLoading {
		return m.spinner.View() + " loading bucket details..."
	}
	if b.infoFor == "" {
		return ""
	}
	info := b.info
	var out strings.Builder
	title := info.Name
	if title == "" {
		title = b.infoFor
	}
	out.WriteString(labelStyle.Render(truncate(title, innerWidth)) + "\n")
	line := func(label, value string) {
		room := innerWidth - lipgloss.Width(label) - 2
		if room < 4 {
			room = 4
		}
		out.WriteString(dimStyle.Render(label+": ") + whiteStyle.Render(truncate(value, room)) + "\n")
	}
	if info.ID != 0 {
		line("id", fmt.Sprintf("%d", info.ID))
	}
	if info.State != "" {
		line("state", info.State)
	}
	if info.DeclVersion != 0 {
		line("decl version", fmt.Sprintf("%d", info.DeclVersion))
	}
	line("fields", fmt.Sprintf("%d", len(info.Fields)))
	out.WriteString("\n")
	for _, f := range info.Fields {
		if f.Name == "_id_" {
			continue
		}
		text := fmt.Sprintf("  %-18s %s", f.Name, f.Type)
		if isStoreType(f.Type) {
			out.WriteString(whiteStyle.Render(truncate(text, innerWidth)) + "\n")
		} else {
			out.WriteString(textStyle.Render(truncate(text, innerWidth)) + "\n")
		}
	}
	if info.ExpireField != "" {
		out.WriteString("\n" + dimStyle.Render("expires at: ") + whiteStyle.Render(truncate(info.ExpireField, innerWidth-12)) + "\n")
	}
	for _, agg := range info.Aggregates {
		text := fmt.Sprintf("aggregate %s on %s", agg.Kind, agg.Store)
		if agg.Field != "" {
			text += " " + agg.Field
		}
		if agg.By != "" {
			text += " by " + agg.By
		}
		out.WriteString(dimStyle.Render(truncate(text, innerWidth)) + "\n")
	}
	return strings.TrimRight(out.String(), "\n")
}

func (m model) viewBuckets() string {
	b := m.buckets
	if b.search.active {
		return m.viewBucketSearch()
	}
	header := renderTopBar(b.database, "buckets", m.addr, m.modeLabel(), m.width)
	footer := m.footer()
	bodyHeight := layoutBodyHeight(m.width, m.height, footer, bucketsHelp)

	var body string
	switch {
	case b.loading && len(b.buckets) == 0:
		body = m.spinner.View() + " loading buckets..."
	case len(b.buckets) == 0:
		body = dimStyle.Render("No buckets in this database. Press n to create one (write mode), or Ctrl+S to search.")
	default:
		leftWidth, rightWidth := splitWidths(m.width)
		innerWidth := max(8, rightWidth-2)
		left := renderList(m.bucketLines(b.buckets), b.cursor, bodyHeight, leftWidth)
		body = joinPanes(left, m.bucketDetails(innerWidth), leftWidth, rightWidth, bodyHeight)
	}
	return renderLayout(m.width, m.height, header, body, footer, bucketsHelp)
}

// viewBucketSearch draws the Ctrl+S buckets pop-up: search all buckets of the
// database by id or name.
func (m model) viewBucketSearch() string {
	b := m.buckets
	s := b.search
	width := max(60, min(100, m.width-8))
	matches := filterBuckets(b.buckets, s.query)

	var out strings.Builder
	out.WriteString(titleStyle.Render("Search buckets"))
	out.WriteString("  ")
	out.WriteString(databaseStyle.Render(b.database))
	out.WriteString("\n\n")
	out.WriteString(s.input.View())
	out.WriteString("\n")
	out.WriteString(whiteStyle.Render(fmt.Sprintf("%d of %d buckets", len(matches), len(b.buckets))))
	out.WriteString("\n\n")
	out.WriteString(dimStyle.Render(strings.Repeat("─", max(20, width-6))))
	out.WriteString("\n")

	switch {
	case len(b.buckets) == 0:
		out.WriteString(dimStyle.Render("No buckets in this database."))
	case len(matches) == 0:
		out.WriteString(dimStyle.Render(fmt.Sprintf("No bucket matches %q.", s.query)))
	default:
		listHeight := max(6, min(18, m.height-18))
		out.WriteString(renderList(m.bucketLines(matches), s.sel, listHeight, width-4))
	}
	out.WriteString("\n\n")
	out.WriteString(helpStyle.Render("Type to filter by bucket id or name · ↑/↓ move · Enter open · Ctrl+U clear · Esc close"))

	return m.centre(modalStyle.Width(width).Render(out.String()))
}

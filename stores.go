package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/hoarddb/hoarddb-bson/bson"
	"github.com/hoarddb/hoarddb-go/ring"
)

const storePageSize = 500

type storeElement struct {
	Index    int
	Key      string
	Priority int64
	HasPrio  bool
	Body     bson.Raw
}

type storesModel struct {
	database string
	bucket   string
	docID    string
	fields   []ring.FieldInfo
	fieldIdx int

	engine   string
	elements []storeElement
	cursor   []byte
	more     bool
	count    int64
	hasCount bool
	loading  bool

	// element list focus and detail view on the data display screen
	elemSel       int
	focusElements bool
	elemDetail    bool
	compact       bool
	search        scan[storeElement]

	form storeForm
}

func (s storesModel) fieldName() string { return s.fields[s.fieldIdx].Name }

// storeRef names one store field of one document.
type storeRef struct{ database, bucket, docID, field string }

func (s storesModel) ref() storeRef {
	return storeRef{s.database, s.bucket, s.docID, s.fieldName()}
}

func (r storeRef) open(client *ring.Client) *ring.Store {
	return client.Bucket(r.database, r.bucket).Field(r.docID, r.field)
}

// highlightedKey is the key of the element the user has highlighted, or empty
// while the store list has the focus.
func (s storesModel) highlightedKey() string {
	if !s.focusElements || s.elemSel >= len(s.elements) {
		return ""
	}
	return s.elements[s.elemSel].Key
}

func (s storesModel) isQueue() bool {
	return s.engine == "fifoStore" || s.engine == "lifoStore"
}

func (s storesModel) isKeyed() bool {
	return s.engine == "hashStore" || s.engine == "btreeStore"
}

func (s storesModel) isHeap() bool { return s.engine == "heapStore" }

func (s storesModel) isBlob() bool { return s.engine == "blobStore" }

func newStoresModelWithFields(database, bucket, docID string, fields []ring.FieldInfo, idx int) storesModel {
	return storesModel{
		database: database,
		bucket:   bucket,
		docID:    docID,
		fields:   fields,
		fieldIdx: idx,
		engine:   fields[idx].Type,
	}
}

type storesMsg struct {
	elements []storeElement
	count    int64
	hasCount bool
	more     bool
	cursor   []byte
	appendTo bool
	err      error
}

func loadStoreCmd(client *ring.Client, s storesModel) tea.Cmd {
	return loadStorePageCmd(client, s, nil, false)
}

func loadStorePageCmd(client *ring.Client, s storesModel, cursor []byte, appendTo bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()

		msg := storesMsg{appendTo: appendTo}
		store := s.ref().open(client)

		count, err := store.Count(ctx)
		if err != nil {
			msg.err = err
			return msg
		}
		msg.count = count
		msg.hasCount = true

		if s.isBlob() {
			return msg
		}

		page, err := store.List(ctx, storePageSize, cursor)
		if err != nil {
			msg.err = err
			return msg
		}
		msg.more = page.More
		msg.cursor = page.Cursor
		msg.elements = storeElements(page)
		return msg
	}
}

func storeElements(page ring.ElementPage) []storeElement {
	elements := make([]storeElement, len(page.Elements))
	for i, raw := range page.Elements {
		elements[i].Body = raw
		if i < len(page.Keys) {
			elements[i].Key = page.Keys[i]
		}
		if i < len(page.Priorities) {
			elements[i].Priority = page.Priorities[i]
			elements[i].HasPrio = true
		}
	}
	return elements
}

// row is the element's line in a list.
func (el storeElement) row() string {
	prefix := fmt.Sprintf("%3d  ", el.Index)
	if el.Key != "" {
		prefix += "key=" + el.Key + "  "
	}
	if el.HasPrio {
		prefix += fmt.Sprintf("prio=%d  ", el.Priority)
	}
	return prefix + compactJSON(el.Body.String())
}

func (m model) reloadStore() (tea.Model, tea.Cmd) {
	m.busy = true
	m.stores.loading = true
	return m, m.scoped(loadStoreCmd(m.client, m.stores))
}

// afterStoreAction closes the form an action came from and reloads the store.
func (m model) afterStoreAction() (tea.Model, tea.Cmd) {
	m.stores.form = storeForm{}
	return m.reloadStore()
}

func (m model) handleStoresMsg(msg storesMsg) (tea.Model, tea.Cmd) {
	m.busy = false
	s := &m.stores
	s.loading = false
	if msg.err != nil {
		m.errLine = msg.err.Error()
		return m, nil
	}
	base := 0
	if msg.appendTo {
		base = len(s.elements)
	}
	for i := range msg.elements {
		msg.elements[i].Index = base + i
	}
	if msg.appendTo {
		s.elements = append(s.elements, msg.elements...)
	} else {
		s.elements = msg.elements
	}
	s.more = msg.more
	s.cursor = msg.cursor
	if msg.hasCount {
		s.count = msg.count
		s.hasCount = true
	}
	s.elemSel = clampCursor(s.elemSel, len(s.elements))
	return m, nil
}

func (m model) updateStores(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := &m.stores
	if s.form.active {
		return m.updateStoreForm(msg)
	}
	if s.search.active {
		return m.updateStoreSearch(msg)
	}

	if msg.String() == "?" && !m.busy {
		m.overlay = overlayHelp
		return m, nil
	}
	if msg.String() == "esc" {
		if s.elemDetail {
			s.elemDetail = false
			return m, nil
		}
		if s.focusElements {
			s.focusElements = false
			return m, nil
		}
		m.show(screenDocs)
		m.stores = storesModel{}
		return m, nil
	}
	if m.busy {
		return m, nil
	}

	key := msg.String()
	// Move focus between the store list and the element list.
	switch key {
	case "tab":
		if len(s.elements) > 0 {
			s.focusElements = !s.focusElements
			s.elemDetail = false
		}
		return m, nil
	case "right":
		if !s.focusElements && len(s.elements) > 0 {
			s.focusElements = true
			s.elemDetail = false
		}
		return m, nil
	case "left":
		if s.focusElements {
			s.focusElements = false
			s.elemDetail = false
		}
		return m, nil
	}

	if s.focusElements {
		if next, ok := navMove(key, s.elemSel, len(s.elements), 10); ok {
			s.elemSel = next
			return m, nil
		}
		switch key {
		case "up", "k":
			s.elemSel = moveCursor(s.elemSel, -1, len(s.elements))
			return m, nil
		case "down", "j":
			s.elemSel = moveCursor(s.elemSel, 1, len(s.elements))
			return m, nil
		case "enter":
			if len(s.elements) > 0 {
				s.elemDetail = !s.elemDetail
			}
			return m, nil
		case "backspace":
			if s.elemDetail {
				s.elemDetail = false
			}
			return m, nil
		case "t":
			s.compact = !s.compact
			if s.compact {
				m.status = "JSON display: compact"
			} else {
				m.status = "JSON display: pretty"
			}
			return m, nil
		case "y":
			if len(s.elements) > 0 {
				text := s.elements[s.elemSel].Body.String()
				if !s.compact {
					text = prettyJSON(text)
				}
				if err := clipboard.WriteAll(text); err != nil {
					m.errLine = "copy to clipboard failed: " + err.Error()
				} else {
					m.errLine = ""
					m.status = fmt.Sprintf("Copied JSON of element %d to the clipboard.", s.elements[s.elemSel].Index)
				}
			}
			return m, nil
		}
	} else {
		if next, ok := navMove(key, s.fieldIdx, len(s.fields), 5); ok {
			return m.selectStore(next)
		}
		switch key {
		case "up", "k":
			if s.fieldIdx > 0 {
				return m.selectStore(s.fieldIdx - 1)
			}
			return m, nil
		case "down", "j":
			if s.fieldIdx < len(s.fields)-1 {
				return m.selectStore(s.fieldIdx + 1)
			}
			return m, nil
		}
	}

	switch key {
	case "w", "W":
		return m.toggleWriteMode()
	case "ctrl+s":
		return m.openStoreSearch()
	case "r":
		m.errLine = ""
		m.status = ""
		return m.reloadStore()
	case "l":
		if s.more {
			m.busy = true
			m.errLine = ""
			return m, m.scoped(loadStorePageCmd(m.client, *s, s.cursor, true))
		}
	case "c":
		if !m.writeMode {
			return m.denyWrite()
		}
		return m.askClaim()
	case "a":
		return m.ackLease()
	case "x":
		return m.releaseLease()
	case "e":
		return m.askExtendLease()
	case "v":
		return m.readLease()
	case "m":
		if !m.writeMode {
			return m.denyWrite()
		}
		switch {
		case s.isQueue():
			s.startForm("bulk", "Bulk push elements (JSON array)", []formInput{{name: "elements", placeholder: `[{"Item":"coffee"},{"Item":"tea"}]`}})
		case s.isKeyed():
			s.startForm("bulk", "Bulk put elements (JSON object key: document)", []formInput{{name: "elements", placeholder: `{"a":{"Count":1},"b":{"Count":2}}`}})
		case s.isHeap():
			s.startForm("bulk", "Bulk push heap entries (JSON array)", []formInput{{name: "elements", placeholder: `[{"entryID":"t1","priority":5,"element":{"Task":"ship"}}]`}})
		default:
			m.errLine = "bulk actions need a fifo, lifo, hash, btree or heap store"
		}
	case "A":
		if s.isBlob() {
			m.errLine = "blobStore answers Count only through the Go driver"
			return m, nil
		}
		ref, client := s.ref(), m.client
		var raw bson.Raw
		return m.run(func(ctx context.Context) (string, error) {
			var err error
			raw, err = ref.open(client).Describe(ctx)
			return "store description read", err
		}, func(mm model) (tea.Model, tea.Cmd) {
			mm.overlay = overlayInfo
			mm.infoTitle = "Store description: " + ref.field
			mm.infoBody = prettyJSON(raw.String())
			return mm, nil
		})
	case "p":
		if !m.writeMode {
			return m.denyWrite()
		}
		switch {
		case s.isQueue():
			s.startForm("push", "Push element", []formInput{{name: "element", placeholder: `{"Item":"coffee"}`}})
		case s.isKeyed():
			s.startForm("put", "Put element under key", []formInput{
				{name: "key", placeholder: "element key"},
				{name: "element", placeholder: `{"Count":1}`},
			})
		case s.isHeap():
			s.startForm("pushheap", "Push heap entry", []formInput{
				{name: "entryID", placeholder: "entry id"},
				{name: "priority", placeholder: "priority (int64, higher first)", initial: "0"},
				{name: "element", placeholder: `{"Task":"ship"}`},
			})
		case s.isBlob():
			m.errLine = "blobStore: the Go driver answers Count only on this field"
		}
	case "o":
		if !m.writeMode {
			return m.denyWrite()
		}
		switch {
		case s.isQueue():
			s.startForm("pop", "Pop elements", []formInput{{name: "count", placeholder: "1 to 100", initial: "1"}})
		case s.isKeyed():
			s.startForm("take", "Take element by key", []formInput{{name: "key", placeholder: "element key", initial: s.highlightedKey()}})
		case s.isHeap():
			s.startForm("pop", "Pop heap entries", []formInput{{name: "count", placeholder: "1 to 100", initial: "1"}})
		}
	case "g":
		switch {
		case s.isKeyed() || s.isHeap():
			s.startForm("get", "Get element by key without removing", []formInput{{name: "key", placeholder: "element key", initial: s.highlightedKey()}})
		default:
			m.errLine = "get by key applies to hashStore, btreeStore and heapStore fields"
		}
	case "i":
		if !m.writeMode {
			return m.denyWrite()
		}
		if s.isKeyed() {
			s.startForm("inc", "Increment numbers under a key", []formInput{
				{name: "key", placeholder: "element key", initial: s.highlightedKey()},
				{name: "increments", placeholder: `{"count": 1}`, initial: `{"count": 1}`},
			})
		} else {
			m.errLine = "inc applies to hashStore and btreeStore fields"
		}
	}
	return m, nil
}

// selectStore switches to field next and loads its count and first page.
func (m model) selectStore(next int) (tea.Model, tea.Cmd) {
	s := &m.stores
	if next < 0 || next >= len(s.fields) || next == s.fieldIdx {
		return m, nil
	}
	m.show(screenStores)
	*s = newStoresModelWithFields(s.database, s.bucket, s.docID, s.fields, next)
	return m.reloadStore()
}

// queueLease returns the store's active lease for action, or says on the status
// line why there is none to act on.
func (m *model) queueLease(action string) (lease [16]byte, ok bool) {
	if !m.stores.isQueue() {
		m.errLine = action + " applies to fifoStore and lifoStore fields"
		return lease, false
	}
	lease, ok = m.leases[m.stores.ref()]
	if !ok {
		m.status = "No active lease: press c to claim elements first."
	}
	return lease, ok
}

func (m model) askClaim() (tea.Model, tea.Cmd) {
	s := m.stores
	if !s.isQueue() {
		m.errLine = "claim applies to fifoStore and lifoStore fields"
		return m, nil
	}
	ref, client := s.ref(), m.client
	if _, held := m.leases[ref]; held {
		m.status = "This store already has an active lease: ack (a) or release (x) it first."
		return m, nil
	}
	return m.openInput("Claim elements", fmt.Sprintf("How many messages to claim from %s (1 to 100)?", ref.field), "1", false,
		func(mm model, text string) (tea.Model, tea.Cmd) {
			n, err := parseCount(text)
			if err != nil {
				mm.errLine = err.Error()
				return mm, nil
			}
			var lease ring.Lease
			return mm.runRecordedWrite(func(ctx context.Context) (string, error) {
				var err error
				lease, err = ref.open(client).Claim(ctx, n)
				if err != nil {
					return "", err
				}
				if lease.ID == [16]byte{} {
					return "claim: store has nothing to lease", nil
				}
				return fmt.Sprintf("claimed %d element(s) · lease %s", len(lease.Elements), leaseHex(lease.ID)), nil
			}, func(mm *model) {
				if lease.ID != [16]byte{} {
					mm.leases[ref] = lease.ID
				}
			}, nil)
		})
}

func (m model) ackLease() (tea.Model, tea.Cmd) {
	lease, ok := m.queueLease("ack")
	if !ok {
		return m, nil
	}
	ref, client := m.stores.ref(), m.client
	return m.runRecordedWrite(func(ctx context.Context) (string, error) {
		_, err := ref.open(client).Ack(ctx, lease)
		return "lease " + leaseHex(lease) + " acked", err
	}, func(mm *model) { delete(mm.leases, ref) }, model.reloadStore)
}

func (m model) releaseLease() (tea.Model, tea.Cmd) {
	lease, ok := m.queueLease("release")
	if !ok {
		return m, nil
	}
	ref, client := m.stores.ref(), m.client
	return m.runRecordedWrite(func(ctx context.Context) (string, error) {
		change, err := ref.open(client).Release(ctx, lease)
		if err != nil {
			return "", err
		}
		if !change.Live {
			return "lease " + leaseHex(lease) + " was expired or unknown; nothing released", nil
		}
		return "lease " + leaseHex(lease) + " released; its messages are back in the store", nil
	}, func(mm *model) { delete(mm.leases, ref) }, model.reloadStore)
}

func (m model) askExtendLease() (tea.Model, tea.Cmd) {
	lease, ok := m.queueLease("extend")
	if !ok {
		return m, nil
	}
	ref, client := m.stores.ref(), m.client
	return m.openInput("Extend lease", "New lease length in milliseconds (1000 to 3600000)", "30000", false,
		func(mm model, text string) (tea.Model, tea.Cmd) {
			ms, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
			if err != nil || ms < 1000 || ms > 3600000 {
				mm.errLine = "lease length must be a whole number from 1000 to 3600000 ms"
				return mm, nil
			}
			var live bool
			return mm.runRecordedWrite(func(ctx context.Context) (string, error) {
				change, err := ref.open(client).Extend(ctx, lease, ms)
				if err != nil {
					return "", err
				}
				live = change.Live
				if !live {
					return "lease " + leaseHex(lease) + " was expired or unknown; nothing extended", nil
				}
				return fmt.Sprintf("lease extended by %d ms", ms), nil
			}, func(mm *model) {
				if !live {
					delete(mm.leases, ref)
				}
			}, nil)
		})
}

func (m model) readLease() (tea.Model, tea.Cmd) {
	lease, ok := m.queueLease("lease lookup")
	if !ok {
		return m, nil
	}
	ref, client := m.stores.ref(), m.client
	return m.run(func(ctx context.Context) (string, error) {
		read, err := ref.open(client).LeaseGet(ctx, lease)
		if err != nil {
			return "", err
		}
		if !read.Found {
			return "lease " + leaseHex(lease) + " is no longer live", nil
		}
		return fmt.Sprintf("lease holds %d element(s): %s", len(read.Elements), compactRawList(read.Elements)), nil
	}, nil)
}

func parseCount(text string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || n < 1 || n > 100 {
		return 0, errors.New("count must be a whole number from 1 to 100")
	}
	return n, nil
}

func (m model) storeHelp() string {
	s := m.stores
	var keys []string
	if s.focusElements {
		if s.elemDetail {
			keys = append(keys, "Esc/Enter elements", "↑/↓ element", "t json", "y copy")
		} else {
			keys = append(keys, "↑/↓ element", "Enter detail", "Tab stores", "Ctrl+S search store")
		}
	} else {
		keys = append(keys, "↑/↓ store", "Tab elements", "Ctrl+S search store")
	}
	switch {
	case s.isQueue():
		keys = append(keys, "p push", "o pop", "c claim", "a ack", "x release", "e extend", "v lease", "m bulk", "A describe")
	case s.isKeyed():
		keys = append(keys, "p put", "g get", "o take", "i inc", "m bulk", "A describe")
	case s.isHeap():
		keys = append(keys, "p push (heap)", "g get", "o pop", "m bulk", "A describe")
	}
	keys = append(keys, "r refresh", "l more", "w write mode", "Esc back")
	return strings.Join(keys, " · ")
}

func (m model) viewStores() string {
	s := m.stores
	if s.search.active {
		return m.viewStoreSearch()
	}
	header := renderTopBar(s.database, s.bucket+" / "+s.docID+" / "+s.fieldName(), m.addr, m.modeLabel(), m.width)
	footer := m.footer()
	if s.form.active {
		return renderLayout(m.width, m.height, header, m.viewStoreForm(), footer, "Enter run · Tab/↑/↓ move · Ctrl+U clear · Esc cancel")
	}
	help := m.storeHelp()
	bodyHeight := layoutBodyHeight(m.width, m.height, footer, help)
	return renderLayout(m.width, m.height, header, m.viewStoresBody(bodyHeight), footer, help)
}

// viewStoresBody lists the document's store fields on the data select screen
// (left); the selected store's details fill the data display screen (the dark
// grey pane on the right), with the store's count in white at the top.
func (m model) viewStoresBody(bodyHeight int) string {
	s := m.stores
	leftWidth, rightWidth := splitWidths(m.width)
	innerWidth := max(8, rightWidth-2) // the pane has one column of padding each side

	// Left: the store fields of this document listed vertically; the selected
	// one is highlighted, the others are white.
	left := renderRows(len(s.fields), func(i int) string {
		return fmt.Sprintf("%-14s %s", s.fields[i].Name, s.fields[i].Type)
	}, s.fieldIdx, bodyHeight, leftWidth, whiteStyle, true)

	// Data display screen: title, count and active lease in white at the top,
	// then the element list (selectable, scrollable) or the element detail.
	titleLine := labelStyle.Render(truncate(s.fieldName()+" · "+s.engine, innerWidth))
	var countLine string
	switch {
	case s.hasCount:
		countLine = whiteStyle.Render(fmt.Sprintf("count: %d", s.count))
	case s.loading:
		countLine = whiteStyle.Render(m.spinner.View() + " counting...")
	default:
		countLine = whiteStyle.Render("count: ?")
	}
	rightLines := []string{titleLine, countLine}
	if lease, ok := m.leases[s.ref()]; ok {
		rightLines = append(rightLines, whiteStyle.Render(truncate("lease: "+leaseHex(lease), innerWidth)))
	}
	rightLines = append(rightLines, "")

	avail := bodyHeight - len(rightLines)
	if avail < 1 {
		avail = 1
	}
	switch {
	case s.isBlob():
		rightLines = append(rightLines, dimStyle.Render(wrap("blobStore answers Count only through the Go driver; no list or actions here.", innerWidth)))
	case s.loading && len(s.elements) == 0:
		rightLines = append(rightLines, m.spinner.View()+" loading elements...")
	case len(s.elements) == 0:
		rightLines = append(rightLines, dimStyle.Render("No elements in this store."))
	case s.elemDetail && s.elemSel >= 0 && s.elemSel < len(s.elements):
		el := s.elements[s.elemSel]
		title := fmt.Sprintf("element %d", el.Index)
		if el.Key != "" {
			title += "  key=" + el.Key
		}
		if el.HasPrio {
			title += fmt.Sprintf("  priority=%d", el.Priority)
		}
		if s.compact {
			title += "  (compact)"
		}
		rightLines = append(rightLines, labelStyle.Render(truncate(title, innerWidth)))
		pretty := el.Body.String()
		if !s.compact {
			pretty = prettyJSON(pretty)
		}
		for _, line := range strings.Split(pretty, "\n") {
			for _, wrapped := range wrapLine(line, innerWidth) {
				rightLines = append(rightLines, textStyle.Render(wrapped))
			}
			if len(rightLines)-3 > avail {
				break
			}
		}
	default:
		cursor := 0
		if s.focusElements {
			cursor = s.elemSel
		}
		list := renderRows(len(s.elements), func(i int) string { return s.elements[i].row() },
			cursor, avail, innerWidth, textStyle, s.focusElements)
		rightLines = append(rightLines, list)
	}

	if len(rightLines) > bodyHeight {
		rightLines = rightLines[:bodyHeight]
	}
	right := strings.Join(rightLines, "\n")
	return joinPanes(left, right, leftWidth, rightWidth, bodyHeight)
}

// ---- store action form ----

type formInput struct {
	name        string
	placeholder string
	initial     string
}

type storeForm struct {
	active bool
	action string
	title  string
	inputs []textinput.Model
	names  []string
	focus  int
	errMsg string
}

func (s *storesModel) startForm(action, title string, fields []formInput) {
	f := storeForm{active: true, action: action, title: title}
	for _, fi := range fields {
		in := styledInput(textinput.New())
		in.Placeholder = fi.placeholder
		in.CharLimit = 0 // a limit would silently cut pasted JSON
		in.Width = inputWidth
		if fi.initial != "" {
			in.SetValue(fi.initial)
		}
		f.inputs = append(f.inputs, in)
		f.names = append(f.names, fi.name)
	}
	if len(f.inputs) > 0 {
		f.inputs[0].Focus()
	}
	s.form = f
}

func (f *storeForm) setFocus(next int) {
	if len(f.inputs) == 0 {
		return
	}
	if next < 0 {
		next = len(f.inputs) - 1
	}
	if next >= len(f.inputs) {
		next = 0
	}
	f.focus = next
	for i := range f.inputs {
		if i == next {
			f.inputs[i].Focus()
		} else {
			f.inputs[i].Blur()
		}
	}
}

func (m model) updateStoreForm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := &m.stores
	f := &s.form
	if m.busy && msg.Type != tea.KeyEsc {
		return m, nil // waiting for the server to answer the action
	}
	switch msg.Type {
	case tea.KeyEsc:
		s.form = storeForm{}
		return m, nil
	case tea.KeyTab, tea.KeyDown:
		f.setFocus(f.focus + 1)
		return m, nil
	case tea.KeyShiftTab, tea.KeyUp:
		f.setFocus(f.focus - 1)
		return m, nil
	case tea.KeyEnter:
		return m.submitStoreForm()
	case tea.KeyCtrlU:
		if f.focus < len(f.inputs) {
			f.inputs[f.focus].SetValue("")
		}
		return m, nil
	}
	if f.focus < len(f.inputs) {
		var cmd tea.Cmd
		f.inputs[f.focus], cmd = f.inputs[f.focus].Update(msg)
		return m, cmd
	}
	return m, nil
}

func (f *storeForm) value(name string) string {
	for i, n := range f.names {
		if n == name {
			return strings.TrimSpace(f.inputs[i].Value())
		}
	}
	return ""
}

type storeAction func(ctx context.Context, store *ring.Store) (string, error)

// build checks the form's values and returns the action they describe.
func (f *storeForm) build(engine string) (storeAction, error) {
	key := f.value("key")
	switch f.action {
	case "put", "get", "take", "inc":
		if key == "" {
			return nil, errors.New("key is required")
		}
	}

	switch f.action {
	case "push":
		element, err := parseStoreElement(f.value("element"))
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, store *ring.Store) (string, error) {
			res, err := store.Push(ctx, element)
			return "pushed element (" + res.Outcome + ")", err
		}, nil

	case "put":
		element, err := parseStoreElement(f.value("element"))
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, store *ring.Store) (string, error) {
			res, err := store.Put(ctx, key, element)
			return "put " + key + " (" + res.Outcome + ")", err
		}, nil

	case "pushheap":
		entryID := f.value("entryID")
		if entryID == "" {
			return nil, errors.New("entry id is required")
		}
		priority, err := strconv.ParseInt(f.value("priority"), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("priority must be an integer: %w", err)
		}
		element, err := parseStoreElement(f.value("element"))
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, store *ring.Store) (string, error) {
			res, err := store.PushHeap(ctx, entryID, priority, element)
			return fmt.Sprintf("pushed heap entry %s priority %d (%s)", entryID, priority, res.Outcome), err
		}, nil

	case "pop":
		count, err := parseCount(f.value("count"))
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, store *ring.Store) (string, error) {
			items, err := store.PopN(ctx, count)
			if err != nil {
				return "", err
			}
			if len(items) == 0 {
				return "pop: store is empty", nil
			}
			return fmt.Sprintf("popped %d: %s", len(items), compactRawList(items)), nil
		}, nil

	case "get":
		return func(ctx context.Context, store *ring.Store) (string, error) {
			raw, err := store.Get(ctx, key)
			return "get " + key + ": " + raw.String(), err
		}, nil

	case "take":
		return func(ctx context.Context, store *ring.Store) (string, error) {
			raw, err := store.Take(ctx, key)
			return "took " + key + ": " + raw.String(), err
		}, nil

	case "inc":
		increments, err := parseIncrements(f.value("increments"))
		if err != nil {
			return nil, err
		}
		if len(increments) == 0 {
			return nil, errors.New("increments must name at least one field")
		}
		return func(ctx context.Context, store *ring.Store) (string, error) {
			raw, res, err := store.IncAfter(ctx, key, increments)
			if len(raw) > 0 {
				return "incremented " + key + ": " + raw.String(), err
			}
			return "incremented " + key + " (" + res.Outcome + ")", err
		}, nil

	case "bulk":
		return buildBulk(engine, f.value("elements"))
	}
	return nil, fmt.Errorf("unknown action %q", f.action)
}

func buildBulk(engine, text string) (storeAction, error) {
	switch engine {
	case "fifoStore", "lifoStore":
		elements, err := parseElementList(text)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, store *ring.Store) (string, error) {
			res, err := store.PushMany(ctx, elements)
			return fmt.Sprintf("pushed %d elements (%s)", len(elements), res.Outcome), err
		}, nil
	case "hashStore", "btreeStore":
		entries, err := parseKeyedEntries(text)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, store *ring.Store) (string, error) {
			res, err := store.PutMany(ctx, entries)
			return fmt.Sprintf("put %d elements (%s)", len(entries), res.Outcome), err
		}, nil
	case "heapStore":
		entries, err := parseHeapEntries(text)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, store *ring.Store) (string, error) {
			res, err := store.PushHeapMany(ctx, entries)
			return fmt.Sprintf("pushed %d heap entries (%s)", len(entries), res.Outcome), err
		}, nil
	}
	return nil, errors.New("bulk actions need a fifo, lifo, hash, btree or heap store")
}

func (m model) submitStoreForm() (tea.Model, tea.Cmd) {
	s := &m.stores
	f := &s.form
	reads := f.action == "get"
	if !reads && !m.writeMode {
		return m.toggleWriteMode() // expired while the form was open
	}
	f.errMsg = ""
	action, err := f.build(s.engine)
	if err != nil {
		f.errMsg = err.Error()
		return m, nil
	}

	ref, client := s.ref(), m.client
	op := func(ctx context.Context) (string, error) { return action(ctx, ref.open(client)) }
	if reads {
		return m.run(op, model.afterStoreAction)
	}
	if f.action == "pop" && f.value("count") != "1" {
		return m.openInput("Confirm bulk pop",
			fmt.Sprintf("Pop %s elements from %s? Type yes to confirm.", f.value("count"), ref.field), "", false,
			func(mm model, value string) (tea.Model, tea.Cmd) {
				if strings.ToLower(strings.TrimSpace(value)) != "yes" {
					mm.errLine = "Pop cancelled; nothing was removed."
					return mm, nil
				}
				return mm.runWrite(op, model.afterStoreAction)
			})
	}
	return m.runWrite(op, model.afterStoreAction)
}

func (m model) viewStoreForm() string {
	s := m.stores
	f := &s.form
	var out strings.Builder
	out.WriteString(titleStyle.Render(f.title) + "  " + dimStyle.Render(s.database+"."+s.bucket+"/"+s.docID+"."+s.fieldName()+" ["+s.engine+"]"))
	out.WriteString("\n\n")
	for i := range f.inputs {
		style := labelStyle
		if i == f.focus {
			style = focusStyle
		}
		out.WriteString(style.Render(fmt.Sprintf("%-12s", f.names[i])))
		out.WriteString(" ")
		out.WriteString(f.inputs[i].View())
		out.WriteString("\n")
	}
	out.WriteString("\n")
	if f.errMsg != "" {
		out.WriteString(errStyle.Render(wrap(f.errMsg, max(40, m.width-4))))
		out.WriteString("\n")
	}
	out.WriteString(dimStyle.Render(wrap("Element, key and increments values are Extended JSON; e.g. {\"Item\": \"coffee\"}", max(40, m.width-4))))
	return out.String()
}

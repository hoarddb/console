package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/hoarddb/hoarddb-bson/bson"
	"github.com/hoarddb/hoarddb-go/ring"
)

const docsPageSize = 50

type docsModel struct {
	database   string
	bucket     string
	info       ring.BucketInfo
	entries    []ring.Entry
	more       bool
	cursor     []byte
	sel        int
	loading    bool
	filterBson bson.D
	filterText string
	compact    bool
	total      int64
	hasTotal   bool
	scan       scan[ring.Entry]
	form       docForm
	rawForm    rawDocForm
}

type docsMsg struct {
	info     ring.BucketInfo
	entries  []ring.Entry
	more     bool
	cursor   []byte
	appendTo bool
	total    int64
	hasTotal bool
	err      error
}

func newDocsModel(database, bucket string) docsModel {
	return docsModel{database: database, bucket: bucket}
}

// filterArg passes an empty filter to the driver as nil: a nil bson.D stored in
// an interface is not nil, and the driver would try to encode it.
func filterArg(filter bson.D) any {
	if len(filter) == 0 {
		return nil
	}
	return filter
}

func loadDocsCmd(client *ring.Client, database, bucket string, filter bson.D, cursor []byte, appendTo bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()

		msg := docsMsg{appendTo: appendTo}
		info, err := client.DescribeBucket(ctx, database, bucket)
		if err != nil {
			msg.err = err
			return msg
		}
		msg.info = info

		b := client.Bucket(database, bucket)
		if !appendTo {
			if total, err := b.Count(ctx, filterArg(filter)); err == nil {
				msg.total, msg.hasTotal = total, true
			}
		}
		page, err := b.List(ctx, filterArg(filter), ring.PageRequest{Limit: docsPageSize, Cursor: cursor})
		if err != nil {
			msg.err = err
			return msg
		}
		msg.entries = page.Entries
		msg.more = page.More
		msg.cursor = page.Cursor
		return msg
	}
}

// parseFilterSpec parses an equality filter such as "Name=Ada, Age=36".
// Values are read as Extended JSON when they parse as such, otherwise as
// plain strings.
func parseFilterSpec(text string) (bson.D, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	var filter bson.D
	for _, part := range splitTopLevel(text) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		field, rawValue, ok := strings.Cut(part, "=")
		field = strings.TrimSpace(field)
		rawValue = strings.TrimSpace(rawValue)
		if !ok || field == "" {
			return nil, fmt.Errorf("filter entry %q must be field=value", part)
		}
		value, set, err := parseEJSONValue(rawValue)
		if err != nil || !set {
			value, set = rawValue, rawValue != ""
		}
		if !set {
			value = ""
		}
		filter = append(filter, bson.E{Key: field, Value: value})
	}
	return filter, nil
}

func (m model) handleDocsMsg(msg docsMsg) (tea.Model, tea.Cmd) {
	m.busy = false
	d := &m.docs
	d.loading = false
	if msg.err != nil {
		m.errLine = msg.err.Error()
		return m, nil
	}
	d.info = msg.info
	if msg.appendTo {
		d.entries = mergeEntries(d.entries, msg.entries)
	} else {
		d.entries = msg.entries
		d.sel = 0
	}
	d.more = msg.more
	d.cursor = msg.cursor
	if !msg.appendTo && msg.hasTotal {
		d.total, d.hasTotal = msg.total, true
	}
	d.sel = clampCursor(d.sel, len(d.entries))
	return m, nil
}

// reloadDocs loads the first page again, keeping the active filter.
func (m model) reloadDocs() (tea.Model, tea.Cmd) {
	d := &m.docs
	m.busy = true
	d.loading = true
	return m, m.scoped(loadDocsCmd(m.client, d.database, d.bucket, d.filterBson, nil, false))
}

// afterDocWrite closes the form a write came from and shows the whole bucket,
// so the written document is not hidden by a filter.
func (m model) afterDocWrite() (tea.Model, tea.Cmd) {
	d := &m.docs
	d.form = docForm{}
	d.rawForm = rawDocForm{}
	d.filterBson = nil
	d.filterText = ""
	return m.reloadDocs()
}

// mergeEntries appends incoming to existing, skipping ids that are already
// there: a document found by a server lookup may also arrive with a later page.
func mergeEntries(existing, incoming []ring.Entry) []ring.Entry {
	seen := make(map[string]bool, len(existing))
	for _, entry := range existing {
		seen[entry.ID] = true
	}
	for _, entry := range incoming {
		if seen[entry.ID] {
			continue
		}
		seen[entry.ID] = true
		existing = append(existing, entry)
	}
	return existing
}

// scalarFields returns the declared scalar fields (no stores, no _id_).
func scalarFields(info ring.BucketInfo) []ring.FieldInfo {
	var out []ring.FieldInfo
	for _, f := range info.Fields {
		if f.Name == "_id_" || isStoreType(f.Type) {
			continue
		}
		out = append(out, f)
	}
	return out
}

func storeFields(info ring.BucketInfo) []ring.FieldInfo {
	var out []ring.FieldInfo
	for _, f := range info.Fields {
		if isStoreType(f.Type) {
			out = append(out, f)
		}
	}
	return out
}

func (m model) updateDocs(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	d := &m.docs

	// The edit form owns keys while it is open.
	if d.form.active {
		return m.updateDocForm(msg)
	}
	if d.rawForm.active {
		return m.updateRawForm(msg)
	}
	if d.scan.active {
		return m.updateDocScan(msg)
	}

	if msg.String() == "?" && !m.busy {
		m.overlay = overlayHelp
		return m, nil
	}
	if msg.String() == "esc" {
		m.show(screenBuckets)
		m.docs = docsModel{}
		return m, nil
	}
	if m.busy {
		return m, nil
	}
	if next, ok := navMove(msg.String(), d.sel, len(d.entries), 10); ok {
		d.sel = next
		return m, nil
	}

	switch msg.String() {
	case "w", "W":
		return m.toggleWriteMode()
	case "ctrl+s":
		return m.openDocScan()
	case "f":
		return m.openInput("Filter documents",
			"Equality filter: field=value, field2=value2 (empty clears). Values are Extended JSON; plain text is a string.",
			d.filterText, false,
			func(mm model, text string) (tea.Model, tea.Cmd) {
				text = strings.TrimSpace(text)
				dd := &mm.docs
				if text == "" {
					dd.filterBson = nil
					dd.filterText = ""
				} else {
					filter, err := parseFilterSpec(text)
					if err != nil {
						mm.errLine = err.Error()
						return mm, nil
					}
					dd.filterBson = filter
					dd.filterText = text
				}
				mm.errLine = ""
				mm.status = "Filter applied: " + text
				if text == "" {
					mm.status = "Filter cleared."
				}
				return mm.reloadDocs()
			})
	case "t":
		d.compact = !d.compact
		if d.compact {
			m.status = "JSON display: compact"
		} else {
			m.status = "JSON display: pretty"
		}
		return m, nil
	case "y":
		if len(d.entries) == 0 {
			return m, nil
		}
		entry := d.entries[d.sel]
		text := entry.Body.String()
		if !d.compact {
			text = prettyJSON(text)
		}
		if err := clipboard.WriteAll(text); err != nil {
			m.errLine = "copy to clipboard failed: " + err.Error()
			return m, nil
		}
		m.errLine = ""
		m.status = "Copied JSON of " + entry.ID + " to the clipboard."
		return m, nil
	case "up", "k":
		d.sel = moveCursor(d.sel, -1, len(d.entries))
	case "down", "j":
		d.sel = moveCursor(d.sel, 1, len(d.entries))
	case "r":
		m.errLine = ""
		m.status = ""
		return m.reloadDocs()
	case "l":
		if d.more {
			m.busy = true
			m.errLine = ""
			return m, m.scoped(loadDocsCmd(m.client, d.database, d.bucket, d.filterBson, d.cursor, true))
		}
	case "n":
		if !m.writeMode {
			return m.denyWrite()
		}
		d.form = newDocForm(d.info, "", "insert")
	case "e", "enter":
		if !m.writeMode {
			return m.denyWrite()
		}
		if len(d.entries) == 0 {
			return m, nil
		}
		entry := d.entries[d.sel]
		d.form = newDocForm(d.info, entry.ID, "edit")
		d.form.load(entry.Body)
	case "J":
		if !m.writeMode {
			return m.denyWrite()
		}
		if len(d.entries) == 0 {
			return m, nil
		}
		entry := d.entries[d.sel]
		d.rawForm = newRawForm(d.info, entry.ID, "edit", entry.Body)
	case "N":
		if !m.writeMode {
			return m.denyWrite()
		}
		d.rawForm = newRawForm(d.info, "", "insert", nil)
	case "d":
		if len(d.entries) == 0 {
			return m, nil
		}
		if !m.writeMode {
			return m.denyWrite()
		}
		entry := d.entries[d.sel]
		database, bucket, id := d.database, d.bucket, entry.ID
		return m.openInput("Delete document", fmt.Sprintf("Type the document id %q to confirm deleting it and all its stores.", id), "", false,
			func(mm model, confirm string) (tea.Model, tea.Cmd) {
				if confirm != id {
					mm.errLine = fmt.Sprintf("Confirmation %q does not match %q; nothing was deleted.", confirm, id)
					return mm, nil
				}
				return mm.runWrite(func(ctx context.Context) (string, error) {
					_, err := mm.client.Bucket(database, bucket).Entity(id).Delete(ctx)
					return "deleted " + database + "." + bucket + "/" + id, err
				}, model.afterDocWrite)
			})
	case "s", "S":
		if len(d.entries) == 0 {
			return m, nil
		}
		stores := storeFields(d.info)
		if len(stores) == 0 {
			m.errLine = fmt.Sprintf("bucket %s.%s declares no store fields", d.database, d.bucket)
			return m, nil
		}
		entry := d.entries[d.sel]
		m.show(screenStores)
		m.stores = newStoresModelWithFields(d.database, d.bucket, entry.ID, stores, 0)
		return m.reloadStore()
	}
	return m, nil
}

const docsHelp = "↑/↓ move · e edit · Ctrl+S search · f filter · t json · y copy · n new · N/J raw · s stores · d delete · r refresh · l more · w write mode · Esc back"

func (m model) viewDocs() string {
	d := m.docs
	if d.scan.active {
		return m.viewDocScan()
	}
	path := "buckets / " + d.bucket + " / documents"
	if d.hasTotal {
		path += fmt.Sprintf(" · %d docs", d.total)
	}
	if d.filterText != "" {
		path += " · filter: " + d.filterText
	}
	header := renderTopBar(d.database, path, m.addr, m.modeLabel(), m.width)
	footer := m.footer()

	if d.form.active {
		help := "Tab/↑/↓ move · Ctrl+U clear · Enter save · Esc cancel"
		if d.form.mode == "insert" {
			help = "Tab/↑/↓ move · Ctrl+U clear · Enter insert · Ctrl+S upsert · Esc cancel"
		}
		return renderLayout(m.width, m.height, header, m.viewDocForm(), footer, help)
	}
	if d.rawForm.active {
		help := "Ctrl+S save · Esc cancel"
		if d.rawForm.mode == "insert" {
			help = "Ctrl+S save · Tab switch id/editor · Esc cancel"
		}
		return renderLayout(m.width, m.height, header, m.viewRawForm(), footer, help)
	}

	bodyHeight := layoutBodyHeight(m.width, m.height, footer, docsHelp)
	return renderLayout(m.width, m.height, header, m.viewDocsSplit(bodyHeight), footer, docsHelp)
}

// viewDocsSplit draws the loaded documents on the data select screen (left)
// and the selected document's pretty-printed JSON on the data display screen
// (the dark grey pane on the right).
func (m model) viewDocsSplit(bodyHeight int) string {
	d := m.docs
	if d.loading && len(d.entries) == 0 {
		return m.spinner.View() + " loading documents..."
	}
	if len(d.entries) == 0 {
		return dimStyle.Render("No documents in this bucket. Press n to insert one, or Ctrl+S to search the whole bucket.")
	}

	leftWidth, rightWidth := splitWidths(m.width)
	innerWidth := max(8, rightWidth-2) // the pane has one column of padding each side

	// The data select screen lists only each document's primary key; the data
	// display screen shows the document itself.
	rows := make([]string, len(d.entries))
	for i, entry := range d.entries {
		rows[i] = entry.ID
	}
	left := renderList(rows, d.sel, bodyHeight, leftWidth)

	var right strings.Builder
	if d.sel >= 0 && d.sel < len(d.entries) {
		entry := d.entries[d.sel]
		title := "document " + entry.ID
		if d.compact {
			title += "  (compact)"
		}
		if d.more {
			title += "  (l loads more)"
		}
		right.WriteString(labelStyle.Render(truncate(title, innerWidth)))
		right.WriteString("\n")
		pretty := entry.Body.String()
		if !d.compact {
			pretty = prettyJSON(pretty)
		}
		for _, line := range strings.Split(pretty, "\n") {
			for _, wrapped := range wrapLine(line, innerWidth) {
				right.WriteString(textStyle.Render(wrapped))
				right.WriteString("\n")
			}
		}
		right.WriteString("\n")
		var storeNames []string
		for _, f := range storeFields(d.info) {
			storeNames = append(storeNames, f.Name+" ("+f.Type+")")
		}
		storeLine := "stores: none declared"
		if len(storeNames) > 0 {
			storeLine = "stores: " + strings.Join(storeNames, ", ")
		}
		// The declared store fields are white so they stand out on the dark pane.
		for _, line := range strings.Split(wrap(storeLine, innerWidth), "\n") {
			right.WriteString(whiteStyle.Render(line))
			right.WriteString("\n")
		}
	}
	return joinPanes(left, strings.TrimRight(right.String(), "\n"), leftWidth, rightWidth, bodyHeight)
}

// ---- dynamic field form ----

type formField struct {
	name     string
	typ      string
	input    textinput.Model
	wasSet   bool
	original string
}

type docForm struct {
	active     bool
	mode       string // insert | edit
	id         string // the document being edited
	idInput    textinput.Model
	fields     []formField
	focus      int
	errMsg     string
	idEditable bool
}

// docInputWidth leaves room for the name and type columns on an 80 column screen.
const docInputWidth = 44

func newDocForm(info ring.BucketInfo, id, mode string) docForm {
	f := docForm{active: true, mode: mode, id: id, idEditable: mode == "insert"}
	f.idInput = styledInput(textinput.New())
	f.idInput.Placeholder = "document id"
	f.idInput.CharLimit = 512
	f.idInput.Width = docInputWidth
	f.idInput.SetValue(id)
	f.fields = make([]formField, 0, len(scalarFields(info)))
	for _, decl := range scalarFields(info) {
		in := styledInput(textinput.New())
		in.Placeholder = placeholderForType(decl.Type)
		in.CharLimit = 0 // a limit would cut stored values when they are loaded
		in.Width = docInputWidth
		f.fields = append(f.fields, formField{name: decl.Name, typ: decl.Type, input: in})
	}
	f.setFocus(0)
	return f
}

func placeholderForType(typ string) string {
	switch typ {
	case "string":
		return "text"
	case "int", "int32", "int64":
		return "42"
	case "double":
		return "1.5"
	case "decimal":
		return `{"$numberDecimal":"19.99"}`
	case "bool":
		return "true"
	case "datetime":
		return `{"$date":"2026-12-01T18:30:00Z"}`
	case "uuid":
		return `{"$uuid":"0192a3b4-c5d6-7890-abcd-ef1234567890"}`
	case "objectid":
		return `{"$oid":"507f1f77bcf86cd799439011"}`
	case "object":
		return `{"City":"Tirana"}`
	case "array":
		return `["talk","free"]`
	case "binary":
		return `{"$binary":{"base64":"aGk=","subType":"00"}}`
	default:
		return "Extended JSON value (empty = unset)"
	}
}

// templateValue is a valid Extended JSON sample for the raw insert template.
func templateValue(typ string) string {
	sample := placeholderForType(typ)
	if typ == "string" {
		return `"text"`
	}
	if _, _, err := parseEJSONValue(sample); err != nil {
		return "null"
	}
	return sample
}

func (f *docForm) load(body bson.Raw) {
	vals := docValueMap(body)
	for i := range f.fields {
		v, ok := vals[f.fields[i].name]
		if ok {
			f.fields[i].wasSet = true
			f.fields[i].original = v
			f.fields[i].input.SetValue(v)
		}
	}
}

func (f *docForm) focusCount() int {
	n := len(f.fields)
	if f.idEditable {
		n++
	}
	return n
}

// fieldIndex is the index in fields of the focused input; the id input, when
// editable, comes first and gives -1.
func (f *docForm) fieldIndex() int {
	if f.idEditable {
		return f.focus - 1
	}
	return f.focus
}

func (f *docForm) setFocus(next int) {
	n := f.focusCount()
	if n == 0 {
		f.focus = 0
		return
	}
	if next < 0 {
		next = n - 1
	}
	if next >= n {
		next = 0
	}
	f.focus = next
	if f.idEditable {
		f.idInput.Blur()
	}
	for i := range f.fields {
		f.fields[i].input.Blur()
	}
	if f.idEditable && f.focus == 0 {
		f.idInput.Focus()
		return
	}
	idx := f.fieldIndex()
	if idx >= 0 && idx < len(f.fields) {
		f.fields[idx].input.Focus()
	}
}

func (m model) updateDocForm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	d := &m.docs
	f := &d.form
	if m.busy && msg.Type != tea.KeyEsc {
		return m, nil // waiting for the server to answer the save
	}
	switch msg.Type {
	case tea.KeyEsc:
		d.form = docForm{}
		return m, nil
	case tea.KeyTab, tea.KeyDown:
		f.setFocus(f.focus + 1)
		return m, nil
	case tea.KeyShiftTab, tea.KeyUp:
		f.setFocus(f.focus - 1)
		return m, nil
	case tea.KeyEnter:
		return m.submitDocForm(false)
	case tea.KeyCtrlS:
		if f.mode == "insert" {
			return m.submitDocForm(true)
		}
		return m.submitDocForm(false)
	case tea.KeyCtrlU:
		if f.idEditable && f.focus == 0 {
			f.idInput.SetValue("")
		} else if idx := f.fieldIndex(); idx >= 0 && idx < len(f.fields) {
			f.fields[idx].input.SetValue("")
		}
		return m, nil
	}
	if f.idEditable && f.focus == 0 {
		var cmd tea.Cmd
		f.idInput, cmd = f.idInput.Update(msg)
		return m, cmd
	}
	idx := f.fieldIndex()
	if idx >= 0 && idx < len(f.fields) {
		var cmd tea.Cmd
		f.fields[idx].input, cmd = f.fields[idx].input.Update(msg)
		return m, cmd
	}
	return m, nil
}

// parseFieldValue reads what was typed for a field of type typ. A string field
// takes text literally, so 42 stays text; quoted JSON strings and null are read
// as Extended JSON.
func parseFieldValue(typ, text string) (value any, set bool, err error) {
	trimmed := strings.TrimSpace(text)
	if typ != "string" || trimmed == "" || trimmed == "null" || trimmed[0] == '"' {
		return parseEJSONValue(text)
	}
	return text, true, nil
}

// changes parses the form and returns the fields that differ from the stored
// document. In an insert form every filled field is a change.
func (f *docForm) changes() (set bson.D, unset []string, err error) {
	for _, field := range f.fields {
		raw := field.input.Value()
		if field.wasSet && raw == field.original {
			continue
		}
		value, isSet, err := parseFieldValue(field.typ, raw)
		if err != nil {
			return nil, nil, fmt.Errorf("field %s: %w", field.name, err)
		}
		if !isSet {
			if field.wasSet {
				unset = append(unset, field.name)
			}
			continue
		}
		if field.wasSet {
			// The same value written another way, such as Ada for "Ada".
			before, _, err := parseEJSONValue(field.original)
			if err == nil && valueString(before) == valueString(value) {
				continue
			}
		}
		set = append(set, bson.E{Key: field.name, Value: value})
	}
	return set, unset, nil
}

func (m model) submitDocForm(upsert bool) (tea.Model, tea.Cmd) {
	if !m.writeMode {
		return m.toggleWriteMode() // expired while the form was open
	}
	d := &m.docs
	f := &d.form
	f.errMsg = ""

	id := f.id
	if f.mode == "insert" {
		id = strings.TrimSpace(f.idInput.Value())
		if id == "" {
			f.errMsg = "Document id is required."
			return m, nil
		}
	}
	set, unset, err := f.changes()
	if err != nil {
		f.errMsg = err.Error()
		return m, nil
	}

	entity := m.client.Bucket(d.database, d.bucket).Entity(id)
	target := d.database + "." + d.bucket + "/" + id
	if f.mode == "insert" {
		doc := ring.Doc{}
		for _, e := range set {
			doc[e.Key] = e.Value
		}
		return m.runWrite(func(ctx context.Context) (string, error) {
			write := entity.Insert
			if upsert {
				write = entity.Upsert
			}
			res, err := write(ctx, doc)
			return "wrote " + target + " (" + res.Outcome + ")", err
		}, model.afterDocWrite)
	}

	if len(set) == 0 && len(unset) == 0 {
		f.errMsg = "No field changed."
		return m, nil
	}
	return m.runWrite(func(ctx context.Context) (string, error) {
		res, err := entity.Update(ctx, ring.Update{Set: set, Unset: unset})
		return "updated " + target + " (" + res.Outcome + ")", err
	}, model.afterDocWrite)
}

func (m model) viewDocForm() string {
	d := m.docs
	f := &d.form
	var out strings.Builder
	if f.mode == "insert" {
		out.WriteString(titleStyle.Render("New document") + "  " + dimStyle.Render(d.database+"."+d.bucket))
	} else {
		out.WriteString(titleStyle.Render("Edit document") + "  " + dimStyle.Render(d.database+"."+d.bucket+"/"+f.id))
	}
	out.WriteString("\n\n")

	row := func(label, typ, value string, focused bool) {
		style := labelStyle
		if focused {
			style = focusStyle
		}
		out.WriteString(style.Render(fmt.Sprintf("%-18s", label)))
		if typ != "" {
			out.WriteString(dimStyle.Render(fmt.Sprintf(" %-12s ", typ)))
		} else {
			out.WriteString(" " + strings.Repeat(" ", 12) + " ")
		}
		out.WriteString(value)
		out.WriteString("\n")
	}

	if f.idEditable {
		row("_id_", "string", f.idInput.View(), f.focus == 0)
	} else {
		row("_id_", "string", textStyle.Render(f.id)+"  "+dimStyle.Render("(fixed)"), false)
	}

	for i := range f.fields {
		focused := f.focus == i+boolInt(f.idEditable)
		row(f.fields[i].name, f.fields[i].typ, f.fields[i].input.View(), focused)
	}

	if len(f.fields) == 0 {
		out.WriteString(dimStyle.Render("This bucket declares no scalar fields."))
		out.WriteString("\n")
	}

	out.WriteString("\n")
	if f.errMsg != "" {
		out.WriteString(errStyle.Render(wrap(f.errMsg, max(40, m.width-4))))
		out.WriteString("\n")
	}
	out.WriteString(dimStyle.Render(wrap("Values are Extended JSON; string fields take plain text. Leave a field empty to leave it unset; write null to store null.", max(40, m.width-4))))
	return out.String()
}

func valueString(v any) string {
	raw, err := bson.Marshal(bson.D{{Key: "v", Value: v}})
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return bson.Raw(raw).Lookup("v").String()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---- raw JSON document editor ----

type rawDocForm struct {
	active   bool
	mode     string
	id       string   // the document being edited
	original bson.Raw // its body when the editor was opened
	idInput  textinput.Model
	area     textarea.Model
	errMsg   string
}

func newRawForm(info ring.BucketInfo, id, mode string, body bson.Raw) rawDocForm {
	f := rawDocForm{active: true, mode: mode, id: id, original: body}
	f.idInput = styledInput(textinput.New())
	f.idInput.Placeholder = "document id"
	f.idInput.CharLimit = 512
	f.idInput.Width = inputWidth
	f.idInput.SetValue(id)
	f.area = textarea.New()
	f.area.Placeholder = `{"_id_": "ada", "Name": "Ada"}`
	f.area.ShowLineNumbers = false
	f.area.CharLimit = 0 // no limits: they would cut the document being edited
	f.area.MaxHeight = 0
	f.area.FocusedStyle.Base = textStyle
	f.area.BlurredStyle.Base = textStyle
	f.area.FocusedStyle.Placeholder = dimStyle
	f.area.BlurredStyle.Placeholder = dimStyle
	if len(body) > 0 {
		f.area.SetValue(body.String())
	} else if len(scalarFields(info)) > 0 {
		var parts []string
		parts = append(parts, `"_id_": ""`)
		for _, decl := range scalarFields(info) {
			parts = append(parts, fmt.Sprintf("%q: %s", decl.Name, templateValue(decl.Type)))
		}
		f.area.SetValue("{" + strings.Join(parts, ", ") + "}")
	}
	if mode == "insert" {
		f.idInput.Focus()
	} else {
		f.area.Focus()
	}
	return f
}

func (m model) updateRawForm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	d := &m.docs
	f := &d.rawForm
	if m.busy && msg.Type != tea.KeyEsc {
		return m, nil // waiting for the server to answer the save
	}
	switch msg.Type {
	case tea.KeyEsc:
		d.rawForm = rawDocForm{}
		return m, nil
	case tea.KeyCtrlS:
		return m.submitRawForm()
	case tea.KeyTab:
		if f.mode != "insert" {
			return m, nil // the id is fixed, so there is nothing to switch to
		}
		if f.idInput.Focused() {
			f.idInput.Blur()
			f.area.Focus()
		} else {
			f.area.Blur()
			f.idInput.Focus()
		}
		return m, nil
	}
	if f.idInput.Focused() {
		var cmd tea.Cmd
		f.idInput, cmd = f.idInput.Update(msg)
		return m, cmd
	}
	var cmd tea.Cmd
	f.area, cmd = f.area.Update(msg)
	return m, cmd
}

func (m model) submitRawForm() (tea.Model, tea.Cmd) {
	if !m.writeMode {
		return m.toggleWriteMode() // expired while the editor was open
	}
	d := &m.docs
	f := &d.rawForm
	f.errMsg = ""

	v, _, err := parseEJSONValue(f.area.Value())
	if err != nil {
		f.errMsg = "Document: " + err.Error()
		return m, nil
	}
	doc, ok := v.(bson.D)
	if !ok {
		f.errMsg = "The document must be a JSON object."
		return m, nil
	}
	if f.mode == "insert" {
		return m.insertRawDoc(doc)
	}

	update, err := rawChanges(f.id, f.original, doc, scalarFields(d.info))
	if err != nil {
		f.errMsg = err.Error()
		return m, nil
	}
	if len(update.Set) == 0 && len(update.Unset) == 0 {
		f.errMsg = "No field changed."
		return m, nil
	}
	entity := m.client.Bucket(d.database, d.bucket).Entity(f.id)
	target := d.database + "." + d.bucket + "/" + f.id
	return m.runWrite(func(ctx context.Context) (string, error) {
		res, err := entity.Update(ctx, update)
		return "updated " + target + " (" + res.Outcome + ")", err
	}, model.afterDocWrite)
}

func (m model) insertRawDoc(doc bson.D) (tea.Model, tea.Cmd) {
	d := &m.docs
	f := &d.rawForm
	fields := ring.Doc{}
	id := ""
	for _, e := range doc {
		if e.Key != "_id_" {
			fields[e.Key] = e.Value
			continue
		}
		text, ok := e.Value.(string)
		if !ok {
			f.errMsg = "_id_ must be a JSON string."
			return m, nil
		}
		id = text
	}
	if id == "" {
		id = strings.TrimSpace(f.idInput.Value())
	}
	if id == "" {
		f.errMsg = "Document id is required (_id_ in the JSON or the id field)."
		return m, nil
	}
	entity := m.client.Bucket(d.database, d.bucket).Entity(id)
	target := d.database + "." + d.bucket + "/" + id
	return m.runWrite(func(ctx context.Context) (string, error) {
		res, err := entity.Insert(ctx, fields)
		return "wrote " + target + " (" + res.Outcome + ")", err
	}, model.afterDocWrite)
}

// rawChanges compares an edited document with the stored one. Only declared
// scalar fields can be updated; a change to anything else is refused rather
// than dropped.
func rawChanges(id string, original bson.Raw, edited bson.D, scalars []ring.FieldInfo) (ring.Update, error) {
	var update ring.Update
	var stored bson.D
	if err := bson.Unmarshal(original, &stored); err != nil {
		return update, fmt.Errorf("the stored document could not be read: %w", err)
	}
	declared := map[string]bool{}
	for _, field := range scalars {
		declared[field.Name] = true
	}

	for _, e := range edited {
		before, had := lookup(stored, e.Key)
		if had && valueString(before) == valueString(e.Value) {
			continue
		}
		if e.Key == "_id_" {
			if e.Value == any(id) {
				continue
			}
			return update, errors.New("_id_ cannot be changed; insert a new document instead")
		}
		if !declared[e.Key] {
			return update, fmt.Errorf("%s is not a declared scalar field, so it cannot be changed here", e.Key)
		}
		update.Set = append(update.Set, e)
	}
	for _, e := range stored {
		if _, kept := lookup(edited, e.Key); kept || e.Key == "_id_" {
			continue
		}
		if !declared[e.Key] {
			return update, fmt.Errorf("%s is not a declared scalar field, so it cannot be removed here", e.Key)
		}
		update.Unset = append(update.Unset, e.Key)
	}
	return update, nil
}

func (m model) viewRawForm() string {
	d := m.docs
	f := &d.rawForm
	var out strings.Builder
	if f.mode == "insert" {
		out.WriteString(titleStyle.Render("New document (raw Extended JSON)") + "  " + dimStyle.Render(d.database+"."+d.bucket))
	} else {
		out.WriteString(titleStyle.Render("Edit document (raw Extended JSON)") + "  " + dimStyle.Render(d.database+"."+d.bucket+"/"+f.id))
	}
	out.WriteString("\n\n")
	if f.mode == "insert" {
		style := labelStyle
		if f.idInput.Focused() {
			style = focusStyle
		}
		out.WriteString(style.Render(fmt.Sprintf("%-16s", "_id_")))
		out.WriteString(" " + f.idInput.View() + "\n\n")
	}
	area := f.area
	area.SetWidth(max(40, min(100, m.width-6)))
	area.SetHeight(max(6, min(20, m.height-14)))
	out.WriteString(area.View())
	out.WriteString("\n\n")
	if f.errMsg != "" {
		out.WriteString(errStyle.Render(wrap(f.errMsg, max(40, m.width-4))))
		out.WriteString("\n")
	}
	out.WriteString(dimStyle.Render("Extended JSON, e.g. {\"_id_\": \"ada\", \"Name\": \"Ada\", \"Starts\": {\"$date\": \"2026-12-01T18:30:00Z\"}}"))
	return out.String()
}

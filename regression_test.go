package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/hoarddb/hoarddb-bson/bson"
	"github.com/hoarddb/hoarddb-go/ring"
	"github.com/muesli/termenv"
)

var (
	keyEnter = tea.KeyMsg{Type: tea.KeyEnter}
	keyEsc   = tea.KeyMsg{Type: tea.KeyEsc}
	keyTab   = tea.KeyMsg{Type: tea.KeyTab}
	keyDown  = tea.KeyMsg{Type: tea.KeyDown}
	keySpace = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
)

func typed(text string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text)}
}

// send feeds messages through Update and returns the last command unexecuted.
func send(m model, msgs ...tea.Msg) (model, tea.Cmd) {
	var cmd tea.Cmd
	for _, msg := range msgs {
		var next tea.Model
		next, cmd = m.Update(msg)
		m = next.(model)
	}
	return m, cmd
}

func rawDoc(t *testing.T, doc bson.D) bson.Raw {
	t.Helper()
	raw, err := bson.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func writableModel(s screen) model {
	m := newModel()
	m.width, m.height, m.screen = 120, 30, s
	m.writeMode, m.writeTouched = true, time.Now()
	return m
}

// docsScreen is a documents screen on app.User, which declares Name and Age.
func docsScreen(t *testing.T, ids ...string) model {
	t.Helper()
	m := writableModel(screenDocs)
	m.docs = newDocsModel("app", "User")
	m.docs.info = ring.BucketInfo{Fields: []ring.FieldInfo{{Name: "Name", Type: "string"}, {Name: "Age", Type: "int"}}}
	for _, id := range ids {
		m.docs.entries = append(m.docs.entries, ring.Entry{ID: id, Body: rawDoc(t, bson.D{{Key: "Name", Value: "name of " + id}})})
	}
	return m
}

func hashStoreScreen(t *testing.T, keys ...string) model {
	t.Helper()
	m := writableModel(screenStores)
	m.stores = newStoresModelWithFields("app", "User", "ada", []ring.FieldInfo{{Name: "Cart", Type: "hashStore"}}, 0)
	for i, key := range keys {
		m.stores.elements = append(m.stores.elements, storeElement{Index: i, Key: key, Body: rawDoc(t, bson.D{{Key: "n", Value: i}})})
	}
	return m
}

func TestPromptAcceptsSpaces(t *testing.T) {
	m, _ := send(writableModel(screenBuckets), typed("n"), typed("my"), keySpace, typed("bucket"))
	if m.input.value != "my bucket" {
		t.Fatalf("prompt value = %q, want %q", m.input.value, "my bucket")
	}
}

func TestQuestionMarkClosesHelp(t *testing.T) {
	m, _ := send(writableModel(screenBuckets), typed("?"), typed("?"))
	if m.overlay != overlayNone {
		t.Fatal("? should close the help it opened")
	}
}

func TestFormKeepsItsDocumentWhenTheListReloads(t *testing.T) {
	m, _ := send(docsScreen(t, "one"), typed("J"))
	m, _ = send(m, docsMsg{info: m.docs.info, entries: docsScreen(t, "two").docs.entries})
	m.docs.rawForm.area.SetValue(`{"Name": "name of two"}`)
	// Against "two" this is no change; against "one" it is an edit to send.
	m, cmd := send(m, tea.KeyMsg{Type: tea.KeyCtrlS})
	if cmd == nil {
		t.Fatalf("edit was compared with the reloaded row, not the opened document: %q", m.docs.rawForm.errMsg)
	}
}

func TestExpiredWriteModeBlocksAnOpenConfirmation(t *testing.T) {
	m, _ := send(docsScreen(t, "one"), typed("d"), typed("one"))
	m.writeTouched = time.Now().Add(-2 * writeIdleTimeout)
	m, cmd := send(m, writeIdleMsg{}, keyEnter)
	if cmd != nil || m.busy {
		t.Fatal("delete was sent after write mode expired")
	}
}

func TestExpiredWriteModeKeepsAnOpenForm(t *testing.T) {
	m, _ := send(docsScreen(t, "one"), typed("e"))
	m.docs.form.fields[0].input.SetValue("renamed")
	m.writeTouched = time.Now().Add(-2 * writeIdleTimeout)
	m, _ = send(m, writeIdleMsg{}, keyEnter)
	if m.busy {
		t.Fatal("edit was sent after write mode expired")
	}
	if !m.docs.form.active || m.overlay != overlayInput {
		t.Fatalf("want the form kept behind the write-mode prompt, form=%v overlay=%v", m.docs.form.active, m.overlay)
	}
}

func TestSelectedRowIsAlwaysVisible(t *testing.T) {
	ids := make([]string, 60)
	for i := range ids {
		ids[i] = fmt.Sprintf("doc-%02d", i)
	}
	m := docsScreen(t, ids...)
	for i, id := range ids {
		m.docs.sel = i
		if !strings.Contains(m.View(), "▸ "+id) {
			t.Errorf("selected row %s is off screen", id)
		}
	}
}

func TestRawInsertTemplateIsValidForEveryType(t *testing.T) {
	m := docsScreen(t)
	m.docs.info.Fields = nil
	for _, typ := range []string{"string", "int", "int64", "double", "decimal", "bool", "datetime", "uuid", "objectid", "object", "array", "binary", "other"} {
		m.docs.info.Fields = append(m.docs.info.Fields, ring.FieldInfo{Name: "F" + typ, Type: typ})
	}
	m, _ = send(m, typed("N"))
	if _, _, err := parseEJSONValue(m.docs.rawForm.area.Value()); err != nil {
		t.Fatalf("template does not parse: %v\n%s", err, m.docs.rawForm.area.Value())
	}
}

func TestStoreFormsPrefillTheHighlightedKey(t *testing.T) {
	for _, action := range []string{"o", "g", "i"} {
		m, _ := send(hashStoreScreen(t, "first", "second"), keyTab, keyDown, typed(action))
		if got := m.stores.form.inputs[0].Value(); got != "second" {
			t.Errorf("%s: key = %q, want the highlighted %q", action, got, "second")
		}
	}
}

func TestTakePrefillsNothingWithoutAHighlight(t *testing.T) {
	m, _ := send(hashStoreScreen(t, "first", "second"), typed("o"))
	if got := m.stores.form.inputs[0].Value(); got != "" {
		t.Fatalf("take prefilled %q although no element is highlighted", got)
	}
}

func TestRawEditTabKeepsFocusInTheEditor(t *testing.T) {
	m, _ := send(docsScreen(t, "one"), typed("J"), keyTab)
	if !m.docs.rawForm.area.Focused() {
		t.Fatal("Tab moved focus to an id field that is not shown")
	}
}

func TestFailedSaveKeepsTheForm(t *testing.T) {
	m, _ := send(docsScreen(t, "one"), typed("e"))
	m.docs.form.fields[0].input.SetValue("renamed")
	m, _ = send(m, keyEnter)
	if !m.busy {
		t.Fatalf("edit was not sent: %q", m.docs.form.errMsg)
	}
	m, _ = send(m, opResultMsg{err: errors.New("refused")})
	if !m.docs.form.active || m.docs.form.fields[0].input.Value() != "renamed" {
		t.Fatal("the typed values were lost when the server refused the write")
	}
}

func TestLongValuesAreNotCut(t *testing.T) {
	m := docsScreen(t, "one")
	m.docs.entries[0].Body = rawDoc(t, bson.D{{Key: "Name", Value: strings.Repeat("x", 20000)}})
	form, _ := send(m, typed("e"))
	if got := len(form.docs.form.fields[0].input.Value()); got != 20002 {
		t.Errorf("form holds %d characters, want 20002", got)
	}
	raw, _ := send(m, typed("J"))
	if got, want := raw.docs.rawForm.area.Value(), m.docs.entries[0].Body.String(); got != want {
		t.Errorf("raw editor holds %d characters, want %d", len(got), len(want))
	}
}

func TestObjectKeyOrderIsKept(t *testing.T) {
	v, _, err := parseEJSONValue(`{"z": {"y": 1, "b": 2}, "a": [{"d": 1, "c": 2}]}`)
	if err != nil {
		t.Fatal(err)
	}
	got := valueString(v)
	for _, pair := range [][2]string{{`"z"`, `"a"`}, {`"y"`, `"b"`}, {`"d"`, `"c"`}} {
		if strings.Index(got, pair[0]) > strings.Index(got, pair[1]) {
			t.Errorf("%s moved behind %s in %s", pair[0], pair[1], got)
		}
	}
}

func TestValueRejectsTrailingFields(t *testing.T) {
	if v, _, err := parseEJSONValue(`1, "extra": 2`); err == nil {
		t.Fatalf("accepted as %v", v)
	}
}

func TestRawEditRefusesUndeclaredFields(t *testing.T) {
	m, _ := send(docsScreen(t, "one"), typed("J"))
	m.docs.rawForm.area.SetValue(`{"Name": "new", "Typo": 1}`)
	m, _ = send(m, tea.KeyMsg{Type: tea.KeyCtrlS})
	if m.busy || !strings.Contains(m.docs.rawForm.errMsg, "Typo") {
		t.Fatalf("undeclared field was dropped silently: busy=%v err=%q", m.busy, m.docs.rawForm.errMsg)
	}
}

func TestHeapPriorityMustBeWhole(t *testing.T) {
	if got, err := parseHeapEntries(`[{"entryID":"a","priority":2.9,"element":{"x":1}}]`); err == nil {
		t.Fatalf("priority 2.9 was accepted as %d", got[0].Priority)
	}
}

func TestCompactJSONKeepsValues(t *testing.T) {
	if got := compactJSON(`{"note": "a  b"}`); !strings.Contains(got, "a  b") {
		t.Fatalf("spaces inside a value were changed: %s", got)
	}
}

func TestPlainThemeButtonHasNoColour(t *testing.T) {
	profile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	applyPalette(plainPalette())
	defer func() {
		lipgloss.SetColorProfile(profile)
		applyPalette(defaultPalette())
	}()
	focused := renderButton("Submit", true, false)
	if strings.Contains(focused, "38;2") || focused == renderButton("Submit", false, false) {
		t.Fatalf("focused button should stand out without colour: %q", focused)
	}
}

func TestLoginLoadsTheFirstDatabaseDetails(t *testing.T) {
	m, cmd := send(newModel(), dialResultMsg{databases: []ring.DatabaseSummary{{Name: "app"}}})
	if cmd == nil || m.dbInfoFor != "app" {
		t.Fatalf("details of the selected database were not requested: %q", m.dbInfoFor)
	}
}

func TestFormHelpIsNotCutOff(t *testing.T) {
	m, _ := send(docsScreen(t, "one"), typed("e"))
	m.width = 80
	for _, line := range strings.Split(m.viewDocForm(), "\n") {
		if w := lipgloss.Width(line); w > m.width {
			t.Errorf("line is %d columns wide on an %d column screen: %q", w, m.width, line)
		}
	}
}

func usersScreen() model {
	m := writableModel(screenUsers)
	m.users.users = []ring.UserInfo{{
		Name:    "ada",
		Enabled: true,
		Roles:   []ring.UserGrant{{Role: "reader", DB: "app"}},
	}}
	return m
}

func TestRoleDialogsShowRoleGuide(t *testing.T) {
	roles := []string{"reader", "writer", "db-manager", "user-manager", "cluster-manager", "backup-operator", "restore-operator", "root"}
	checkGuide := func(label string, m model) {
		t.Helper()
		if m.overlay != overlayInput || m.input.guide == "" {
			t.Fatalf("%s: role guide was not shown (overlay=%v)", label, m.overlay)
		}
		view := m.viewOverlay()
		for _, role := range roles {
			if !strings.Contains(m.input.guide, role) || !strings.Contains(view, role) {
				t.Errorf("%s: guide does not mention %q", label, role)
			}
		}
		if !strings.Contains(view, "every database") {
			t.Errorf("%s: guide does not explain the database scope", label)
		}
	}

	for _, key := range []string{"g", "R"} {
		m, _ := send(usersScreen(), typed(key))
		checkGuide(key, m)
	}

	m, _ := send(usersScreen(), typed("n"), typed("grace"), keyEnter, typed("password"), keyEnter)
	checkGuide("new user roles", m)

	// Input dialogs unrelated to roles stay compact.
	other, _ := send(writableModel(screenBuckets), typed("n"))
	if other.input.guide != "" {
		t.Fatalf("new bucket prompt should not show the role guide: %q", other.input.guide)
	}
}

func TestRoleGuideFitsTheDialog(t *testing.T) {
	roles := []string{"reader", "writer", "db-manager", "user-manager", "cluster-manager", "backup-operator", "restore-operator", "root"}
	for _, width := range []int{60, 80, 120} {
		m, _ := send(usersScreen(), typed("g"))
		m.width, m.height = width, 40
		view := m.viewOverlay()
		for _, line := range strings.Split(view, "\n") {
			if w := lipgloss.Width(line); w > width {
				t.Errorf("width %d: line is %d columns wide: %q", width, w, line)
			}
		}
		for _, role := range roles {
			if !strings.Contains(view, role) {
				t.Errorf("width %d: role %q is missing from the dialog", width, role)
			}
		}
	}
}

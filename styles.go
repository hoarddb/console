package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/hoarddb/hoarddb-bson/bson"
)

const (
	opTimeout   = 30 * time.Second
	defaultAddr = "127.0.0.1:7433"
)

// The palette and the wordmark mirror the hoardDB CLI's default theme
// (hoardDB/cli/theme.go). Theme files may override any of these colours; see
// THEMING.md.
var (
	cliBrand       = "#f1efe8"
	cliAccent      = "#a99cf5"
	cliDatabase    = "#6f63d6"
	cliError       = "#f07178"
	cliWhite       = "#ffffff"
	paneBackground = "#262626"
	dimColor       = "245"
)

var (
	textStyle     lipgloss.Style
	whiteStyle    lipgloss.Style
	titleStyle    lipgloss.Style
	brandStyle    lipgloss.Style
	databaseStyle lipgloss.Style
	labelStyle    lipgloss.Style
	focusStyle    lipgloss.Style
	helpStyle     lipgloss.Style
	helpKeyStyle  lipgloss.Style
	helpTextStyle lipgloss.Style
	errStyle      lipgloss.Style
	okStyle       lipgloss.Style
	warnStyle     lipgloss.Style
	dimStyle      lipgloss.Style
	selectedStyle lipgloss.Style
	boxStyle      = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(1, 2)
	modalStyle    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(1, 2)
)

// themeStyle builds a style for a theme colour, skipping empty colours so the
// plain theme draws with the terminal's own defaults.
func themeStyle(fg string, bold bool) lipgloss.Style {
	s := lipgloss.NewStyle()
	if bold {
		s = s.Bold(true)
	}
	if fg != "" {
		s = s.Foreground(lipgloss.Color(fg))
	}
	return s
}

func withBackground(s lipgloss.Style, bg string) lipgloss.Style {
	if bg != "" {
		return s.Background(lipgloss.Color(bg))
	}
	return s
}

// applyTheme rebuilds every named style from the current palette.
func applyTheme() {
	textStyle = themeStyle(cliAccent, false)
	whiteStyle = themeStyle(cliWhite, false)
	titleStyle = themeStyle(cliAccent, true)
	brandStyle = themeStyle(cliBrand, false)
	databaseStyle = themeStyle(cliDatabase, false)
	labelStyle = themeStyle(cliAccent, false)
	focusStyle = themeStyle(cliAccent, true)
	helpStyle = themeStyle(cliWhite, false)
	helpKeyStyle = withBackground(themeStyle(cliAccent, true), paneBackground)
	helpTextStyle = withBackground(themeStyle(cliWhite, false), paneBackground)
	errStyle = themeStyle(cliError, false)
	okStyle = themeStyle(cliAccent, true)
	warnStyle = themeStyle(cliBrand, false)
	dimStyle = themeStyle(dimColor, false)
	selectedStyle = themeStyle(cliAccent, true)
}

func init() { applyTheme() }

// styledInput applies the CLI palette to a text input: typed text and the
// prompt in the accent, hints in the dim style.
func styledInput(t textinput.Model) textinput.Model {
	t.PromptStyle = titleStyle
	t.TextStyle = textStyle
	t.PlaceholderStyle = dimStyle
	t.Cursor.Style = titleStyle
	return t
}

// listWindow returns the slice bounds that keep cursor visible in height rows.
func listWindow(count, cursor, height int) (start, end int) {
	if count <= 0 {
		return 0, 0
	}
	if height < 1 {
		height = 1
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= count {
		cursor = count - 1
	}
	start = 0
	if cursor >= height {
		start = cursor - height + 1
	}
	if start+height > count {
		start = count - height
		if start < 0 {
			start = 0
		}
	}
	end = start + height
	if end > count {
		end = count
	}
	return start, end
}

// renderList draws the rows around the selected one, using at most height lines
// including the "more" hints.
func renderList(lines []string, cursor, height, width int) string {
	return renderRows(len(lines), func(i int) string { return lines[i] }, cursor, height, width, textStyle, true)
}

// renderRows is renderList for rows that are costly to format: row is called
// only for the rows on screen. Without marked, no row is shown as selected.
func renderRows(count int, row func(int) string, cursor, height, width int, style lipgloss.Style, marked bool) string {
	if count == 0 {
		return dimStyle.Render("  (empty)")
	}
	width = max(8, width)
	hints := count > height && height >= 3
	if hints {
		height -= 2
	}
	start, end := listWindow(count, cursor, height)
	lines := make([]string, 0, end-start+2)
	if hints && start > 0 {
		lines = append(lines, dimStyle.Render("  ↑ more"))
	}
	for i := start; i < end; i++ {
		text := truncate(row(i), width-4)
		if marked && i == cursor {
			lines = append(lines, selectedStyle.Render("▸ "+text))
		} else {
			lines = append(lines, "  "+style.Render(text))
		}
	}
	if hints && end < count {
		lines = append(lines, dimStyle.Render("  ↓ more"))
	}
	return strings.Join(lines, "\n")
}

// truncate cuts s to width terminal columns.
func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(s, width, "…")
}

func wrap(s string, width int) string {
	if width < 10 {
		width = 10
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		line := words[0]
		for _, w := range words[1:] {
			if lipgloss.Width(line)+1+lipgloss.Width(w) > width {
				out = append(out, line)
				line = w
			} else {
				line += " " + w
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// wrapHelpPlain wraps help text to width and paints each line in helpStyle.
// It is used inside dialogs (the login window, overlays) that sit on the
// terminal's own background rather than on the bottom menu bar.
func wrapHelpPlain(text string, width int) string {
	lines := strings.Split(wrap(text, width), "\n")
	for i, line := range lines {
		lines[i] = helpStyle.Render(line)
	}
	return strings.Join(lines, "\n")
}

// splitTopLevel splits text on commas that are outside quotes, square brackets
// and braces, so JSON values inside a field=value filter stay intact.
func splitTopLevel(text string) []string {
	var parts []string
	depth := 0
	inString := false
	escaped := false
	start := 0
	for i, r := range text {
		if inString {
			if escaped {
				escaped = false
				continue
			}
			switch r {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
			continue
		}
		switch r {
		case '"':
			inString = true
		case '[', '{':
			depth++
		case ']', '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, text[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, text[start:])
	return parts
}

// parseEJSONValue parses one Extended JSON value. An empty string means "not set";
// the text "null" means an explicit null.
func parseEJSONValue(text string) (value any, set bool, err error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil, false, nil
	}
	wrapper := []byte(`{"v":` + trimmed + `}`)
	var raw bson.Raw
	if err := bson.UnmarshalExtJSON(wrapper, false, &raw); err != nil {
		return nil, false, fmt.Errorf("not valid Extended JSON: %v", err)
	}
	// bson.D rather than a map: a map would lose the order of object keys.
	var doc bson.D
	if err := bson.Unmarshal(raw, &doc); err != nil {
		return nil, false, err
	}
	if len(doc) != 1 {
		return nil, false, errors.New("not valid Extended JSON: expected a single value")
	}
	return doc[0].Value, true, nil
}

// lookup returns the value of key in doc.
func lookup(doc bson.D, key string) (any, bool) {
	for _, e := range doc {
		if e.Key == key {
			return e.Value, true
		}
	}
	return nil, false
}

// parseStoreElement parses a store element, which must be an Extended JSON document.
func parseStoreElement(text string) (any, error) {
	v, set, err := parseEJSONValue(text)
	if err != nil {
		return nil, err
	}
	if !set || !isDocument(v) {
		return nil, errors.New(`element must be a JSON document, such as {"Item": "coffee"}`)
	}
	return v, nil
}

func parseIncrements(text string) (map[string]any, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return nil, fmt.Errorf(`increments must be a JSON object of numbers, such as {"count": 1}: %v`, err)
	}
	out := make(map[string]any, len(obj))
	for k, v := range obj {
		n, ok := v.(json.Number)
		if !ok {
			return nil, fmt.Errorf("increment %q must be a number", k)
		}
		if i, err := n.Int64(); err == nil {
			out[k] = i
		} else if f, err := n.Float64(); err == nil {
			out[k] = f
		} else {
			return nil, fmt.Errorf("increment %q is not a valid number", k)
		}
	}
	return out, nil
}

// docValueMap returns field name -> Extended JSON text for a stored document.
func docValueMap(raw bson.Raw) map[string]string {
	out := map[string]string{}
	elems, err := raw.Elements()
	if err != nil {
		return out
	}
	for _, e := range elems {
		out[e.Key()] = e.Value().String()
	}
	return out
}

// docSummary builds a compact single-line summary of a document's scalar fields.
func docSummary(raw bson.Raw, fields []string) string {
	vals := docValueMap(raw)
	var parts []string
	for _, name := range fields {
		if name == "_id_" {
			continue
		}
		if v, ok := vals[name]; ok && v != "" {
			parts = append(parts, name+"="+compactJSON(v))
		}
	}
	if len(parts) == 0 {
		return strings.TrimSpace(compactJSON(raw.String()))
	}
	return strings.Join(parts, "  ")
}

// compactJSON removes the whitespace between JSON tokens. If the text is not
// valid JSON it is returned unchanged.
func compactJSON(extJSON string) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(extJSON)); err != nil {
		return extJSON
	}
	return buf.String()
}

// prettyJSON indents relaxed Extended JSON for human reading. If the text is
// not valid JSON it is returned unchanged.
func prettyJSON(extJSON string) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(extJSON), "", "  "); err != nil {
		return extJSON
	}
	return buf.String()
}

// wrapLine breaks one long line to width while keeping its indentation on
// continuation lines. It is used for the pretty-printed JSON pane, whose
// indentation would be lost by wrap.
func wrapLine(line string, width int) []string {
	if width < 12 {
		width = 12
	}
	if lipgloss.Width(line) <= width {
		return []string{line}
	}
	trimmed := strings.TrimLeft(line, " ")
	indent := line[:len(line)-len(trimmed)]
	continuation := indent + "  "
	if len([]rune(continuation)) >= width-4 {
		continuation = indent
	}
	words := strings.Fields(trimmed)
	if len(words) == 0 {
		return []string{line}
	}
	var out []string
	current := indent + words[0]
	for _, word := range words[1:] {
		candidate := current + " " + word
		if lipgloss.Width(candidate) > width {
			out = append(out, current)
			current = continuation + word
		} else {
			current = candidate
		}
	}
	out = append(out, current)
	return out
}

// layoutBodyHeight returns how many lines the body may use on a screen with
// the top menu (one line), a one-line buffer below it, a one-line buffer above
// the bottom menu, the footer when there is one, and the wrapped help text
// pinned to the bottom.
func layoutBodyHeight(width, height int, footer, help string) int {
	helpLines := len(helpWordLines(help, max(20, width)))
	footerLines := 0
	if strings.TrimSpace(footer) != "" {
		footerLines = len(strings.Split(footer, "\n"))
	}
	bh := height - 3 - footerLines - helpLines
	if bh < 1 {
		bh = 1
	}
	return bh
}

// helpWordLines wraps the words of a help string into lines of at most width
// columns, preserving the words so single-letter key hints can be coloured.
func helpWordLines(help string, width int) [][]string {
	if width < 10 {
		width = 10
	}
	words := strings.Fields(help)
	if len(words) == 0 {
		return [][]string{{}}
	}
	var lines [][]string
	current := []string{}
	used := 0
	for _, word := range words {
		w := lipgloss.Width(word)
		add := w
		if len(current) > 0 {
			add++ // the space before the word
		}
		if len(current) > 0 && used+add > width {
			lines = append(lines, current)
			current = []string{word}
			used = w
			continue
		}
		current = append(current, word)
		used += add
	}
	lines = append(lines, current)
	return lines
}

// isSingleLetterKey reports whether a help token is a one-letter key hint such
// as e, s, n or d. Arrows, punctuation and combinations such as Ctrl+S stay
// in the normal help colour.
func isSingleLetterKey(word string) bool {
	r := []rune(word)
	return len(r) == 1 && unicode.IsLetter(r[0])
}

// renderHelpLine paints one wrapped help line on the bottom menu's grey bar:
// single-letter key hints in the accent colour, everything else white.
func renderHelpLine(words []string, width int) string {
	if width < 1 {
		width = 1
	}
	var b strings.Builder
	plainWidth := 0
	for i, word := range words {
		if i > 0 {
			b.WriteString(helpTextStyle.Render(" "))
			plainWidth++
		}
		if isSingleLetterKey(word) {
			b.WriteString(helpKeyStyle.Render(word))
		} else {
			b.WriteString(helpTextStyle.Render(word))
		}
		plainWidth += lipgloss.Width(word)
	}
	if plainWidth < width {
		b.WriteString(lipgloss.NewStyle().
			Background(lipgloss.Color(paneBackground)).
			Render(strings.Repeat(" ", width-plainWidth)))
	}
	return b.String()
}

// splitWidths gives the data select screen and the data display screen equal
// halves of the terminal width, so neither changes size between screens or
// with the content. An odd column goes to the display screen.
func splitWidths(width int) (selectWidth, displayWidth int) {
	selectWidth = width / 2
	displayWidth = width - selectWidth
	return selectWidth, displayWidth
}

// renderTopBar builds the top menu: the [h]oardDB [db] wordmark, the mode
// indicator, a path and a right-hand note, every span painted with the pane
// background so the whole bar is one solid grey line.
func renderTopBar(database, path, right, mode string, width int) string {
	if width < 10 {
		width = 10
	}
	bg := lipgloss.Color(paneBackground)
	brand := lipgloss.NewStyle().Foreground(lipgloss.Color(cliBrand)).Background(bg)
	accent := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(cliAccent)).Background(bg)
	db := lipgloss.NewStyle().Foreground(lipgloss.Color(cliDatabase)).Background(bg)
	dim := withBackground(themeStyle(dimColor, false), paneBackground)

	var b strings.Builder
	b.WriteString(brand.Render("["))
	b.WriteString(accent.Render("h"))
	b.WriteString(brand.Render("]oard"))
	b.WriteString(accent.Render("DB"))
	if database != "" {
		b.WriteString(db.Render(" [" + database + "]"))
	}
	if mode != "" {
		modeStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(cliBrand)).Background(bg)
		if mode == "WRITE" {
			modeStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(cliError)).Background(bg)
		}
		b.WriteString(brand.Render("  "))
		b.WriteString(modeStyle.Render(mode))
	}
	if path != "" {
		b.WriteString(brand.Render("  "))
		b.WriteString(dim.Render(path))
	}
	if right != "" {
		b.WriteString(brand.Render("  "))
		b.WriteString(dim.Render(right))
	}
	line := ansi.Truncate(b.String(), width, "…")
	if w := lipgloss.Width(line); w < width {
		line += lipgloss.NewStyle().Background(bg).Render(strings.Repeat(" ", width-w))
	}
	return line
}

// renderLayout puts the top menu (already painted by renderTopBar) at the top,
// the body in the middle, and the footer and white bottom menu pinned to the
// bottom of the terminal. There is no divider under the top menu.
func renderLayout(width, height int, header, body, footer, help string) string {
	if width < 10 {
		width = 10
	}
	if height < 6 {
		height = 6
	}
	helpLines := helpWordLines(help, width)
	var footerLines []string
	if strings.TrimSpace(footer) != "" {
		footerLines = strings.Split(footer, "\n")
	}
	bodyHeight := height - 3 - len(footerLines) - len(helpLines)
	if bodyHeight < 1 {
		bodyHeight = 1
	}
	bodyLines := strings.Split(body, "\n")
	if len(bodyLines) > bodyHeight {
		bodyLines = bodyLines[:bodyHeight]
	}
	for len(bodyLines) < bodyHeight {
		bodyLines = append(bodyLines, "")
	}

	// top menu, one-line buffer, body, footer (when present), one-line buffer,
	// bottom menu.
	lines := make([]string, 0, height)
	lines = append(lines, header, "")
	lines = append(lines, bodyLines...)
	lines = append(lines, footerLines...)
	lines = append(lines, "")
	for _, words := range helpLines {
		lines = append(lines, renderHelpLine(words, width))
	}
	return strings.Join(lines, "\n")
}

// joinPanes puts the data select screen on the left and the data display
// screen on the right, with no separator between them: the display screen is
// a dark grey block that runs the full height of the content area, down to
// just above the bottom menu.
func joinPanes(selectPane, displayPane string, selectWidth, displayWidth, height int) string {
	if height < 1 {
		height = 1
	}
	selectBlock := lipgloss.NewStyle().Width(selectWidth).MaxWidth(selectWidth).Height(height).Render(selectPane)
	displayBlock := lipgloss.NewStyle().
		Width(displayWidth).MaxWidth(displayWidth).Height(height).
		Background(lipgloss.Color(paneBackground)).
		Padding(0, 1).
		Render(displayPane)
	selectLines := strings.Split(selectBlock, "\n")
	displayLines := strings.Split(displayBlock, "\n")
	rows := min(height, max(len(selectLines), len(displayLines)))
	var b strings.Builder
	for i := 0; i < rows; i++ {
		if i < len(selectLines) {
			b.WriteString(selectLines[i])
		} else {
			b.WriteString(strings.Repeat(" ", selectWidth))
		}
		if i < len(displayLines) {
			b.WriteString(displayLines[i])
		}
		if i != rows-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

func clampCursor(cursor, count int) int {
	if count <= 0 {
		return 0
	}
	if cursor < 0 {
		return 0
	}
	if cursor >= count {
		return count - 1
	}
	return cursor
}

// navMove handles Home/End/PageUp/PageDown on a list cursor. It reports
// whether the key was a navigation key.
func navMove(key string, cursor, count, page int) (int, bool) {
	if count <= 0 {
		return 0, key == "home" || key == "end" || key == "pgup" || key == "pgdown"
	}
	switch key {
	case "home":
		return 0, true
	case "end":
		return count - 1, true
	case "pgup":
		return clampCursor(cursor-page, count), true
	case "pgdown":
		return clampCursor(cursor+page, count), true
	}
	return cursor, false
}

func moveCursor(cursor, delta, count int) int {
	if count <= 0 {
		return 0
	}
	cursor += delta
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= count {
		cursor = count - 1
	}
	return cursor
}

func isStoreType(word string) bool {
	return strings.HasSuffix(word, "Store")
}

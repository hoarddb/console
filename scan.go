package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// scanPageLimit is the page size a whole-bucket or whole-store scan asks for.
// The server allows up to 10,000 documents or 16 MiB per page; 1,000 keeps
// each round trip modest and lets the progress line move while scanning.
const scanPageLimit = 1000

// scanItem is one scanned value with the lower-cased text it is matched on.
type scanItem[T any] struct {
	value    T
	haystack string
}

type scanLabels struct {
	title       string
	scope       string // what is searched, such as database.bucket
	noun        string // what is counted, such as documents
	placeholder string
	enterHint   string
}

// scan is a Ctrl+S search pop-up: it reads every page of a bucket or store and
// filters what it has read as the query is typed.
type scan[T any] struct {
	scanLabels
	active   bool
	id       int // tells this scan's pages from those of an earlier one
	input    textinput.Model
	query    string
	items    []scanItem[T]
	matched  []T
	total    int64
	hasTotal bool
	more     bool
	cursor   []byte
	sel      int
	scanning bool
	errMsg   string
}

type scanPage[T any] struct {
	id       int
	items    []scanItem[T]
	more     bool
	cursor   []byte
	total    int64
	hasTotal bool
	err      error
}

func (s *scan[T]) open(labels scanLabels) {
	in := styledInput(textinput.New())
	in.Placeholder = labels.placeholder
	in.CharLimit = 128
	in.Width = inputWidth
	in.Focus()
	*s = scan[T]{scanLabels: labels, active: true, id: s.id + 1, input: in, scanning: true}
}

func (s *scan[T]) close() { *s = scan[T]{id: s.id} }

// receive adds a page and reports whether another one should be read.
func (s *scan[T]) receive(page scanPage[T]) bool {
	if !s.active || page.id != s.id {
		return false // the pop-up was closed or reopened since this page was asked for
	}
	if page.err != nil {
		s.scanning = false
		s.errMsg = page.err.Error()
		return false
	}
	if page.hasTotal {
		s.total, s.hasTotal = page.total, true
	}
	s.items = append(s.items, page.items...)
	s.match(page.items)
	s.cursor = page.cursor
	s.more = page.more
	s.scanning = page.more
	return page.more
}

func (s *scan[T]) match(items []scanItem[T]) {
	for _, item := range items {
		if strings.Contains(item.haystack, s.query) {
			s.matched = append(s.matched, item.value)
		}
	}
}

func (s *scan[T]) setQuery(text string) {
	query := strings.ToLower(strings.TrimSpace(text))
	s.sel = 0
	if query == s.query {
		return
	}
	s.query = query
	s.matched = nil
	s.match(s.items)
}

// update handles a key. picked is true when Enter chose a match.
func (s *scan[T]) update(msg tea.KeyMsg) (chosen T, picked bool, cmd tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		s.close()
	case tea.KeyUp:
		s.sel = moveCursor(s.sel, -1, len(s.matched))
	case tea.KeyDown:
		s.sel = moveCursor(s.sel, 1, len(s.matched))
	case tea.KeyEnter:
		if len(s.matched) > 0 {
			return s.matched[s.sel], true, nil
		}
	case tea.KeyCtrlU:
		s.input.SetValue("")
		s.setQuery("")
	default:
		s.input, cmd = s.input.Update(msg)
		s.setQuery(s.input.Value())
	}
	return chosen, false, cmd
}

// viewScan draws the pop-up; row formats one match.
func viewScan[T any](m model, s scan[T], row func(T) string) string {
	width := max(60, min(108, m.width-8))

	var b strings.Builder
	b.WriteString(titleStyle.Render(s.title) + "  " + databaseStyle.Render(s.scope))
	b.WriteString("\n\n")
	b.WriteString(s.input.View())
	b.WriteString("\n")

	progress := fmt.Sprintf("scanned %d", len(s.items))
	if s.hasTotal && s.scanning {
		progress += fmt.Sprintf(" of %d", s.total)
	}
	progress += fmt.Sprintf(" %s · %d matches", s.noun, len(s.matched))
	switch {
	case s.errMsg != "":
		b.WriteString(errStyle.Render(wrap(s.errMsg, width-6)))
	case s.scanning:
		b.WriteString(m.spinner.View() + " " + textStyle.Render(progress))
	default:
		b.WriteString(dimStyle.Render("scan complete: " + progress))
	}
	b.WriteString("\n\n")
	b.WriteString(dimStyle.Render(strings.Repeat("─", width-6)))
	b.WriteString("\n")

	switch {
	case len(s.matched) > 0:
		listHeight := max(6, min(18, m.height-18))
		b.WriteString(renderRows(len(s.matched), func(i int) string { return row(s.matched[i]) },
			s.sel, listHeight, width-4, textStyle, true))
	case s.scanning:
		b.WriteString(dimStyle.Render("No matches yet; still scanning..."))
	case s.query != "":
		b.WriteString(dimStyle.Render(fmt.Sprintf("Nothing here matches %q.", s.query)))
	default:
		b.WriteString(dimStyle.Render("There are no " + s.noun + " here."))
	}
	b.WriteString("\n\n")
	b.WriteString(helpStyle.Render("Type to search · ↑/↓ move · Enter " + s.enterHint + " · Ctrl+U clear · Esc close"))
	return m.centre(modalStyle.Width(width).Render(b.String()))
}

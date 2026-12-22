package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/hoarddb/hoarddb-go/ring"
)

// storeScanItem makes an element searchable by its key, priority and body.
func storeScanItem(el storeElement) scanItem[storeElement] {
	parts := []string{strings.ToLower(el.Key), strings.ToLower(el.Body.String())}
	if el.HasPrio {
		parts = append(parts, strconv.FormatInt(el.Priority, 10))
	}
	return scanItem[storeElement]{value: el, haystack: strings.Join(parts, "\n")}
}

// scanStoreCmd reads one page of a store; read is how many elements the
// earlier pages held.
func scanStoreCmd(client *ring.Client, ref storeRef, id int, cursor []byte, read int) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()

		msg := scanPage[storeElement]{id: id}
		store := ref.open(client)
		if read == 0 {
			if total, err := store.Count(ctx); err == nil {
				msg.total, msg.hasTotal = total, true
			}
		}
		page, err := store.List(ctx, scanPageLimit, cursor)
		if err != nil {
			msg.err = err
			return msg
		}
		for i, el := range storeElements(page) {
			el.Index = read + i
			msg.items = append(msg.items, storeScanItem(el))
		}
		msg.more = page.More
		msg.cursor = page.Cursor
		return msg
	}
}

func (m model) openStoreSearch() (tea.Model, tea.Cmd) {
	s := &m.stores
	if s.isBlob() {
		m.errLine = "blobStore answers Count only through the Go driver; nothing to search"
		return m, nil
	}
	s.search.open(scanLabels{
		title:       "Search store",
		scope:       s.database + "." + s.bucket + "/" + s.docID + "." + s.fieldName(),
		noun:        "elements",
		placeholder: "search store: key, priority or field value",
		enterHint:   "select",
	})
	return m, tea.Batch(textinput.Blink, m.scoped(scanStoreCmd(m.client, s.ref(), s.search.id, nil, 0)))
}

func (m model) handleStoreScanMsg(msg scanPage[storeElement]) (tea.Model, tea.Cmd) {
	s := &m.stores
	if !s.search.receive(msg) {
		return m, nil
	}
	return m, m.scoped(scanStoreCmd(m.client, s.ref(), s.search.id, s.search.cursor, len(s.search.items)))
}

func (m model) updateStoreSearch(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := &m.stores
	chosen, picked, cmd := s.search.update(msg)
	if !picked {
		return m, cmd
	}

	// The list holds the store's elements from the first one on. When the match
	// lies beyond them, take over everything the scan has read, so that loading
	// more continues from the right place.
	if chosen.Index >= len(s.elements) {
		s.elements = make([]storeElement, len(s.search.items))
		for i, item := range s.search.items {
			s.elements[i] = item.value
		}
		s.more = s.search.more
		s.cursor = s.search.cursor
	}
	s.search.close()
	s.elemSel = chosen.Index
	s.focusElements = true
	s.elemDetail = false
	m.errLine = ""
	m.status = fmt.Sprintf("Selected element %d", chosen.Index)
	return m, nil
}

func (m model) viewStoreSearch() string {
	return viewScan(m, m.stores.search, storeElement.row)
}

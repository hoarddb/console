package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/hoarddb/hoarddb-go/ring"
)

// docScanItem makes a document searchable by its id and field values.
func docScanItem(entry ring.Entry) scanItem[ring.Entry] {
	var b strings.Builder
	b.WriteString(strings.ToLower(entry.ID))
	for _, value := range docValueMap(entry.Body) {
		b.WriteString("\n")
		b.WriteString(strings.ToLower(value))
	}
	return scanItem[ring.Entry]{value: entry, haystack: b.String()}
}

// scanDocsCmd reads one page of the bucket. The first call also reads the
// bucket's document count so the pop-up can show progress against the total.
func scanDocsCmd(client *ring.Client, database, bucket string, id int, cursor []byte, first bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()

		msg := scanPage[ring.Entry]{id: id}
		b := client.Bucket(database, bucket)
		if first {
			if total, err := b.Count(ctx, nil); err == nil {
				msg.total, msg.hasTotal = total, true
			}
		}
		page, err := b.List(ctx, nil, ring.PageRequest{Limit: scanPageLimit, Cursor: cursor})
		if err != nil {
			msg.err = err
			return msg
		}
		for _, entry := range page.Entries {
			msg.items = append(msg.items, docScanItem(entry))
		}
		msg.more = page.More
		msg.cursor = page.Cursor
		return msg
	}
}

// openDocScan starts the whole-bucket search pop-up and its first page.
func (m model) openDocScan() (tea.Model, tea.Cmd) {
	d := &m.docs
	d.scan.open(scanLabels{
		title:       "Search whole bucket",
		scope:       d.database + "." + d.bucket,
		noun:        "documents",
		placeholder: "search whole bucket: id or field value",
		enterHint:   "open in editor",
	})
	return m, tea.Batch(textinput.Blink, m.scoped(scanDocsCmd(m.client, d.database, d.bucket, d.scan.id, nil, true)))
}

func (m model) handleDocScanMsg(msg scanPage[ring.Entry]) (tea.Model, tea.Cmd) {
	d := &m.docs
	if !d.scan.receive(msg) {
		return m, nil
	}
	return m, m.scoped(scanDocsCmd(m.client, d.database, d.bucket, d.scan.id, d.scan.cursor, false))
}

func (m model) updateDocScan(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	d := &m.docs
	entry, picked, cmd := d.scan.update(msg)
	if !picked {
		return m, cmd
	}
	d.scan.close()

	// Put the chosen document in the normal list so it is selected.
	d.entries = mergeEntries(d.entries, []ring.Entry{entry})
	for i, existing := range d.entries {
		if existing.ID == entry.ID {
			d.sel = i
			break
		}
	}
	if !m.writeMode {
		m.errLine = ""
		m.status = "Read-only mode: selected " + entry.ID + ". Press w to enable write mode."
		return m, nil
	}
	d.form = newDocForm(d.info, entry.ID, "edit")
	d.form.load(entry.Body)
	return m, nil
}

func (m model) viewDocScan() string {
	var names []string
	for _, f := range scalarFields(m.docs.info) {
		names = append(names, f.Name)
	}
	return viewScan(m, m.docs.scan, func(entry ring.Entry) string {
		return fmt.Sprintf("%-18s  %s", entry.ID, docSummary(entry.Body, names))
	})
}

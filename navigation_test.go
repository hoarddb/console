package main

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/hoarddb/hoarddb-go/ring"
)

// reply stands for a server answer to a command issued from the current view.
func reply(m model, msg tea.Msg) tea.Msg {
	return m.scoped(func() tea.Msg { return msg })()
}

func queueScreen(t *testing.T) model {
	t.Helper()
	m := writableModel(screenStores)
	m.stores = newStoresModelWithFields("app", "User", "ada", []ring.FieldInfo{
		{Name: "Inbox", Type: "fifoStore"}, {Name: "Outbox", Type: "fifoStore"},
	}, 0)
	return m
}

func TestLateListingIsDropped(t *testing.T) {
	m := writableModel(screenBuckets)
	m.buckets = newBucketsModel("app")
	next, _ := m.openBucket(ring.BucketSummary{Name: "A"})
	m = next.(model)
	late := reply(m, docsMsg{entries: []ring.Entry{{ID: "from-A"}}})

	m, _ = send(m, keyEsc)
	next, _ = m.openBucket(ring.BucketSummary{Name: "B"})
	m = next.(model)
	m, _ = send(m, late)
	if len(m.docs.entries) != 0 || !m.busy {
		t.Fatalf("bucket B shows %v, still loading=%v", m.docs.entries, m.busy)
	}
	m, _ = send(m, reply(m, docsMsg{entries: []ring.Entry{{ID: "from-B"}}}))
	if len(m.docs.entries) != 1 || m.docs.entries[0].ID != "from-B" || m.busy {
		t.Fatalf("bucket B's own reply was not used: %v", m.docs.entries)
	}
}

func TestLateScanPageOfAnotherBucketIsDropped(t *testing.T) {
	m, _ := send(docsScreen(t), tea.KeyMsg{Type: tea.KeyCtrlS})
	late := reply(m, scanPage[ring.Entry]{id: m.docs.scan.id, items: []scanItem[ring.Entry]{{}}})
	m, _ = send(m, keyEsc, keyEsc)
	next, _ := m.openBucket(ring.BucketSummary{Name: "Other"})
	m = next.(model)
	m.busy = false
	m, _ = send(m, tea.KeyMsg{Type: tea.KeyCtrlS}, late)
	if len(m.docs.scan.items) != 0 {
		t.Fatal("the pop-up accepted a page of another bucket")
	}
}

func TestLeavingDuringAStoreWriteReportsItsOutcome(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{{nil, "pushed"}, {errors.New("refused"), "refused"}} {
		m := queueScreen(t)
		next, _ := m.runWrite(nil, model.afterStoreAction)
		m = next.(model)
		late := reply(m, opResultMsg{text: "pushed", err: c.err, after: model.afterStoreAction})
		m, _ = send(m, keyEsc)
		m, cmd := send(m, late)
		if cmd != nil {
			t.Fatal("reloaded a store that is no longer open")
		}
		if !strings.Contains(m.footer(), c.want) {
			t.Fatalf("footer = %q, want the outcome %q", m.footer(), c.want)
		}
	}
}

func TestLateReplyDoesNotEndAnotherOperation(t *testing.T) {
	m := docsScreen(t, "one")
	late := reply(m, opResultMsg{text: "done"})
	m.show(screenBuckets)
	m.busy = true
	m, _ = send(m, late)
	if !m.busy {
		t.Fatal("a late reply marked the current operation as finished")
	}
}

func TestLeaseSurvivesSwitchingStoresAndDocuments(t *testing.T) {
	m := queueScreen(t)
	lease := [16]byte{9}
	m.leases[m.stores.ref()] = lease

	next, _ := m.selectStore(1)
	m = next.(model)
	if _, held := m.leases[m.stores.ref()]; held {
		t.Fatal("the other store shows the first store's lease")
	}
	m.busy = false
	next, _ = m.selectStore(0)
	m = next.(model)
	if got := m.leases[m.stores.ref()]; got != lease {
		t.Fatalf("lease = %x, want %x", got, lease)
	}
}

func TestClaimIsRecordedAfterLeavingTheStore(t *testing.T) {
	m := queueScreen(t)
	ref, lease := m.stores.ref(), [16]byte{7}
	late := reply(m, opResultMsg{text: "claimed", record: func(mm *model) { mm.leases[ref] = lease }})
	m, _ = send(m, keyEsc, late)
	if m.leases[ref] != lease {
		t.Fatal("the lease was lost, so its elements cannot be acked or released")
	}
}

func TestSecondClaimIsRefusedWhileALeaseIsActive(t *testing.T) {
	m := queueScreen(t)
	m.leases[m.stores.ref()] = [16]byte{9}
	m, _ = send(m, typed("c"))
	if m.overlay != overlayNone || !strings.Contains(m.status, "active lease") {
		t.Fatalf("overlay=%v status=%q", m.overlay, m.status)
	}
}

func TestSelectingAMatchBeyondTheLoadedElements(t *testing.T) {
	m := hashStoreScreen(t, "k0", "k1")
	m.stores.cursor, m.stores.more = []byte("after k1"), true
	m, _ = send(m, tea.KeyMsg{Type: tea.KeyCtrlS})
	all := hashStoreScreen(t, "k0", "k1", "k2", "k3").stores.elements
	page := scanPage[storeElement]{id: m.stores.search.id}
	for _, el := range all {
		page.items = append(page.items, storeScanItem(el))
	}
	m, _ = send(m, reply(m, page), typed("k3"), keyEnter)
	if got := m.stores.highlightedKey(); got != "k3" {
		t.Fatalf("highlighted %q, want k3", got)
	}
	if len(m.stores.elements) != 4 || m.stores.more {
		t.Fatalf("want the 4 scanned elements and nothing left to load, got %d more=%v", len(m.stores.elements), m.stores.more)
	}
}

func TestNewDatabasePromptsRunInOrder(t *testing.T) {
	m, _ := send(writableModel(screenDatabases), typed("n"), typed("shop"), keyEnter)
	if !strings.Contains(m.input.prompt, "Replication factor for shop") {
		t.Fatalf("second prompt = %q", m.input.prompt)
	}
	m, _ = send(m, keyEnter, typed("tape"), keyEnter)
	if m.overlay != overlayNone || !strings.Contains(m.errLine, "disk or memory") {
		t.Fatalf("bad storage: overlay=%v err=%q", m.overlay, m.errLine)
	}
	m, cmd := send(m, typed("n"), typed("shop"), keyEnter, keyEnter, typed("disk"), keyEnter, keyEnter)
	if cmd == nil || !m.busy {
		t.Fatalf("create was not sent: %q", m.errLine)
	}
}

func BenchmarkScanView(b *testing.B) {
	m := writableModel(screenDocs)
	m.docs.scan.open(scanLabels{})
	m.docs.scan.receive(scanPage[ring.Entry]{id: m.docs.scan.id, items: make([]scanItem[ring.Entry], 100_000)})
	for b.Loop() {
		_ = m.View()
	}
}

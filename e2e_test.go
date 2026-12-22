package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/hoarddb/hoarddb-go/ring"
)

// TestE2EConsoleFlows drives the console model and its commands against a real
// node. It is skipped unless HOARDDB_CONSOLE_E2E=1 and the connection
// variables are set:
//
//	HOARDDB_E2E_ADDR=127.0.0.1:7433 HOARDDB_E2E_USER=admin
//	HOARDDB_E2E_PASSWORD=... HOARDDB_E2E_FINGERPRINT=SHA256:...
func TestE2EConsoleFlows(t *testing.T) {
	if os.Getenv("HOARDDB_CONSOLE_E2E") != "1" {
		t.Skip("set HOARDDB_CONSOLE_E2E=1 and the HOARDDB_E2E_* variables to run")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	addr := os.Getenv("HOARDDB_E2E_ADDR")
	client, err := ring.Dial(ctx, ring.Options{
		Addr:        addr,
		User:        os.Getenv("HOARDDB_E2E_USER"),
		Password:    os.Getenv("HOARDDB_E2E_PASSWORD"),
		Fingerprint: os.Getenv("HOARDDB_E2E_FINGERPRINT"),
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = client.Close() }()

	base := model{client: client, addr: addr, user: os.Getenv("HOARDDB_E2E_USER"), width: 120, height: 36, screen: screenBuckets}
	base.buckets = newBucketsModel("app")
	base.buckets.buckets = []ring.BucketSummary{{Name: "User"}}
	base.buckets.cursor = 0

	// Read-only mode blocks the new-bucket prompt.
	res, _ := base.updateBuckets(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")})
	m := res.(model)
	if m.overlay != overlayNone || !strings.Contains(m.status, "Read-only") {
		t.Fatalf("read-only n: overlay=%v status=%q", m.overlay, m.status)
	}

	// w opens the confirmation, "enable" turns write mode on.
	res, _ = m.updateBuckets(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("w")})
	m = res.(model)
	if m.overlay != overlayInput {
		t.Fatalf("w should open the write-mode confirmation, overlay=%v", m.overlay)
	}
	for _, r := range "enable" {
		res, _ = m.updateOverlay(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = res.(model)
	}
	res, _ = m.updateOverlay(tea.KeyMsg{Type: tea.KeyEnter})
	m = res.(model)
	if !m.writeMode || !strings.Contains(m.status, "Write mode enabled") {
		t.Fatalf("write mode was not enabled: %v %q", m.writeMode, m.status)
	}

	// Loading documents returns the total and the bucket declaration.
	msg := loadDocsCmd(client, "app", "User", nil, nil, false)()
	docs, ok := msg.(docsMsg)
	if !ok || docs.err != nil {
		t.Fatalf("loadDocsCmd: %#v", msg)
	}
	if !docs.hasTotal || len(docs.entries) == 0 {
		t.Fatalf("expected documents and a total, got total=%v entries=%d", docs.hasTotal, len(docs.entries))
	}
	m.screen = screenDocs
	m.docs = newDocsModel("app", "User")
	m.docs.info = docs.info
	m2, _ := m.handleDocsMsg(docs)
	m = m2.(model)
	if len(m.docs.entries) == 0 {
		t.Fatal("handleDocsMsg kept no entries")
	}

	// Server-side equality filter: _id_=ada finds one document.
	filter, err := parseFilterSpec("_id_=ada")
	if err != nil {
		t.Fatal(err)
	}
	msg = loadDocsCmd(client, "app", "User", filter, nil, false)()
	filtered, ok := msg.(docsMsg)
	if !ok || filtered.err != nil || len(filtered.entries) != 1 || filtered.entries[0].ID != "ada" {
		t.Fatalf("filtered load: %#v", msg)
	}

	// Every mutating key is gated again once write mode is off.
	m.writeMode = false
	res, _ = m.updateDocs(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("e")})
	m = res.(model)
	if m.docs.form.active {
		t.Fatal("edit form opened in read-only mode")
	}

	// Database description, bucket description, node and user commands.
	if dmsg, ok := describeDatabaseCmd(client, "app")().(dbDescMsg); !ok || dmsg.err != nil || dmsg.desc.Name != "app" {
		t.Fatalf("describe database: %#v", dmsg)
	}
	if bmsg, ok := describeBucketCmd(client, "app", "User")().(bucketDescMsg); !ok || bmsg.err != nil || len(bmsg.info.Fields) == 0 {
		t.Fatalf("describe bucket: %#v", bmsg)
	}
	if nmsg, ok := loadNodeCmd(client)().(nodeMsg); !ok || nmsg.err != nil || nmsg.desc.NodeID == "" {
		t.Fatalf("describe node: %#v", nmsg)
	}
	if umsg, ok := loadUsersCmd(client)().(usersMsg); !ok || umsg.err != nil {
		t.Fatalf("show users: %#v", umsg)
	}
}

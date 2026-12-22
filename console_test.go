package main

import (
	"strings"
	"testing"

	"github.com/hoarddb/hoarddb-bson/bson"
	"github.com/hoarddb/hoarddb-go/ring"
)

func TestParseEJSONValue(t *testing.T) {
	v, set, err := parseEJSONValue("")
	if err != nil || set || v != nil {
		t.Fatalf("empty: got v=%v set=%v err=%v", v, set, err)
	}
	v, set, err = parseEJSONValue(`"Ada"`)
	if err != nil || !set || v != "Ada" {
		t.Fatalf("string: got v=%#v set=%v err=%v", v, set, err)
	}
	if _, _, err := parseEJSONValue(`{broken`); err == nil {
		t.Fatal("broken JSON should fail")
	}
}

func TestParseStoreElementRequiresDocument(t *testing.T) {
	if _, err := parseStoreElement(`{"Item":"coffee"}`); err != nil {
		t.Fatalf("document: %v", err)
	}
	for _, bad := range []string{`"text"`, `42`, `[]`, `null`, ``} {
		if _, err := parseStoreElement(bad); err == nil {
			t.Fatalf("%q should be refused as an element", bad)
		}
	}
}

func TestParseIncrements(t *testing.T) {
	inc, err := parseIncrements(`{"count":1,"total":2.5}`)
	if err != nil {
		t.Fatal(err)
	}
	if inc["count"] != int64(1) || inc["total"] != 2.5 {
		t.Fatalf("unexpected increments: %#v", inc)
	}
	if _, err := parseIncrements(`{"count":"one"}`); err == nil {
		t.Fatal("a string increment should be refused")
	}
	if _, err := parseIncrements(`not json`); err == nil {
		t.Fatal("invalid JSON should be refused")
	}
}

func TestParseFieldValue(t *testing.T) {
	cases := []struct {
		typ, text string
		want      any
	}{
		{"string", "Ada Lovelace", "Ada Lovelace"},
		{"string", `"Ada"`, "Ada"},
		{"string", "42", "42"},
		{"string", "true", "true"},
		{"string", "{not json", "{not json"},
		{"string", "null", nil}, // documented as storing null
		{"string", `"null"`, "null"},
		{"int", "42", int32(42)},
		{"bool", "true", true},
	}
	for _, c := range cases {
		got, set, err := parseFieldValue(c.typ, c.text)
		if err != nil || !set || got != c.want {
			t.Errorf("%s %q = %#v set=%v err=%v, want %#v", c.typ, c.text, got, set, err, c.want)
		}
	}
	if _, set, err := parseFieldValue("string", ""); set || err != nil {
		t.Errorf("empty text should leave the field unset, got set=%v err=%v", set, err)
	}
	for _, c := range [][2]string{{"string", `"unclosed`}, {"int", "forty"}} {
		if _, _, err := parseFieldValue(c[0], c[1]); err == nil {
			t.Errorf("%s %q should be refused", c[0], c[1])
		}
	}
}

func TestBucketFilter(t *testing.T) {
	all := []ring.BucketSummary{
		{Name: "User", ID: 17700776479416491187},
		{Name: "Orders", ID: 42},
		{Name: "Log", ID: 17700776479416400000},
	}
	if got := len(filterBuckets(all, "")); got != 3 {
		t.Fatalf("empty filter: got %d, want 3", got)
	}
	got := filterBuckets(all, "42")
	if len(got) != 1 || got[0].Name != "Orders" {
		t.Fatalf("filter 42: got %#v", got)
	}
	got = filterBuckets(all, "1770077647941649")
	if len(got) != 1 || got[0].Name != "User" {
		t.Fatalf("filter by id substring: got %#v", got)
	}
	got = filterBuckets(all, "log")
	if len(got) != 1 || got[0].Name != "Log" {
		t.Fatalf("filter by name: got %#v", got)
	}
	if got := filterBuckets(all, "nothing"); len(got) != 0 {
		t.Fatalf("filter with no match: got %#v", got)
	}
}

func TestDocScanMatches(t *testing.T) {
	ada, err := bson.Marshal(bson.D{{Key: "_id_", Value: "ada"}, {Key: "Name", Value: "Ada Byron"}})
	if err != nil {
		t.Fatal(err)
	}
	bob, err := bson.Marshal(bson.D{{Key: "_id_", Value: "bob"}, {Key: "Name", Value: "Bob"}})
	if err != nil {
		t.Fatal(err)
	}
	var s scan[ring.Entry]
	s.open(scanLabels{})
	s.receive(scanPage[ring.Entry]{id: s.id, more: true, items: []scanItem[ring.Entry]{docScanItem(ring.Entry{ID: "ada", Body: ada})}})
	s.setQuery("Byron")
	if len(s.matched) != 1 || s.matched[0].ID != "ada" {
		t.Fatalf("query byron: got %#v", s.matched)
	}
	// A page that arrives while a query is typed is filtered too.
	s.receive(scanPage[ring.Entry]{id: s.id, items: []scanItem[ring.Entry]{docScanItem(ring.Entry{ID: "bob", Body: bob})}})
	if len(s.matched) != 1 || s.scanning {
		t.Fatalf("after the last page: matched=%d scanning=%v", len(s.matched), s.scanning)
	}
	s.setQuery("")
	if len(s.matched) != 2 {
		t.Fatalf("empty query: got %d, want 2", len(s.matched))
	}
	s.setQuery("frank")
	if len(s.matched) != 0 {
		t.Fatalf("query frank: got %#v", s.matched)
	}
}

func TestListWindow(t *testing.T) {
	cases := []struct {
		count, cursor, height, start, end int
	}{
		{0, 0, 5, 0, 0},
		{3, 1, 5, 0, 3},
		{10, 0, 4, 0, 4},
		{10, 5, 4, 2, 6},
		{10, 9, 4, 6, 10},
	}
	for _, c := range cases {
		start, end := listWindow(c.count, c.cursor, c.height)
		if start != c.start || end != c.end {
			t.Fatalf("listWindow(%d,%d,%d) = %d,%d; want %d,%d",
				c.count, c.cursor, c.height, start, end, c.start, c.end)
		}
	}
}

func TestPrettyJSON(t *testing.T) {
	got := prettyJSON(`{"_id_": "ada", "Name": "Ada"}`)
	want := "{\n  \"_id_\": \"ada\",\n  \"Name\": \"Ada\"\n}"
	if got != want {
		t.Fatalf("prettyJSON = %q, want %q", got, want)
	}
	if got := prettyJSON("not json"); got != "not json" {
		t.Fatalf("invalid JSON should be returned unchanged, got %q", got)
	}
}

func TestWrapLineKeepsIndent(t *testing.T) {
	lines := wrapLine(`  "LongField": "one two three four five six"`, 24)
	if len(lines) < 2 {
		t.Fatalf("expected wrapping, got %#v", lines)
	}
	if lines[1][:4] != "    " {
		t.Fatalf("continuation should be indented, got %q", lines[1])
	}
}

func TestIsSingleLetterKey(t *testing.T) {
	for _, word := range []string{"e", "s", "n", "d", "r", "l", "N"} {
		if !isSingleLetterKey(word) {
			t.Fatalf("%q should be a single-letter key", word)
		}
	}
	for _, word := range []string{"Esc", "Ctrl+S", "N/J", "↑/↓", "?", "·", "edit"} {
		if isSingleLetterKey(word) {
			t.Fatalf("%q should not be a single-letter key", word)
		}
	}
}

func TestHelpWordLines(t *testing.T) {
	lines := helpWordLines("↑/↓ move · e edit · Ctrl+S search", 20)
	if len(lines) < 2 {
		t.Fatalf("expected wrapping, got %#v", lines)
	}
	if got := strings.Join(lines[0], " "); got != "↑/↓ move · e edit ·" {
		t.Fatalf("first line = %q", got)
	}
}

func TestParseFieldDecls(t *testing.T) {
	decls, err := parseFieldDecls("Name string, Age int, Purchases fifoStore")
	if err != nil || len(decls) != 3 || decls[2].Name != "Purchases" || decls[2].Type != "fifoStore" {
		t.Fatalf("parseFieldDecls: %#v err=%v", decls, err)
	}
	if got, err := parseFieldDecls(""); err != nil || len(got) != 0 {
		t.Fatalf("empty fields: %#v err=%v", got, err)
	}
	if _, err := parseFieldDecls("Name"); err == nil {
		t.Fatal("a field without a type should fail")
	}
}

func TestParseAlterSpec(t *testing.T) {
	add, drop, err := parseAlterSpec("+Email string, -OldField, Tags array")
	if err != nil {
		t.Fatal(err)
	}
	if len(add) != 2 || add[0].Name != "Email" || add[1].Name != "Tags" || len(drop) != 1 || drop[0] != "OldField" {
		t.Fatalf("parseAlterSpec: add=%#v drop=%#v", add, drop)
	}
	if _, _, err := parseAlterSpec(""); err == nil {
		t.Fatal("empty alter should fail")
	}
}

func TestParseFilterSpec(t *testing.T) {
	filter, err := parseFilterSpec(`Name=Ada, Age=36, Tags=["a","b"]`)
	if err != nil || len(filter) != 3 {
		t.Fatalf("parseFilterSpec: %#v err=%v", filter, err)
	}
	if filter[0].Key != "Name" || filter[0].Value != "Ada" {
		t.Fatalf("first clause: %#v", filter[0])
	}
	if _, err := parseFilterSpec("Name"); err == nil {
		t.Fatal("a clause without = should fail")
	}
	if got, err := parseFilterSpec(""); err != nil || len(got) != 0 {
		t.Fatalf("empty filter: %#v err=%v", got, err)
	}
}

func TestParseGrants(t *testing.T) {
	grants, err := parseGrants("reader@app, writer@logs")
	if err != nil || len(grants) != 2 || grants[1].Role != "writer" || grants[1].DB != "logs" {
		t.Fatalf("parseGrants: %#v err=%v", grants, err)
	}
	if got, err := parseGrants(""); err != nil || len(got) != 0 {
		t.Fatalf("empty grants: %#v err=%v", got, err)
	}
	if _, err := parseGrants("reader"); err == nil {
		t.Fatal("a grant without @ should fail")
	}
}

func TestBulkParsers(t *testing.T) {
	elements, err := parseElementList(`[{"Item":"coffee"},{"Item":"tea"}]`)
	if err != nil || len(elements) != 2 {
		t.Fatalf("parseElementList: %#v err=%v", elements, err)
	}
	keyed, err := parseKeyedEntries(`{"a":{"Count":1},"b":{"Count":2}}`)
	if err != nil || len(keyed) != 2 {
		t.Fatalf("parseKeyedEntries: %#v err=%v", keyed, err)
	}
	heap, err := parseHeapEntries(`[{"entryID":"t1","priority":5,"element":{"Task":"ship"}}]`)
	if err != nil || len(heap) != 1 || heap[0].EntryID != "t1" || heap[0].Priority != 5 {
		t.Fatalf("parseHeapEntries: %#v err=%v", heap, err)
	}
	if _, err := parseElementList(`{"Item":"coffee"}`); err == nil {
		t.Fatal("a non-array should fail for PushMany")
	}
}

func TestThemeColoursAndNavigation(t *testing.T) {
	if err := validateColours(defaultPalette()); err != nil {
		t.Fatalf("default palette: %v", err)
	}
	bad := defaultPalette()
	bad.Accent = "not-a-colour"
	if err := validateColours(bad); err == nil {
		t.Fatal("invalid colour should be refused")
	}
	if next, ok := navMove("end", 0, 10, 10); !ok || next != 9 {
		t.Fatalf("navMove end: %d %v", next, ok)
	}
	if next, ok := navMove("pgdown", 0, 10, 4); !ok || next != 4 {
		t.Fatalf("navMove pgdown: %d %v", next, ok)
	}
	if _, ok := navMove("x", 0, 10, 4); ok {
		t.Fatal("x is not a navigation key")
	}
}

func TestStoreSearchMatches(t *testing.T) {
	raw, err := bson.Marshal(bson.D{{Key: "order", Value: int64(499)}, {Key: "item", Value: "item-099"}})
	if err != nil {
		t.Fatal(err)
	}
	var s scan[storeElement]
	s.open(scanLabels{})
	s.receive(scanPage[storeElement]{id: s.id, items: []scanItem[storeElement]{
		storeScanItem(storeElement{Index: 1, Body: raw, Key: "friend-001"}),
		storeScanItem(storeElement{Index: 2, Body: raw, Key: "friend-002", Priority: 77, HasPrio: true}),
	}})
	for query, want := range map[string]int{"": 2, "499": 2, "friend-002": 1, "77": 1, "zzz": 0} {
		s.setQuery(query)
		if len(s.matched) != want {
			t.Errorf("query %q: got %d matches, want %d", query, len(s.matched), want)
		}
	}
}

func TestNoFilterIsAnUntypedNil(t *testing.T) {
	// The driver encodes any non-nil filter, and a nil bson.D in an interface
	// is not nil.
	if got := filterArg(nil); got != nil {
		t.Fatalf("filterArg(nil) = %#v, want nil", got)
	}
	if got := filterArg(bson.D{{Key: "Name", Value: "Ada"}}); got == nil {
		t.Fatal("a filter was dropped")
	}
}

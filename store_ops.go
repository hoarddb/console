package main

import (
	"encoding/hex"
	"fmt"
	"math"
	"strings"

	"github.com/hoarddb/hoarddb-bson/bson"
	"github.com/hoarddb/hoarddb-bson/bson/primitive"
	"github.com/hoarddb/hoarddb-go/ring"
)

func leaseHex(id [16]byte) string { return hex.EncodeToString(id[:]) }

// parseEJSONArray reads an Extended JSON array from text.
func parseEJSONArray(text string) (primitive.A, error) {
	v, set, err := parseEJSONValue(text)
	if err != nil {
		return nil, err
	}
	if !set {
		return nil, fmt.Errorf("expected a JSON array")
	}
	list, ok := v.(primitive.A)
	if !ok {
		return nil, fmt.Errorf("expected a JSON array, got %T", v)
	}
	return list, nil
}

// parseElementList reads a JSON array of documents for PushMany.
func parseElementList(text string) ([]any, error) {
	list, err := parseEJSONArray(text)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("provide at least one element")
	}
	out := make([]any, 0, len(list))
	for i, item := range list {
		if !isDocument(item) {
			return nil, fmt.Errorf("element %d must be a JSON document", i)
		}
		out = append(out, item)
	}
	return out, nil
}

func isDocument(v any) bool {
	_, ok := v.(bson.D)
	return ok
}

// parseKeyedEntries reads a JSON object of key -> document for PutMany.
func parseKeyedEntries(text string) ([]ring.KeyedEntry, error) {
	v, set, err := parseEJSONValue(text)
	if err != nil {
		return nil, err
	}
	if !set {
		return nil, fmt.Errorf("expected a JSON object of key: document")
	}
	obj, ok := v.(bson.D)
	if !ok {
		return nil, fmt.Errorf("expected a JSON object of key: document, got %T", v)
	}
	if len(obj) == 0 {
		return nil, fmt.Errorf("provide at least one key")
	}
	out := make([]ring.KeyedEntry, 0, len(obj))
	for _, e := range obj {
		if !isDocument(e.Value) {
			return nil, fmt.Errorf("value for key %q must be a JSON document", e.Key)
		}
		out = append(out, ring.KeyedEntry{Key: e.Key, Element: e.Value})
	}
	return out, nil
}

// wholeNumber reads a JSON number that has no fractional part.
func wholeNumber(v any) (int64, bool) {
	switch n := v.(type) {
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		// Beyond 2^53 a float64 no longer holds every whole number exactly.
		if n == math.Trunc(n) && math.Abs(n) <= 1<<53 {
			return int64(n), true
		}
	}
	return 0, false
}

// parseHeapEntries reads a JSON array of {entryID, priority, element} objects
// for PushHeapMany.
func parseHeapEntries(text string) ([]ring.HeapEntry, error) {
	list, err := parseEJSONArray(text)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("provide at least one heap entry")
	}
	out := make([]ring.HeapEntry, 0, len(list))
	for i, item := range list {
		obj, ok := item.(bson.D)
		if !ok {
			return nil, fmt.Errorf("heap entry %d must be a JSON object with entryID, priority and element", i)
		}
		id, _ := lookup(obj, "entryID")
		entryID, _ := id.(string)
		number, _ := lookup(obj, "priority")
		priority, ok := wholeNumber(number)
		element, _ := lookup(obj, "element")
		if entryID == "" || !ok || !isDocument(element) {
			return nil, fmt.Errorf("heap entry %d needs entryID (text), priority (integer) and element (document)", i)
		}
		out = append(out, ring.HeapEntry{EntryID: entryID, Priority: priority, Element: element})
	}
	return out, nil
}

func compactRawList(items []bson.Raw) string {
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = compactJSON(item.String())
	}
	return strings.Join(parts, " | ")
}

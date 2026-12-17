package patch

import (
	"errors"
	"os"
	"strings"
	"testing"
)

var rules = Rules{FieldTypes: []string{"text", "email", "choice", "number"}}

func load(t *testing.T) any {
	t.Helper()
	b, err := os.ReadFile("testdata_form.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func idx(i int) *int { return &i }

func TestRoundTripKeepsOrderAndNumberText(t *testing.T) {
	doc := load(t)
	out := string(Marshal(doc))
	if !strings.Contains(out, `"price": 1.50`) {
		t.Fatalf("number text changed:\n%s", out)
	}
	if strings.Index(out, `"id": "form-1"`) > strings.Index(out, `"version"`) || strings.Index(out, "sec-contact") > strings.Index(out, "sec-billing") {
		t.Fatal("order changed")
	}
	if probs := Check(doc, rules); len(probs) != 0 {
		t.Fatalf("fixture invalid: %v", probs)
	}
}

func TestNestedEditPreservesEverythingElse(t *testing.T) {
	doc := load(t)
	before := string(Marshal(doc))
	p := Patch{BaseRevision: Revision(doc), Ops: []Op{
		{Op: "add", Parent: "sec-contact", Key: "fields", Index: idx(1), Value: map[string]any{"id": "f-phone", "type": "text", "label": "Phone"}},
		{Op: "set", ID: "f-vat", Key: "label", Value: "VAT number"},
	}}
	pv, err := Apply(doc, p, rules)
	if err != nil {
		t.Fatal(err)
	}
	if string(Marshal(doc)) != before {
		t.Fatal("Apply mutated its input")
	}
	if !pv.Untouched || pv.NewRevision == Revision(doc) || len(pv.Changes) != 2 {
		t.Fatalf("%+v", pv)
	}
	out := string(Marshal(pv.Result))
	// the new field sits at the requested index; the billing section is byte-identical; the property keeps its position
	if strings.Index(out, "f-name") > strings.Index(out, "f-phone") || strings.Index(out, "f-phone") > strings.Index(out, "f-email") {
		t.Fatalf("insert position wrong:\n%s", out)
	}
	if !strings.Contains(out, `"label": "VAT number",`+"\n"+`          "visible_if"`) {
		t.Fatalf("edited property moved or other property lost:\n%s", out)
	}
	if !strings.Contains(out, `"price": 1.50`) || !strings.Contains(out, `{"ref": "f-plan"}`) == false && !strings.Contains(out, `"ref": "f-plan"`) {
		t.Fatalf("untouched content changed:\n%s", out)
	}
	billingBefore := before[strings.Index(before, `"id": "sec-billing"`):]
	billingAfter := out[strings.Index(out, `"id": "sec-billing"`):]
	if strings.Replace(billingAfter, "VAT number", "VAT id", 1) != billingBefore {
		t.Fatal("billing section differs beyond the one edited property")
	}
}

func TestRejections(t *testing.T) {
	doc := load(t)
	base := Revision(doc)
	cases := []struct {
		name string
		p    Patch
		want error
		msg  string
	}{
		{"stale base", Patch{BaseRevision: strings.Repeat("0", 64), Ops: []Op{{Op: "set", ID: "f-name", Key: "label", Value: "x"}}}, ErrStale, ""},
		{"unknown id", Patch{BaseRevision: base, Ops: []Op{{Op: "set", ID: "nope", Key: "label", Value: "x"}}}, ErrInvalid, "no node"},
		{"change an id", Patch{BaseRevision: base, Ops: []Op{{Op: "set", ID: "f-name", Key: "id", Value: "f-x"}}}, ErrInvalid, "cannot be changed"},
		{"duplicate id", Patch{BaseRevision: base, Ops: []Op{{Op: "add", Parent: "sec-billing", Key: "fields", Value: map[string]any{"id": "f-name", "type": "text"}}}}, ErrInvalid, "duplicate id"},
		{"bad field type", Patch{BaseRevision: base, Ops: []Op{{Op: "add", Parent: "sec-billing", Key: "fields", Value: map[string]any{"id": "f-new", "type": "hologram"}}}}, ErrInvalid, "unsupported type"},
		{"dangling reference", Patch{BaseRevision: base, Ops: []Op{{Op: "remove", ID: "f-plan"}}}, ErrInvalid, "dangling ref f-plan"},
		{"add without id", Patch{BaseRevision: base, Ops: []Op{{Op: "add", Parent: "sec-billing", Key: "fields", Value: map[string]any{"type": "text"}}}}, ErrInvalid, "with an id"},
		{"index out of range", Patch{BaseRevision: base, Ops: []Op{{Op: "add", Parent: "sec-billing", Key: "fields", Index: idx(9), Value: map[string]any{"id": "f-z", "type": "text"}}}}, ErrInvalid, "out of range"},
		{"unknown op", Patch{BaseRevision: base, Ops: []Op{{Op: "rewrite"}}}, ErrInvalid, "unknown op"},
	}
	for _, c := range cases {
		_, err := Apply(doc, c.p, rules)
		if !errors.Is(err, c.want) || (c.msg != "" && !strings.Contains(err.Error(), c.msg)) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// atomic: a good op followed by a bad one changes nothing
	before := string(Marshal(doc))
	_, err := Apply(doc, Patch{BaseRevision: base, Ops: []Op{{Op: "set", ID: "f-name", Key: "label", Value: "Changed"}, {Op: "set", ID: "ghost", Key: "k", Value: 1}}}, rules)
	if err == nil || string(Marshal(doc)) != before {
		t.Fatal("partial application")
	}
}

func TestAmbiguousIDsAndRemovalOfUnreferencedNode(t *testing.T) {
	dup, _ := Parse([]byte(`{"id":"r","sections":[{"id":"s","fields":[{"id":"a","type":"text"},{"id":"a","type":"text"}]}]}`))
	if _, err := Apply(dup, Patch{BaseRevision: Revision(dup), Ops: []Op{{Op: "set", ID: "a", Key: "label", Value: "x"}}}, rules); err == nil {
		t.Fatal("an invalid base document must not be patched")
	}
	doc := load(t)
	pv, err := Apply(doc, Patch{BaseRevision: Revision(doc), Ops: []Op{{Op: "remove", ID: "f-email"}}}, rules)
	if err != nil || strings.Contains(string(Marshal(pv.Result)), "f-email") || !pv.Untouched {
		t.Fatalf("remove: %v", err)
	}
}

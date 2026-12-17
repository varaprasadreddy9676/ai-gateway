// Package patch is a consumer-side example for #58: edit a large, versioned template through small,
// validated changes instead of regenerating it. A model (or a person) proposes a patch against a base
// revision; this package validates it deterministically, shows a preview, and returns the new document.
// Applying the result to the real store stays with the caller. Documents keep their key order, array
// order and number formatting, so untouched parts are byte-identical.
package patch

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Obj is a JSON object that remembers key order.
type Obj struct {
	Keys []string
	Vals map[string]any
}

func newObj() *Obj { return &Obj{Vals: map[string]any{}} }
func (o *Obj) set(k string, v any) {
	if _, ok := o.Vals[k]; !ok {
		o.Keys = append(o.Keys, k)
	}
	o.Vals[k] = v
}

func parse(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			o := newObj()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k := kt.(string)
				if _, dup := o.Vals[k]; dup {
					return nil, fmt.Errorf("duplicate key %q", k)
				}
				v, err := parse(dec)
				if err != nil {
					return nil, err
				}
				o.set(k, v)
			}
			_, err := dec.Token()
			return o, err
		case '[':
			arr := []any{}
			for dec.More() {
				v, err := parse(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, v)
			}
			_, err := dec.Token()
			return arr, err
		}
	}
	return tok, nil
}

// Parse reads a document, keeping key order and number text.
func Parse(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	v, err := parse(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data after the document")
	}
	return v, nil
}

func write(buf *bytes.Buffer, v any, indent string) {
	switch t := v.(type) {
	case *Obj:
		if len(t.Keys) == 0 {
			buf.WriteString("{}")
			return
		}
		buf.WriteString("{\n")
		for i, k := range t.Keys {
			buf.WriteString(indent + "  ")
			kb, _ := json.Marshal(k)
			buf.Write(kb)
			buf.WriteString(": ")
			write(buf, t.Vals[k], indent+"  ")
			if i < len(t.Keys)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(indent + "}")
	case []any:
		if len(t) == 0 {
			buf.WriteString("[]")
			return
		}
		buf.WriteString("[\n")
		for i, e := range t {
			buf.WriteString(indent + "  ")
			write(buf, e, indent+"  ")
			if i < len(t)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(indent + "]")
	default:
		b, _ := json.Marshal(t)
		buf.Write(b)
	}
}

func Marshal(v any) []byte { var b bytes.Buffer; write(&b, v, ""); return b.Bytes() }

// Revision is the digest a patch must name as its base.
func Revision(doc any) string { h := sha256.Sum256(Marshal(doc)); return hex.EncodeToString(h[:]) }

// Rules are the deterministic checks every result must pass.
type Rules struct {
	FieldTypes []string // allowed values of "type" on objects inside a "fields" array
}

type node struct {
	obj    *Obj
	parent *Obj
	key    string // property of parent holding the array (or the object)
	index  int    // position in that array, -1 if the parent holds the object directly
}

func index(doc any, nodes map[string]*node, dups map[string]bool) {
	var walk func(v any, parent *Obj, key string, idx int)
	walk = func(v any, parent *Obj, key string, idx int) {
		switch t := v.(type) {
		case *Obj:
			if id, ok := t.Vals["id"].(string); ok {
				if _, seen := nodes[id]; seen {
					dups[id] = true
				}
				nodes[id] = &node{obj: t, parent: parent, key: key, index: idx}
			}
			for _, k := range t.Keys {
				walk(t.Vals[k], t, k, -1)
			}
		case []any:
			for i, e := range t {
				walk(e, parent, key, i)
			}
		}
	}
	walk(doc, nil, "", -1)
}

// Check returns every rule violation in doc: duplicate ids, dangling "ref"s, and field types outside the allowed set.
func Check(doc any, r Rules) []string {
	nodes, dups := map[string]*node{}, map[string]bool{}
	index(doc, nodes, dups)
	var problems []string
	for id := range dups {
		problems = append(problems, "duplicate id "+id)
	}
	allowed := map[string]bool{}
	for _, t := range r.FieldTypes {
		allowed[t] = true
	}
	var walk func(v any, inFields bool)
	walk = func(v any, inFields bool) {
		switch t := v.(type) {
		case *Obj:
			if ref, ok := t.Vals["ref"].(string); ok {
				if _, ok := nodes[ref]; !ok {
					problems = append(problems, "dangling ref "+ref)
				}
			}
			if ty, ok := t.Vals["type"].(string); ok && inFields && len(allowed) > 0 && !allowed[ty] {
				problems = append(problems, fmt.Sprintf("field %v has unsupported type %q", t.Vals["id"], ty))
			}
			for _, k := range t.Keys {
				walk(t.Vals[k], k == "fields")
			}
		case []any:
			for _, e := range t {
				walk(e, inFields)
			}
		}
	}
	walk(doc, false)
	sort.Strings(problems)
	return problems
}

type Op struct {
	Op     string `json:"op"` // set | add | remove
	ID     string `json:"id,omitempty"`
	Parent string `json:"parent,omitempty"`
	Key    string `json:"key,omitempty"`
	Index  *int   `json:"index,omitempty"`
	Value  any    `json:"value,omitempty"`
}
type Patch struct {
	BaseRevision string `json:"base_revision"`
	Ops          []Op   `json:"ops"`
}
type Change struct {
	Op     string `json:"op"`
	ID     string `json:"id"`
	Detail string `json:"detail"`
}
type Preview struct {
	Changes     []Change `json:"changes"`
	NewRevision string   `json:"new_revision"`
	Untouched   bool     `json:"untouched_identical"`
	Result      any      `json:"-"`
}

var (
	ErrStale     = errors.New("stale patch: the document changed since the base revision")
	ErrAmbiguous = errors.New("ambiguous target: the id is not unique")
	ErrInvalid   = errors.New("invalid patch")
)

func toValue(v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// Apply validates and applies a patch to a copy of doc. It is atomic: on any error the input is unchanged.
func Apply(doc any, p Patch, r Rules) (Preview, error) {
	var pv Preview
	if p.BaseRevision != Revision(doc) {
		return pv, ErrStale
	}
	if probs := Check(doc, r); len(probs) > 0 {
		return pv, fmt.Errorf("%w: the base document is already invalid: %s", ErrInvalid, strings.Join(probs, "; "))
	}
	work, _ := Parse(Marshal(doc)) // deep copy
	before, _ := Parse(Marshal(doc))
	touched := map[string]bool{}
	for i, op := range p.Ops {
		nodes, dups := map[string]*node{}, map[string]bool{}
		index(work, nodes, dups)
		find := func(id string) (*node, error) {
			if dups[id] {
				return nil, fmt.Errorf("%w: %s", ErrAmbiguous, id)
			}
			n, ok := nodes[id]
			if !ok {
				return nil, fmt.Errorf("%w: op %d: no node with id %q", ErrInvalid, i, id)
			}
			return n, nil
		}
		switch op.Op {
		case "set":
			n, err := find(op.ID)
			if err != nil {
				return pv, err
			}
			if op.Key == "" || op.Key == "id" {
				return pv, fmt.Errorf("%w: op %d: a node's id cannot be changed", ErrInvalid, i)
			}
			v, err := toValue(op.Value)
			if err != nil {
				return pv, fmt.Errorf("%w: op %d: %v", ErrInvalid, i, err)
			}
			n.obj.set(op.Key, v)
			touched[op.ID] = true
			pv.Changes = append(pv.Changes, Change{"set", op.ID, "property " + op.Key})
		case "add":
			n, err := find(op.Parent)
			if err != nil {
				return pv, err
			}
			v, err := toValue(op.Value)
			if err != nil {
				return pv, fmt.Errorf("%w: op %d: %v", ErrInvalid, i, err)
			}
			child, ok := v.(*Obj)
			if !ok || child.Vals["id"] == nil {
				return pv, fmt.Errorf("%w: op %d: an added node must be an object with an id", ErrInvalid, i)
			}
			arr, _ := n.obj.Vals[op.Key].([]any)
			if _, exists := n.obj.Vals[op.Key]; exists && arr == nil {
				return pv, fmt.Errorf("%w: op %d: %q is not an array", ErrInvalid, i, op.Key)
			}
			at := len(arr)
			if op.Index != nil {
				if *op.Index < 0 || *op.Index > len(arr) {
					return pv, fmt.Errorf("%w: op %d: index out of range", ErrInvalid, i)
				}
				at = *op.Index
			}
			arr = append(arr, nil)
			copy(arr[at+1:], arr[at:])
			arr[at] = child
			n.obj.set(op.Key, arr)
			touched[op.Parent] = true
			touched[child.Vals["id"].(string)] = true
			pv.Changes = append(pv.Changes, Change{"add", child.Vals["id"].(string), fmt.Sprintf("into %s.%s at %d", op.Parent, op.Key, at)})
		case "remove":
			n, err := find(op.ID)
			if err != nil {
				return pv, err
			}
			if n.parent == nil {
				return pv, fmt.Errorf("%w: op %d: the root cannot be removed", ErrInvalid, i)
			}
			if arr, ok := n.parent.Vals[n.key].([]any); ok && n.index >= 0 {
				n.parent.Vals[n.key] = append(arr[:n.index:n.index], arr[n.index+1:]...)
			} else {
				return pv, fmt.Errorf("%w: op %d: only array members can be removed", ErrInvalid, i)
			}
			if pid, ok := n.parent.Vals["id"].(string); ok {
				touched[pid] = true
			}
			touched[op.ID] = true
			pv.Changes = append(pv.Changes, Change{"remove", op.ID, "from " + n.key})
		default:
			return pv, fmt.Errorf("%w: op %d: unknown op %q", ErrInvalid, i, op.Op)
		}
	}
	if probs := Check(work, r); len(probs) > 0 {
		return pv, fmt.Errorf("%w: %s", ErrInvalid, strings.Join(probs, "; "))
	}
	pv.Result, pv.NewRevision = work, Revision(work)
	pv.Untouched = untouchedIdentical(before, work, touched)
	if !pv.Untouched {
		return pv, fmt.Errorf("%w: a node outside the edit changed", ErrInvalid)
	}
	return pv, nil
}

// untouchedIdentical confirms every node that is neither touched, an ancestor of a touched node, nor
// inside a touched subtree serializes identically before and after.
func untouchedIdentical(before, after any, touched map[string]bool) bool {
	bn, an := map[string]*node{}, map[string]*node{}
	index(before, bn, map[string]bool{})
	index(after, an, map[string]bool{})
	affected := map[string]bool{}
	var mark func(v any, in bool, ids map[string]bool)
	mark = func(v any, in bool, ids map[string]bool) {
		switch t := v.(type) {
		case *Obj:
			id, _ := t.Vals["id"].(string)
			subtree := in || touched[id]
			sawTouched := touched[id]
			for _, k := range t.Keys {
				mark(t.Vals[k], subtree, ids)
				if sub, ok := t.Vals[k].(*Obj); ok {
					if sid, ok := sub.Vals["id"].(string); ok && ids[sid] {
						sawTouched = true
					}
				}
			}
			if subtree || sawTouched {
				if id != "" {
					ids[id] = true
				}
			}
			if sawTouched || subtree {
				return
			}
		case []any:
			for _, e := range t {
				mark(e, in, ids)
				if o, ok := e.(*Obj); ok {
					if id, ok := o.Vals["id"].(string); ok && ids[id] {
						// an array member was affected; its holder is marked by the caller loop below
					}
				}
			}
		}
	}
	mark(before, false, affected)
	mark(after, false, affected)
	// propagate "affected" up through ancestors
	for changed := true; changed; {
		changed = false
		for id, n := range an {
			if affected[id] && n.parent != nil {
				if pid, ok := n.parent.Vals["id"].(string); ok && !affected[pid] {
					affected[pid], changed = true, true
				}
			}
		}
		for id, n := range bn {
			if affected[id] && n.parent != nil {
				if pid, ok := n.parent.Vals["id"].(string); ok && !affected[pid] {
					affected[pid], changed = true, true
				}
			}
		}
	}
	for id, n := range bn {
		if affected[id] {
			continue
		}
		m, ok := an[id]
		if !ok || !bytes.Equal(Marshal(n.obj), Marshal(m.obj)) {
			return false
		}
	}
	return true
}

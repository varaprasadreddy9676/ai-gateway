// Package docchat is a consumer-side example for #50: answer "which fee applies on date D?" across a
// contract, a later amendment and a price sheet. Documents are extracted and indexed once per revision
// (content digest); page and cell references survive; unreadable pages are named; numbers come from
// exact decimal arithmetic, and conflicts are reported rather than resolved by guessing.
package docchat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/varaprasadreddy9676/ai-gateway/internal/docadapt"
)

type Doc struct {
	Name  string
	Bytes []byte
}

type Ref struct {
	Doc   string `json:"doc"`
	Page  int    `json:"page,omitempty"`
	Sheet string `json:"sheet,omitempty"`
	Cell  string `json:"cell,omitempty"`
}

func (r Ref) String() string {
	switch {
	case r.Cell != "":
		return fmt.Sprintf("%s %s!%s", r.Doc, r.Sheet, r.Cell)
	default:
		return fmt.Sprintf("%s p.%d", r.Doc, r.Page)
	}
}

type Section struct {
	Ref  Ref
	Text string
}

type Index struct {
	Digest     string
	Sections   []Section
	Unreadable []string
}

// Store indexes each document once per content digest.
type Store struct {
	idx         map[string]*Index
	Extractions int // how many times a document was actually extracted
}

func NewStore() *Store { return &Store{idx: map[string]*Index{}} }

func (s *Store) Index(d Doc) (*Index, error) {
	h := sha256.Sum256(d.Bytes)
	digest := hex.EncodeToString(h[:])
	if ix, ok := s.idx[d.Name+"@"+digest]; ok {
		return ix, nil
	}
	adapter, ok := docadapt.ForPath(d.Name)
	if !ok {
		return nil, fmt.Errorf("no adapter for %s", d.Name)
	}
	art, err := docadapt.Extract(context.Background(), adapter, d.Bytes, docadapt.DefaultLimits())
	if err != nil {
		return nil, err
	}
	s.Extractions++
	ix := &Index{Digest: digest}
	lines := strings.Split(art.Text, "\n")
	for _, seg := range art.Map {
		if seg.Page > 0 {
			ix.Sections = append(ix.Sections, Section{Ref{Doc: d.Name, Page: seg.Page}, strings.Join(lines[seg.StartLine-1:seg.EndLine], " ")})
		}
	}
	for _, c := range art.Cells {
		ix.Sections = append(ix.Sections, Section{Ref{Doc: d.Name, Sheet: c.Sheet, Cell: c.Ref}, c.Value})
	}
	for _, u := range art.Units {
		if u.Status != "ok" && u.Page > 0 {
			ix.Unreadable = append(ix.Unreadable, fmt.Sprintf("%s p.%d (%s)", d.Name, u.Page, u.Reason))
		}
	}
	s.idx[d.Name+"@"+digest] = ix
	return ix, nil
}

type Statement struct {
	Ref       Ref
	Amount    int64 // cents
	Effective string
}

var stmtRe = regexp.MustCompile(`(?i)fee\D{0,40}?(\d+\.\d{2})\D{0,40}?effective\s+(\d{4}-\d{2}-\d{2})`)

func cents(s string) int64 {
	p := strings.Split(s, ".")
	var w, f int64
	fmt.Sscan(p[0], &w)
	fmt.Sscan(p[1], &f)
	return w*100 + f
}

type Answer struct {
	Date         string      `json:"date"`
	FeeCents     int64       `json:"fee_cents"`
	Controlling  *Ref        `json:"controlling"`
	Corroborated *Ref        `json:"corroborated_by,omitempty"`
	Conflicts    []string    `json:"unresolved_conflicts"`
	Unreadable   []string    `json:"unreadable_pages"`
	Considered   []Statement `json:"considered"`
}

// FeeOnDate finds dated fee statements in text sections, picks the latest one effective on or before
// date, and cross-checks it against the price-sheet cell for the item. A mismatch is a conflict, not a
// silent choice.
func FeeOnDate(ixs []*Index, date, sheetItem string) (Answer, error) {
	a := Answer{Date: date, Conflicts: []string{}, Unreadable: []string{}}
	var stmts []Statement
	for _, ix := range ixs {
		a.Unreadable = append(a.Unreadable, ix.Unreadable...)
		for _, s := range ix.Sections {
			if s.Ref.Page == 0 {
				continue
			}
			for _, m := range stmtRe.FindAllStringSubmatch(s.Text, -1) {
				stmts = append(stmts, Statement{s.Ref, cents(m[1]), m[2]})
			}
		}
	}
	sort.SliceStable(stmts, func(i, j int) bool { return stmts[i].Effective < stmts[j].Effective })
	var ctrl *Statement
	for i := range stmts {
		if stmts[i].Effective <= date {
			ctrl = &stmts[i]
		}
	}
	if ctrl == nil {
		return a, fmt.Errorf("no fee statement is effective on %s; cannot answer", date)
	}
	a.FeeCents, a.Controlling, a.Considered = ctrl.Amount, &ctrl.Ref, stmts
	// the price sheet: find the row whose first cell is the item, read the amount beside it
	for _, ix := range ixs {
		byCell := map[string]Section{}
		for _, s := range ix.Sections {
			if s.Ref.Cell != "" {
				byCell[s.Ref.Sheet+"!"+s.Ref.Cell] = s
			}
		}
		for _, s := range ix.Sections {
			if s.Ref.Cell != "" && s.Text == sheetItem && s.Ref.Cell[0] == 'A' {
				next := byCell[s.Ref.Sheet+"!B"+s.Ref.Cell[1:]]
				if next.Ref.Cell == "" {
					continue
				}
				price := next.Text
				if !strings.Contains(price, ".") {
					price += ".00"
				}
				r := next.Ref
				if cents(price) == ctrl.Amount {
					a.Corroborated = &r
				} else {
					a.Conflicts = append(a.Conflicts, fmt.Sprintf("%s says %s but %s says %d.%02d", r, price, ctrl.Ref, ctrl.Amount/100, ctrl.Amount%100))
				}
			}
		}
	}
	return a, nil
}

// Relevant returns the fewest sections that mention every query term (reading the minimum first).
func Relevant(ixs []*Index, terms ...string) []Section {
	var out []Section
	for _, ix := range ixs {
		for _, s := range ix.Sections {
			ok := true
			for _, t := range terms {
				if !strings.Contains(strings.ToLower(s.Text), strings.ToLower(t)) {
					ok = false
				}
			}
			if ok {
				out = append(out, s)
			}
		}
	}
	return out
}

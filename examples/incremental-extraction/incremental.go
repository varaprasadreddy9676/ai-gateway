// Package incremental is a consumer-side example for #60: reprocess a folder of forms each day without
// redoing unchanged work. Results are reused only when the page content (normalized, so a rescan with
// identical text counts as unchanged) AND the schema, prompt and model revision all match and policy
// allows reuse. Dependent totals are recomputed from per-page results whenever any page changes.
package incremental

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
)

type Doc struct {
	ID    string   // opaque, scoped to one authorization boundary
	Pages []string // page text as read; "" means unreadable
}

type Config struct {
	Scope, Schema, Prompt, Model string
	AllowReuse                   bool
	MinConfidence                float64
}

// Field is what an extractor returns for one page.
type Field struct {
	Amount     int64 // cents
	Confidence float64
}

type Extractor func(page string) (Field, error)

type PageResult struct {
	Page   int    `json:"page"`
	Field  Field  `json:"field"`
	Source string `json:"source"` // "doc/page" location
	Reused bool   `json:"reused"`
}

type DocResult struct {
	ID        string       `json:"id"`
	Pages     []PageResult `json:"pages"`
	Total     int64        `json:"total_cents"` // depends on every accepted page
	Escalated []string     `json:"escalated"`   // unreadable or low-confidence pages, left out of the total
}

type Stats struct{ Inferred, Reused, Escalated int }

type cached struct {
	key   string
	field Field
}

// Manifest remembers prior page results by location.
type Manifest struct{ entries map[string]cached }

func NewManifest() *Manifest { return &Manifest{entries: map[string]cached{}} }

func norm(s string) string { return strings.Join(strings.Fields(s), " ") }

func (c Config) key(page string) string {
	h := sha256.Sum256([]byte(strings.Join([]string{c.Scope, c.Schema, c.Prompt, c.Model, norm(page)}, "\x00")))
	return hex.EncodeToString(h[:])
}

// Run processes docs, calling ex only for pages whose cached result is missing, stale or disallowed.
func Run(docs []Doc, cfg Config, m *Manifest, ex Extractor) ([]DocResult, Stats) {
	var st Stats
	out := []DocResult{}
	sort.Slice(docs, func(i, j int) bool { return docs[i].ID < docs[j].ID })
	for _, d := range docs {
		dr := DocResult{ID: d.ID, Escalated: []string{}}
		for i, page := range d.Pages {
			loc := d.ID + "/" + itoa(i+1)
			if strings.TrimSpace(page) == "" {
				dr.Escalated = append(dr.Escalated, loc+": unreadable page")
				st.Escalated++
				continue
			}
			k := cfg.key(page)
			var f Field
			reused := false
			if c, ok := m.entries[loc]; ok && c.key == k && cfg.AllowReuse {
				f, reused = c.field, true
				st.Reused++
			} else {
				var err error
				if f, err = ex(page); err != nil {
					dr.Escalated = append(dr.Escalated, loc+": extraction failed")
					st.Escalated++
					continue
				}
				st.Inferred++
				m.entries[loc] = cached{k, f}
			}
			if f.Confidence < cfg.MinConfidence {
				dr.Escalated = append(dr.Escalated, loc+": low confidence")
				st.Escalated++
				continue
			}
			dr.Pages = append(dr.Pages, PageResult{Page: i + 1, Field: f, Source: loc, Reused: reused})
			dr.Total += f.Amount
		}
		out = append(out, dr)
	}
	return out, st
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}

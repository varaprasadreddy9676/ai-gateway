// Package timeline is a consumer-side example for #57: normalize sanitized logs from several services
// before any model sees them. Clock skew per service is corrected, exact duplicate lines are collapsed,
// repetitive events are summarized with references to the original lines, and hypotheses are ranked by
// the evidence for and against them. It proposes read-only checks as data; it never runs anything.
package timeline

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Line struct {
	File    string
	Num     int // 1-based line number in File
	Service string
	Raw     string // "2026-03-01T10:00:05Z corr=abc message text"
}

type Event struct {
	At      time.Time `json:"at"`
	Service string    `json:"service"`
	Corr    string    `json:"correlation_id"`
	Message string    `json:"message"`
	Refs    []string  `json:"refs"` // original lines: file:line
	Count   int       `json:"count"`
}

var lineRe = regexp.MustCompile(`^(\S+)\s+corr=(\S+)\s+(.*)$`)

// Normalize parses lines, applies each service's skew (the amount its clock runs AHEAD of true time),
// drops exact duplicates (same service, corrected time, correlation id and message) while keeping every
// reference, and returns events in time order. Unparseable lines are returned separately, never dropped silently.
func Normalize(lines []Line, skew map[string]time.Duration) (events []Event, rejected []string) {
	type key struct {
		svc, corr, msg string
		at             time.Time
	}
	idx := map[key]int{}
	for _, l := range lines {
		m := lineRe.FindStringSubmatch(l.Raw)
		if m == nil {
			rejected = append(rejected, fmt.Sprintf("%s:%d unparseable", l.File, l.Num))
			continue
		}
		ts, err := time.Parse(time.RFC3339, m[1])
		if err != nil {
			rejected = append(rejected, fmt.Sprintf("%s:%d bad timestamp", l.File, l.Num))
			continue
		}
		ts = ts.Add(-skew[l.Service]).UTC()
		k := key{l.Service, m[2], m[3], ts}
		ref := fmt.Sprintf("%s:%d", l.File, l.Num)
		if i, ok := idx[k]; ok {
			events[i].Refs = append(events[i].Refs, ref)
			continue
		}
		idx[k] = len(events)
		events = append(events, Event{At: ts, Service: l.Service, Corr: m[2], Message: m[3], Refs: []string{ref}, Count: 1})
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].At.Before(events[j].At) })
	return events, rejected
}

type Burst struct {
	Service string   `json:"service"`
	Message string   `json:"message"`
	Count   int      `json:"count"`
	First   string   `json:"first_ref"`
	Last    string   `json:"last_ref"`
	Refs    []string `json:"sample_refs"`
}

// Summarize groups repeated messages (same service and text once digits are masked) with first/last references.
func Summarize(events []Event, minRepeat int) []Burst {
	digits := regexp.MustCompile(`\d+`)
	groups := map[string]*Burst{}
	var order []string
	for _, e := range events {
		k := e.Service + "|" + digits.ReplaceAllString(e.Message, "#")
		b := groups[k]
		if b == nil {
			b = &Burst{Service: e.Service, Message: digits.ReplaceAllString(e.Message, "#"), First: e.Refs[0]}
			groups[k] = b
			order = append(order, k)
		}
		b.Count++
		b.Last = e.Refs[0]
		if len(b.Refs) < 3 {
			b.Refs = append(b.Refs, e.Refs[0])
		}
	}
	var out []Burst
	for _, k := range order {
		if groups[k].Count >= minRepeat {
			out = append(out, *groups[k])
		}
	}
	return out
}

type Hypothesis struct {
	Name     string
	Supports *regexp.Regexp
	Against  *regexp.Regexp
	Check    string // a suggested READ-ONLY check; never executed here
}
type Ranked struct {
	Name          string   `json:"name"`
	Score         int      `json:"score"`
	For           []string `json:"supporting_refs"`
	Against       []string `json:"contrary_refs"`
	ReadOnlyCheck string   `json:"suggested_read_only_check"`
}

// Rank scores each hypothesis by (supporting - contrary) events, citing the original lines. A
// hypothesis with no supporting evidence scores zero however recent a related event was.
func Rank(events []Event, hs []Hypothesis) []Ranked {
	var out []Ranked
	for _, h := range hs {
		r := Ranked{Name: h.Name, ReadOnlyCheck: h.Check}
		for _, e := range events {
			switch {
			case h.Against != nil && h.Against.MatchString(e.Message):
				r.Score--
				r.Against = append(r.Against, e.Refs[0])
			case h.Supports != nil && h.Supports.MatchString(e.Message):
				r.Score++
				r.For = append(r.For, e.Refs[0])
			}
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}

func Describe(e Event) string {
	return fmt.Sprintf("%s %s corr=%s %s", e.At.Format("15:04:05"), e.Service, e.Corr, strings.TrimSpace(e.Message))
}

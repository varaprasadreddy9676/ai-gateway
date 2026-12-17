// Package opsmetrics is a consumer-side example for #54: explain why turnaround time changed across
// sites with deterministic, reproducible numbers. Timestamps are bucketed in each site's own time zone,
// missing end times are counted (not imputed), cohort sizes are always reported, the change in the
// overall mean is split exactly into a within-site part and a mix-shift part, and coincident events are
// listed as associations only, never as causes.
package opsmetrics

import (
	"fmt"
	"math"
	"sort"
	"time"
)

type Rec struct {
	Site       string
	Start, End string // RFC3339; End may be empty (still open or lost)
}

type Event struct {
	At    string // RFC3339
	Site  string // "" = all sites
	Label string
}

type Cohort struct {
	Site    string  `json:"site"`
	Month   string  `json:"month"`
	N       int     `json:"n"`
	Missing int     `json:"missing_end"`
	Mean    float64 `json:"mean_hours"`
	Median  float64 `json:"median_hours"`
	P90     float64 `json:"p90_hours"`
	LowN    bool    `json:"low_n"` // fewer than MinN records: percentiles are not stable
	Query   string  `json:"query"` // the filter that reproduces this row
}

const MinN = 5

func hours(start, end string) (float64, bool) {
	s, e1 := time.Parse(time.RFC3339, start)
	e, e2 := time.Parse(time.RFC3339, end)
	if e1 != nil || e2 != nil || e.Before(s) {
		return 0, false
	}
	return e.Sub(s).Hours(), true
}

func nearestRank(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return math.NaN()
	}
	i := int(math.Ceil(q*float64(len(sorted)))) - 1
	if i < 0 {
		i = 0
	}
	return sorted[i]
}

// Cohorts groups records by site and by the month of their START in the site's local time zone.
func Cohorts(recs []Rec, tz map[string]string, site string) (map[string]Cohort, error) {
	type acc struct {
		vals    []float64
		missing int
	}
	groups := map[string]*acc{}
	for _, r := range recs {
		if site != "" && r.Site != site {
			continue
		}
		loc, err := time.LoadLocation(tz[r.Site])
		if tz[r.Site] == "" {
			err = fmt.Errorf("no time zone configured")
		}
		if err != nil {
			return nil, fmt.Errorf("site %s: %w", r.Site, err)
		}
		st, err := time.Parse(time.RFC3339, r.Start)
		if err != nil {
			return nil, fmt.Errorf("record for %s: bad start %q", r.Site, r.Start)
		}
		key := r.Site + "|" + st.In(loc).Format("2006-01")
		a := groups[key]
		if a == nil {
			a = &acc{}
			groups[key] = a
		}
		if h, ok := hours(r.Start, r.End); ok {
			a.vals = append(a.vals, h)
		} else {
			a.missing++
		}
	}
	out := map[string]Cohort{}
	for k, a := range groups {
		var s, m string
		fmt.Sscanf(k, "%s", &s)
		for i := range k {
			if k[i] == '|' {
				s, m = k[:i], k[i+1:]
			}
		}
		sort.Float64s(a.vals)
		c := Cohort{Site: s, Month: m, N: len(a.vals), Missing: a.missing, LowN: len(a.vals) < MinN}
		sum := 0.0
		for _, v := range a.vals {
			sum += v
		}
		if c.N > 0 {
			c.Mean, c.Median, c.P90 = sum/float64(c.N), nearestRank(a.vals, 0.5), nearestRank(a.vals, 0.9)
		}
		c.Query = fmt.Sprintf("site=%s AND local_month(start)=%s AND end IS NOT NULL", s, m)
		out[k] = c
	}
	return out, nil
}

	Prev     string  `json:"previous_month"`
	Cur      string  `json:"current_month"`
	MeanPrev float64 `json:"previous_mean_hours"`
	MeanCur  float64 `json:"current_mean_hours"`
	MeanPrev, MeanCur float64  `json:"overall_mean_hours"`
	Change            float64  `json:"change_hours"`
	Within            float64  `json:"within_site_hours"` // sum of w1*(m1-m0)
	Mix               float64  `json:"mix_shift_hours"`   // sum of (w1-w0)*m0
	Sites             []string `json:"sites_decomposed"`
	NotDecomposed     []string `json:"sites_in_one_month_only"`
}

// Decompose splits the change in the mean over the sites present in BOTH months into within-site and
// mix-shift parts (they sum exactly to the change). Sites present in only one month are listed, not forced in.
func Decompose(c map[string]Cohort, prev, cur string) Decomposition {
	d := Decomposition{Prev: prev, Cur: cur}
	sites := map[string]bool{}
	for _, v := range c {
		sites[v.Site] = true
	}
	var both []string
	for s := range sites {
		a, okA := c[s+"|"+prev]
		b, okB := c[s+"|"+cur]
		if okA && okB && a.N > 0 && b.N > 0 {
			both = append(both, s)
		} else {
			d.NotDecomposed = append(d.NotDecomposed, s)
		}
	}
	sort.Strings(both)
	sort.Strings(d.NotDecomposed)
	d.Sites = both
	var n0, n1 float64
	for _, s := range both {
		n0 += float64(c[s+"|"+prev].N)
		n1 += float64(c[s+"|"+cur].N)
	}
	for _, s := range both {
		a, b := c[s+"|"+prev], c[s+"|"+cur]
		w0, w1 := float64(a.N)/n0, float64(b.N)/n1
		d.MeanPrev += w0 * a.Mean
		d.MeanCur += w1 * b.Mean
		d.Within += w1 * (b.Mean - a.Mean)
		d.Mix += (w1 - w0) * a.Mean
	}
	d.Change = d.MeanCur - d.MeanPrev
	return d
}

type Observation struct {
	Statement  string   `json:"statement"`
	Coincident []string `json:"coincident_events"`
	Status     string   `json:"status"` // always "association_only"
	Needed     string   `json:"evidence_that_would_establish_a_cause"`
}

// Associate lists events that fall inside the month at the site. It never asserts causation.
func Associate(events []Event, tz map[string]string, site, month string) Observation {
	o := Observation{Status: "association_only", Coincident: []string{}, Needed: "a controlled comparison, such as sites or cases that did and did not receive the change, with the same case mix"}
	loc, err := time.LoadLocation(tz[site])
	if err != nil {
		loc = time.UTC
	}
	for _, e := range events {
		t, err := time.Parse(time.RFC3339, e.At)
		if err == nil && (e.Site == "" || e.Site == site) && t.In(loc).Format("2006-01") == month {
			o.Coincident = append(o.Coincident, e.Label)
		}
	}
	o.Statement = fmt.Sprintf("%d event(s) coincide with %s in %s; this is an association, not evidence of cause", len(o.Coincident), site, month)
	return o
}

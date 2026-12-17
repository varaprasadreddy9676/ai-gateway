package opsmetrics

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

var tz = map[string]string{"north": "UTC", "east": "America/New_York", "tiny": "UTC"}

func ts(month string, day, hour int) string {
	return fmt.Sprintf("%s-%02dT%02d:00:00Z", month, day, hour)
}

// rec builds a record starting on the given day taking h hours.
func rec(site, month string, day int, h int) Rec {
	s := time.Date(2026, 1, day, 8, 0, 0, 0, time.UTC)
	start := fmt.Sprintf("%s-%02dT08:00:00Z", month, day)
	end := s.Add(time.Duration(h) * time.Hour).Format(time.RFC3339)
	end = strings.Replace(end, "2026-01-", month+"-", 1)
	return Rec{site, start, end}
}

func seeded() []Rec {
	var r []Rec
	// north: 10 records each month, 10h -> 14h
	for d := 1; d <= 10; d++ {
		r = append(r, rec("north", "2026-02", d, 10), rec("north", "2026-03", d, 14))
	}
	// east: 5 in Feb at 20h; 15 in March at 22h (volume shifts toward the slower site)
	for d := 1; d <= 5; d++ {
		r = append(r, rec("east", "2026-02", d, 20))
	}
	for d := 1; d <= 15; d++ {
		r = append(r, rec("east", "2026-03", d, 22))
	}
	// tiny: 3 records, one missing end
	r = append(r, rec("tiny", "2026-03", 2, 5), rec("tiny", "2026-03", 3, 7), Rec{"tiny", ts("2026-03", 4, 8), ""})
	return r
}

func TestSeededCohortsAndExactDecomposition(t *testing.T) {
	c, err := Cohorts(seeded(), tz, "")
	if err != nil {
		t.Fatal(err)
	}
	n3 := c["north|2026-03"]
	if n3.N != 10 || n3.Mean != 14 || n3.Median != 14 || n3.P90 != 14 || n3.LowN {
		t.Fatalf("north march: %+v", n3)
	}
	tiny := c["tiny|2026-03"]
	if tiny.N != 2 || tiny.Missing != 1 || !tiny.LowN || tiny.Mean != 6 {
		t.Fatalf("uneven/missing cohort: %+v", tiny)
	}
	d := Decompose(c, "2026-02", "2026-03")
	// overall Feb mean = (10*10 + 5*20)/15 = 13.333; Mar = (10*14 + 15*22)/25 = 18.8
	if math.Abs(d.MeanPrev-13.3333333) > 1e-6 || math.Abs(d.MeanCur-18.8) > 1e-9 {
		t.Fatalf("means: %+v", d)
	}
	if math.Abs(d.Within+d.Mix-d.Change) > 1e-9 {
		t.Fatalf("parts do not sum to the change: %+v", d)
	}
	if d.Mix <= 0 || d.Within <= 0 {
		t.Errorf("both effects are positive here: %+v", d)
	}
	if len(d.NotDecomposed) != 1 || d.NotDecomposed[0] != "tiny" {
		t.Errorf("one-month-only site must be listed, not forced in: %+v", d.NotDecomposed)
	}
	if !strings.Contains(n3.Query, "site=north") || !strings.Contains(n3.Query, "end IS NOT NULL") {
		t.Errorf("no reproducible query: %q", n3.Query)
	}
}

func TestTimeZoneBoundaryAndFollowUpDenominator(t *testing.T) {
	// 2026-03-01T02:00Z is still February 28th in New York.
	r := []Rec{{"east", "2026-03-01T02:00:00Z", "2026-03-01T06:00:00Z"}, {"east", "2026-03-01T12:00:00Z", "2026-03-01T13:00:00Z"}}
	c, _ := Cohorts(r, tz, "")
	if c["east|2026-02"].N != 1 || c["east|2026-03"].N != 1 {
		t.Fatalf("local-month bucketing: %+v", c)
	}
	// a follow-up filter recomputes the denominator instead of reusing the overall one
	all, _ := Cohorts(seeded(), tz, "")
	only, _ := Cohorts(seeded(), tz, "east")
	if _, ok := only["north|2026-03"]; ok || only["east|2026-03"].N != 15 || all["east|2026-03"].N != 15 {
		t.Fatalf("filter: %+v", only)
	}
	if _, err := Cohorts([]Rec{{"mars", "2026-03-01T00:00:00Z", ""}}, tz, ""); err == nil {
		t.Fatal("an unknown site time zone must be an error, not UTC by default")
	}
}

func TestCoincidentReleaseIsNeverAProvenCause(t *testing.T) {
	o := Associate([]Event{{At: "2026-03-10T09:00:00Z", Label: "release 2.4"}, {At: "2026-02-10T09:00:00Z", Site: "north", Label: "old release"}}, tz, "north", "2026-03")
	if o.Status != "association_only" || len(o.Coincident) != 1 || o.Coincident[0] != "release 2.4" {
		t.Fatalf("%+v", o)
	}
	if strings.Contains(strings.ToLower(o.Statement), "caused") || o.Needed == "" {
		t.Errorf("statement overreaches: %q", o.Statement)
	}
}

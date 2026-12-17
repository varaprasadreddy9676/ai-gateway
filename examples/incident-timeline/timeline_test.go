package timeline

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

// A synthetic incident: after a deploy of "billing", the worker's queue drains slowly because the DB
// pool is saturated. The worker's clock runs 90s ahead. Files arrive rotated and out of order, and one
// line appears twice (a duplicated shipper).
func fixture() []Line {
	mk := func(file string, svc string, raws ...string) (out []Line) {
		for i, r := range raws {
			out = append(out, Line{File: file, Num: i + 1, Service: svc, Raw: r})
		}
		return
	}
	var all []Line
	all = append(all, mk("worker.log.1", "worker",
		"2026-03-01T10:02:05Z corr=j1 job started",
		"2026-03-01T10:02:35Z corr=j1 db pool exhausted waiting for connection",
		"2026-03-01T10:02:35Z corr=j1 db pool exhausted waiting for connection", // duplicate
		"2026-03-01T10:03:05Z corr=j2 db pool exhausted waiting for connection",
		"2026-03-01T10:03:35Z corr=j3 db pool exhausted waiting for connection",
		"garbled line without structure")...)
	all = append(all, mk("deploy.log", "deployer",
		"2026-03-01T10:00:00Z corr=rel-7 deploying billing 2.4.1",
		"2026-03-01T10:00:30Z corr=rel-7 deploy of billing finished")...)
	all = append(all, mk("api.log", "api",
		"2026-03-01T10:01:10Z corr=j1 enqueue job 101",
		"2026-03-01T10:01:40Z corr=j2 enqueue job 102",
		"2026-03-01T10:02:00Z corr=j3 enqueue job 103")...)
	return all
}

var skew = map[string]time.Duration{"worker": 90 * time.Second}

func TestNormalizeCorrectsSkewDedupesAndReportsRejects(t *testing.T) {
	ev, rejected := Normalize(fixture(), skew)
	if len(rejected) != 1 || !strings.Contains(rejected[0], "worker.log.1:6") {
		t.Fatalf("rejected: %v", rejected)
	}
	if len(ev) != 9 { // 10 parseable lines minus one duplicate
		t.Fatalf("%d events", len(ev))
	}
	for i := 1; i < len(ev); i++ {
		if ev[i].At.Before(ev[i-1].At) {
			t.Fatal("not in time order")
		}
	}
	// the worker's "job started" (10:02:05 on its clock) really happened at 10:00:35, after the deploy finished
	for _, e := range ev {
		if e.Message == "job started" && e.At.Format("15:04:05") != "10:00:35" {
			t.Errorf("skew not applied: %s", e.At)
		}
		if strings.Contains(e.Message, "pool exhausted") && e.Corr == "j1" && len(e.Refs) != 2 {
			t.Errorf("duplicate lost its reference: %v", e.Refs)
		}
	}
	if Describe(ev[0]) == "" || ev[0].Service != "deployer" {
		t.Errorf("first event: %+v", ev[0])
	}
}

func TestRepetitionSummaryAndRankingKeepEvidence(t *testing.T) {
	ev, _ := Normalize(fixture(), skew)
	bursts := Summarize(ev, 3)
	found := false
	for _, b := range bursts {
		if strings.HasPrefix(b.Message, "db pool exhausted") {
			found = true
			if b.Count != 3 || !strings.HasPrefix(b.First, "worker.log.1:") || b.Last == "" {
				t.Errorf("burst: %+v", b)
			}
		}
	}
	if !found {
		t.Fatalf("no burst: %+v", bursts)
	}
	ranked := Rank(ev, []Hypothesis{
		{Name: "database pool saturation", Supports: regexp.MustCompile(`pool exhausted`), Check: "read the pool size and active connection gauges"},
		{Name: "bad billing deploy", Supports: regexp.MustCompile(`deploy of billing finished`), Against: regexp.MustCompile(`pool exhausted`), Check: "diff billing 2.4.1 against 2.4.0 (read-only)"},
	})
	if ranked[0].Name != "database pool saturation" || ranked[0].Score != 3 || len(ranked[0].For) != 3 {
		t.Fatalf("ranking: %+v", ranked)
	}
	// the misleading recent deploy is not promoted just because it is recent: contrary evidence counts
	if ranked[1].Score >= 0 || len(ranked[1].Against) == 0 || ranked[1].ReadOnlyCheck == "" {
		t.Errorf("deploy hypothesis: %+v", ranked[1])
	}
	_ = fmt.Sprint
}

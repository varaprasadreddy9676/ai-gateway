package incremental

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

// extractor reads "AMOUNT=<cents> CONF=<0..1>" from the page text and counts calls.
func counting(calls *int) Extractor {
	return func(page string) (Field, error) {
		*calls++
		var f Field
		for _, tok := range strings.Fields(page) {
			if v, ok := strings.CutPrefix(tok, "AMOUNT="); ok {
				f.Amount, _ = strconv.ParseInt(v, 10, 64)
			}
			if v, ok := strings.CutPrefix(tok, "CONF="); ok {
				f.Confidence, _ = strconv.ParseFloat(v, 64)
			}
		}
		if f.Confidence == 0 {
			return f, errors.New("no confidence")
		}
		return f, nil
	}
}

func docs() []Doc {
	return []Doc{
		{ID: "form-a", Pages: []string{"AMOUNT=1000 CONF=0.99", "AMOUNT=250 CONF=0.95"}},
		{ID: "form-b", Pages: []string{"AMOUNT=400 CONF=0.97"}},
	}
}

var cfg = Config{Scope: "tenant-1", Schema: "v1", Prompt: "p1", Model: "m1", AllowReuse: true, MinConfidence: 0.9}

func TestUnchangedBatchAvoidsInferenceAndChangedPageUpdatesTotals(t *testing.T) {
	m, calls := NewManifest(), 0
	res, st := Run(docs(), cfg, m, counting(&calls))
	if calls != 3 || st.Inferred != 3 || res[0].Total != 1250 || res[1].Total != 400 {
		t.Fatalf("first run: calls=%d %+v %+v", calls, st, res)
	}
	// next day, nothing changed except whitespace from a rescan
	rescan := docs()
	rescan[0].Pages[0] = "  AMOUNT=1000\n CONF=0.99 "
	calls = 0
	_, st = Run(rescan, cfg, m, counting(&calls))
	if calls != 0 || st.Reused != 3 {
		t.Fatalf("unchanged batch re-ran inference: calls=%d %+v", calls, st)
	}
	// one page replaced: exactly one inference, and the dependent total follows
	changed := docs()
	changed[0].Pages[1] = "AMOUNT=300 CONF=0.96"
	calls = 0
	res, st = Run(changed, cfg, m, counting(&calls))
	if calls != 1 || st.Reused != 2 || res[0].Total != 1300 || res[1].Total != 400 {
		t.Fatalf("replace one page: calls=%d %+v %+v", calls, st, res)
	}
}

func TestRevisionChangesAndPolicyForceReprocessing(t *testing.T) {
	for name, c := range map[string]Config{
		"new prompt":       {Scope: "tenant-1", Schema: "v1", Prompt: "p2", Model: "m1", AllowReuse: true, MinConfidence: 0.9},
		"new model":        {Scope: "tenant-1", Schema: "v1", Prompt: "p1", Model: "m2", AllowReuse: true, MinConfidence: 0.9},
		"new schema":       {Scope: "tenant-1", Schema: "v2", Prompt: "p1", Model: "m1", AllowReuse: true, MinConfidence: 0.9},
		"other scope":      {Scope: "tenant-2", Schema: "v1", Prompt: "p1", Model: "m1", AllowReuse: true, MinConfidence: 0.9},
		"reuse disallowed": {Scope: "tenant-1", Schema: "v1", Prompt: "p1", Model: "m1", AllowReuse: false, MinConfidence: 0.9},
	} {
		m, calls := NewManifest(), 0
		Run(docs(), cfg, m, counting(&calls))
		calls = 0
		Run(docs(), c, m, counting(&calls))
		if calls != 3 {
			t.Errorf("%s: reused stale results (%d calls)", name, calls)
		}
	}
}

func TestUnreadableAndLowConfidencePagesEscalateAndStayOutOfTotals(t *testing.T) {
	d := []Doc{{ID: "scan", Pages: []string{"AMOUNT=500 CONF=0.99", "", "AMOUNT=999 CONF=0.40"}}}
	res, st := Run(d, cfg, NewManifest(), counting(new(int)))
	if res[0].Total != 500 || len(res[0].Escalated) != 2 || st.Escalated != 2 {
		t.Fatalf("%+v %+v", res[0], st)
	}
	if !strings.Contains(res[0].Escalated[0], "scan/2: unreadable") || !strings.Contains(res[0].Escalated[1], "scan/3: low confidence") {
		t.Fatalf("locations: %v", res[0].Escalated)
	}
	if res[0].Pages[0].Source != "scan/1" {
		t.Fatal("source location missing")
	}
}

package reconcile

import "testing"

func TestParseAmountIsExactAndStrict(t *testing.T) {
	for in, want := range map[string]Cents{"0.10": 10, "1234": 123400, "19.9": 1990, "-5.05": -505, "0.3": 30} {
		if got, err := ParseAmount(in); err != nil || got != want {
			t.Errorf("%q: %v %v", in, got, err)
		}
	}
	for _, bad := range []string{"1,234.50", "1e3", "12.345", "", "$5", "1.2.3"} {
		if _, err := ParseAmount(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	// 0.1 + 0.2 is exactly 0.30 in cents, which floats cannot promise
	a, _ := ParseAmount("0.1")
	b, _ := ParseAmount("0.2")
	if (a + b).String() != "0.30" {
		t.Fatal("decimal sum inexact")
	}
}

func TestSeededMonthMatchesExactlyAndSeparatesCauses(t *testing.T) {
	inv := []Invoice{
		{1, "INV-1", 10000, "2026-05-10"}, // paid in full
		{2, "INV-2", 25000, "2026-05-12"}, // partial
		{3, "INV-3", 5000, "2026-05-20"},  // settles next period
		{4, "INV-4", 7000, "2026-05-21"},  // paid twice in the export
		{5, "INV-5", 3000, "2026-05-22"},  // unpaid
		{6, "INV-6", 4000, "2026-05-23"},  // paid then reversed
	}
	led := []Entry{
		{1, "INV-1", 10000, "2026-05-11", "payment"},
		{2, "INV-2", 10000, "2026-05-13", "payment"},
		{3, "INV-3", 2000, "2026-05-25", "payment"}, {4, "INV-3", 3000, "2026-06-02", "payment"},
		{5, "INV-4", 7000, "2026-05-22", "payment"}, {6, "INV-4", 7000, "2026-05-22", "payment"},
		{7, "INV-6", 4000, "2026-05-24", "payment"}, {8, "INV-6", -4000, "2026-05-27", "reversal"},
		{9, "INV-9", 1500, "2026-05-28", "payment"}, // no invoice
	}
	rep, err := Run(inv, led, "2026-05-31")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, e := range rep.Exceptions {
		got[e.Ref] = append(got[e.Ref], e.Category)
	}
	want := map[string][]string{"INV-2": {"partial_payment"}, "INV-3": {"timing_difference"}, "INV-4": {"duplicate"}, "INV-5": {"unmatched_invoice"}, "INV-6": {"amount_mismatch"}, "INV-9": {"unmatched_ledger"}}
	if len(got) != len(want) {
		t.Fatalf("exceptions: %v", got)
	}
	for r, cats := range want {
		if len(got[r]) != 1 || got[r][0] != cats[0] {
			t.Errorf("%s: %v want %v", r, got[r], cats)
		}
	}
	// INV-1 and INV-4 (once the duplicate is removed) match exactly
	if rep.MatchedCount != 2 || rep.MatchedTotal != "170.00" {
		t.Errorf("matched %d %s", rep.MatchedCount, rep.MatchedTotal)
	}
	// unexplained = INV-2 balance 150.00 + INV-5 30.00 + INV-6 40.00 (settled 0 after reversal) - INV-9 15.00
	if rep.Unexplained != "205.00" {
		t.Errorf("unexplained %s", rep.Unexplained)
	}
	// every total reconciles exactly: invoiced 510.00, settled (dups excluded, June row excluded)
	// Invoiced 540.00, settled 305.00 (duplicates and the June payment excluded). The 235.00 gap is exactly
	// the unexplained 205.00 plus the 30.00 that settles next period.
	if rep.InvoiceTotal != "540.00" || rep.LedgerTotal != "305.00" {
		t.Errorf("totals %s %s", rep.InvoiceTotal, rep.LedgerTotal)
	}
	for _, e := range rep.Exceptions {
		if e.Rule == "" || (len(e.InvoiceRows) == 0 && len(e.LedgerRows) == 0) {
			t.Errorf("exception lacks its rule or source rows: %+v", e)
		}
	}
	// deterministic: a second run is identical
	rep2, _ := Run(inv, led, "2026-05-31")
	if len(rep2.Exceptions) != len(rep.Exceptions) || rep2.Unexplained != rep.Unexplained {
		t.Error("not deterministic")
	}
}

func TestMissingReferenceIsRejectedNotGuessed(t *testing.T) {
	if _, err := Run([]Invoice{{Row: 7}}, nil, "2026-05-31"); err == nil {
		t.Fatal("invoice without a reference accepted")
	}
}

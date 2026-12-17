// Package reconcile is a consumer-side example for #53: a deterministic join of an invoice export and a
// ledger export using exact decimal arithmetic (integer cents, never floats), producing an exception
// report with the source rows and the rule applied to each. Only the exceptions are meant to be shown to
// an agent; the matched bulk never needs a model. It never posts adjustments: the output is a report.
package reconcile

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type Cents int64

var amountRe = regexp.MustCompile(`^(-)?(\d+)(?:\.(\d{1,2}))?$`)

// ParseAmount parses "1234.50" (no thousands separators, at most two decimals) into cents.
func ParseAmount(s string) (Cents, error) {
	m := amountRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, fmt.Errorf("not a plain decimal amount: %q", s)
	}
	whole, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil {
		return 0, err
	}
	frac := m[3] + strings.Repeat("0", 2-len(m[3]))
	f, _ := strconv.ParseInt(frac, 10, 64)
	v := whole*100 + f
	if m[1] == "-" {
		v = -v
	}
	return Cents(v), nil
}

func (c Cents) String() string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	return fmt.Sprintf("%s%d.%02d", sign, c/100, c%100)
}

type Invoice struct {
	Row    int
	Ref    string
	Amount Cents
	Due    string // YYYY-MM-DD
}
type Entry struct {
	Row    int
	Ref    string
	Amount Cents // payments positive, reversals negative
	Date   string
	Kind   string // payment | reversal
}

type Exception struct {
	Ref         string `json:"ref"`
	Category    string `json:"category"` // duplicate | partial_payment | timing_difference | unmatched_invoice | unmatched_ledger | amount_mismatch
	Rule        string `json:"rule"`
	Invoiced    string `json:"invoiced"`
	Settled     string `json:"settled"`
	Difference  string `json:"difference"`
	InvoiceRows []int  `json:"invoice_rows"`
	LedgerRows  []int  `json:"ledger_rows"`
	Suggestion  string `json:"possible_explanation"`
}

type Report struct {
	PeriodEnd    string      `json:"period_end"`
	MatchedCount int         `json:"matched_count"`
	MatchedTotal string      `json:"matched_total"`
	Exceptions   []Exception `json:"exceptions"`
	InvoiceTotal string      `json:"invoice_total"`
	LedgerTotal  string      `json:"ledger_total"`
	Unexplained  string      `json:"unexplained_difference"`
}

var ErrInput = errors.New("invalid input")

// Run joins the exports. periodEnd (YYYY-MM-DD) separates timing differences (settled after the period)
// from genuine ones. A ledger row with the same ref, amount, date and kind as an earlier one is a
// duplicate and is excluded from the settled total, then reported.
func Run(invoices []Invoice, ledger []Entry, periodEnd string) (Report, error) {
	rep := Report{PeriodEnd: periodEnd, Exceptions: []Exception{}}
	inv := map[string][]Invoice{}
	for _, i := range invoices {
		if i.Ref == "" {
			return rep, fmt.Errorf("%w: invoice row %d has no reference", ErrInput, i.Row)
		}
		inv[i.Ref] = append(inv[i.Ref], i)
	}
	type key struct {
		ref, date, kind string
		amt             Cents
	}
	seen := map[key]bool{}
	led := map[string][]Entry{}
	dups := map[string][]Entry{}
	for _, e := range ledger {
		k := key{e.Ref, e.Date, e.Kind, e.Amount}
		if seen[k] {
			dups[e.Ref] = append(dups[e.Ref], e)
			continue
		}
		seen[k] = true
		led[e.Ref] = append(led[e.Ref], e)
	}
	refs := map[string]bool{}
	for r := range inv {
		refs[r] = true
	}
	for r := range led {
		refs[r] = true
	}
	for r := range dups {
		refs[r] = true
	}
	var sorted []string
	for r := range refs {
		sorted = append(sorted, r)
	}
	sort.Strings(sorted)
	var invTotal, ledTotal, matchedTotal, unexplained Cents
	rows := func(es []Entry) []int {
		out := []int{}
		for _, e := range es {
			out = append(out, e.Row)
		}
		return out
	}
	for _, ref := range sorted {
		var billed, settled, late Cents
		var invRows []int
		for _, i := range inv[ref] {
			billed += i.Amount
			invRows = append(invRows, i.Row)
		}
		for _, e := range led[ref] {
			if e.Date > periodEnd {
				late += e.Amount
			} else {
				settled += e.Amount
			}
		}
		invTotal += billed
		ledTotal += settled
		base := Exception{Ref: ref, Invoiced: billed.String(), Settled: settled.String(), Difference: (billed - settled).String(), InvoiceRows: invRows, LedgerRows: rows(led[ref])}
		if base.InvoiceRows == nil {
			base.InvoiceRows = []int{}
		}
		if d := dups[ref]; len(d) > 0 {
			x := base
			x.Category, x.Rule = "duplicate", "same ref, amount, date and kind as an earlier ledger row; excluded from the settled total"
			x.LedgerRows = rows(d)
			x.Suggestion = "the export may have been loaded twice, or the payment was entered twice"
			rep.Exceptions = append(rep.Exceptions, x)
		}
		_, hasInv := inv[ref]
		_, hasLed := led[ref]
		switch {
		case !hasInv && !hasLed:
			// only duplicates of rows that were themselves excluded cannot occur; nothing more to say
		case hasInv && !hasLed:
			x := base
			x.Category, x.Rule = "unmatched_invoice", "no ledger row for this reference"
			x.Suggestion = "unpaid, or paid under a different reference"
			rep.Exceptions = append(rep.Exceptions, x)
			unexplained += billed
		case !hasInv:
			x := base
			x.Category, x.Rule = "unmatched_ledger", "no invoice for this reference"
			x.Suggestion = "payment on account, a missing invoice or a mistyped reference"
			rep.Exceptions = append(rep.Exceptions, x)
			unexplained -= settled
		case billed == settled:
			rep.MatchedCount++
			matchedTotal += billed
		case late > 0 && billed == settled+late:
			x := base
			x.Category, x.Rule = "timing_difference", "the remaining amount was settled after the period end"
			x.Difference = (billed - settled).String()
			x.Suggestion = "settles in the next period; no correction expected"
			rep.Exceptions = append(rep.Exceptions, x)
		case settled > 0 && settled < billed:
			x := base
			x.Category, x.Rule = "partial_payment", "settled amount is positive and below the invoiced amount"
			x.Suggestion = "balance outstanding"
			rep.Exceptions = append(rep.Exceptions, x)
			unexplained += billed - settled
		default:
			x := base
			x.Category, x.Rule = "amount_mismatch", "settled amount differs from the invoiced amount and no rule explains it"
			x.Suggestion = "needs a person: possible reversal, overpayment or keying error"
			rep.Exceptions = append(rep.Exceptions, x)
			unexplained += billed - settled
		}
	}
	rep.MatchedTotal, rep.InvoiceTotal, rep.LedgerTotal, rep.Unexplained = matchedTotal.String(), invTotal.String(), ledTotal.String(), unexplained.String()
	return rep, nil
}

// Package review is a consumer-side example for #59: review a change using project history and verified
// test evidence. Inputs are immutable and in memory (the review never writes). A finding must cite a
// changed line and the supporting behavior; a regression outside the diff is found by checking the
// project's recorded decisions against the changed code and listing callers in unchanged files; warnings
// already resolved stay closed; and tests count as passed only when a supplied report says so.
package review

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

type File struct {
	Path    string
	Content string
}

type Change struct {
	Path     string
	Old, New string
}

// Decision is a recorded design requirement: the body of Symbol must keep matching Invariant.
type Decision struct {
	ID        string
	Symbol    string
	Statement string
	Invariant *regexp.Regexp
}

type TestReport struct {
	Name     string
	Status   string // passed | failed
	Evidence string // where the result came from (CI run, log excerpt id)
}

type Finding struct {
	ID          string   `json:"id"`
	Severity    string   `json:"severity"`
	Path        string   `json:"path"`
	Line        int      `json:"line"` // a changed line in the new file
	Claim       string   `json:"claim"`
	Decision    string   `json:"supporting_decision"`
	Callers     []string `json:"affected_callers_outside_diff"`
	Fingerprint string   `json:"fingerprint"`
}

type Result struct {
	Findings      []Finding `json:"findings"`
	Suppressed    []string  `json:"suppressed_already_resolved"`
	TestsObserved []string  `json:"tests_observed"` // supplied evidence only
	TestsProposed []string  `json:"tests_proposed"` // not run, not claimed
}

func fingerprint(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:6])
}

// funcBody returns the lines of "func Symbol(" through the closing "}" at column 0, with 1-based line numbers.
func funcBody(src, sym string) (start int, lines []string, ok bool) {
	all := strings.Split(src, "\n")
	re := regexp.MustCompile(`^func (\([^)]*\) )?` + regexp.QuoteMeta(sym) + `\(`)
	for i, l := range all {
		if re.MatchString(l) {
			for j := i; j < len(all); j++ {
				lines = append(lines, all[j])
				if all[j] == "}" {
					return i + 1, lines, true
				}
			}
		}
	}
	return 0, nil, false
}

// firstDivergence returns the 1-based line in new where it first differs from old (a deletion shows up
// as the line that now sits where removed lines used to be), or 0 when the files are identical.
func firstDivergence(old, new string) int {
	o, n := strings.Split(old, "\n"), strings.Split(new, "\n")
	for i := 0; i < len(n); i++ {
		if i >= len(o) || o[i] != n[i] {
			return i + 1
		}
	}
	if len(o) > len(n) {
		return len(n)
	}
	return 0
}

// Review checks every decision against the changed files. project is the unchanged remainder of the repository.
func Review(changes []Change, project []File, decisions []Decision, resolved map[string]bool, tests []TestReport) Result {
	var res Result
	changedPath := map[string]bool{}
	for _, c := range changes {
		changedPath[c.Path] = true
	}
	for _, d := range decisions {
		for _, c := range changes {
			start, body, ok := funcBody(c.New, d.Symbol)
			if !ok {
				continue
			}
			if d.Invariant.MatchString(strings.Join(body, "\n")) {
				continue // the invariant still holds
			}
			line := firstDivergence(c.Old, c.New)
			if line < start || line >= start+len(body) {
				continue // the change is outside this function, so this diff did not break the decision
			}
			f := Finding{Severity: "high", Path: c.Path, Line: line, Decision: d.ID, Callers: []string{}, Claim: fmt.Sprintf("%s no longer satisfies decision %s: %s", d.Symbol, d.ID, d.Statement)}
			callRe := regexp.MustCompile(`\b` + regexp.QuoteMeta(d.Symbol) + `\(`)
			for _, pf := range project {
				if changedPath[pf.Path] {
					continue
				}
				for i, l := range strings.Split(pf.Content, "\n") {
					if callRe.MatchString(l) {
						f.Callers = append(f.Callers, fmt.Sprintf("%s:%d", pf.Path, i+1))
					}
				}
			}
			f.Fingerprint = fingerprint(d.ID, c.Path, d.Symbol)
			f.ID = "F-" + f.Fingerprint
			if resolved[f.Fingerprint] {
				res.Suppressed = append(res.Suppressed, f.ID)
				continue
			}
			res.Findings = append(res.Findings, f)
		}
	}
	for _, t := range tests {
		if t.Status == "passed" && t.Evidence != "" {
			res.TestsObserved = append(res.TestsObserved, t.Name+" (passed, evidence: "+t.Evidence+")")
		} else if t.Status == "failed" {
			res.TestsObserved = append(res.TestsObserved, t.Name+" (FAILED, evidence: "+t.Evidence+")")
		}
	}
	for _, f := range res.Findings {
		res.TestsProposed = append(res.TestsProposed, "add a test that "+f.Claim[:strings.Index(f.Claim, " no longer")]+" keeps its recorded invariant (proposed, not run)")
	}
	return res
}

// ClaimPassed is the only way to say a test passed: it refuses without a supplied report.
func ClaimPassed(name string, tests []TestReport) error {
	for _, t := range tests {
		if t.Name == name {
			if t.Status != "passed" {
				return fmt.Errorf("test %q did not pass (status %s)", name, t.Status)
			}
			if t.Evidence == "" {
				return fmt.Errorf("test %q has no evidence attached", name)
			}
			return nil
		}
	}
	return fmt.Errorf("no evidence supplied for test %q; it cannot be reported as passed", name)
}

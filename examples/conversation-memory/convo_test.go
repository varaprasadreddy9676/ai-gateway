package convo

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

func at(days int) time.Time { return t0.AddDate(0, 0, days) }

func scenario(t *testing.T) *Log {
	t.Helper()
	l := &Log{}
	for _, e := range []Event{
		{ID: "e1", At: at(0), Speaker: "alice", Kind: Commitment, Text: "call the customer back about the invoice", Source: "ticket-9"},
		{ID: "e2", At: at(1), Speaker: "alice", Kind: Preference, Key: "contact_time", Text: "mornings", Source: "call-1"},
		{ID: "e3", At: at(8), Speaker: "bob", Kind: Commitment, Text: "send the revised quote", Source: "ticket-9"},
		{ID: "e4", At: at(9), Speaker: "bob", Kind: Fulfilled, Ref: "e1", Source: "call-2"},
		{ID: "e5", At: at(15), Speaker: "carol", Kind: Preference, Key: "contact_time", Text: "after 4pm", Source: "email-3"},
		{ID: "e6", At: at(15), Speaker: "model", Kind: Suggestion, Text: "customer may want a payment plan", Source: "summary"},
	} {
		if err := l.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

func TestThreeStaffOverSeveralWeeks(t *testing.T) {
	s := scenario(t).Derive()
	if len(s.Pending) != 1 || s.Pending[0].EventID != "e3" {
		t.Errorf("pending: %+v", s.Pending)
	}
	if len(s.Fulfilled) != 1 || s.Fulfilled[0].EventID != "e1" {
		t.Errorf("the completed callback must not be reopened: %+v", s.Fulfilled)
	}
	if s.Preferences["contact_time"].Text != "after 4pm" || len(s.Superseded) != 1 || s.Superseded[0].Text != "mornings" {
		t.Errorf("preference change: %+v %+v", s.Preferences, s.Superseded)
	}
	if len(s.Suggestions) != 1 {
		t.Errorf("suggestion must stay separate: %+v", s.Suggestions)
	}
	for _, it := range s.Pending {
		if strings.Contains(it.Text, "payment plan") {
			t.Error("an inferred suggestion was promoted to a commitment")
		}
	}
	b := s.Brief()
	if !strings.Contains(b, "Open commitments:\n- send the revised quote (e3, bob)") || !strings.Contains(b, "contact_time: after 4pm") || !strings.Contains(b, "Superseded (do not act on):\n- mornings") {
		t.Errorf("brief:\n%s", b)
	}
	if e, ok := scenario(t).Get("e2"); !ok || e.Text != "mornings" {
		t.Error("earlier turns must stay fetchable on demand")
	}
}

func TestLogIsAppendOnlyAndRejectsBadEvents(t *testing.T) {
	l := scenario(t)
	cases := map[string]Event{
		"duplicate":    {ID: "e1", At: at(20), Kind: Message},
		"out of order": {ID: "x", At: at(2), Kind: Message},
		"unknown ref":  {ID: "y", At: at(21), Kind: Fulfilled, Ref: "nope"},
		"no ref":       {ID: "z", At: at(22), Kind: Correction},
	}
	want := map[string]error{"duplicate": ErrDuplicate, "out of order": ErrOutOfOrder, "unknown ref": ErrUnknownRef, "no ref": ErrUnknownRef}
	for name, e := range cases {
		if err := l.Append(e); !errors.Is(err, want[name]) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(l.events) != 6 {
		t.Fatal("a rejected event changed the log")
	}
}

// Only the changed turns are folded: deriving incrementally equals deriving from scratch, including
// a later correction of an old commitment.
func TestIncrementalDerivationEqualsFullDerivation(t *testing.T) {
	l := scenario(t)
	prev := l.Derive()
	n := len(l.events)
	for _, e := range []Event{
		{ID: "e7", At: at(30), Speaker: "alice", Kind: Correction, Ref: "e3", Text: "send the revised quote with the new discount", Source: "ticket-9"},
		{ID: "e8", At: at(31), Speaker: "alice", Kind: Correction, Ref: "e6", Source: "review"},
	} {
		if err := l.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	inc, full := l.DeriveFrom(prev, n), l.Derive()
	if !reflect.DeepEqual(inc, full) {
		t.Fatalf("incremental differs:\n%+v\n%+v", inc, full)
	}
	if len(full.Pending) != 1 || full.Pending[0].EventID != "e7" || len(full.Suggestions) != 0 {
		t.Errorf("corrections: %+v", full)
	}
}

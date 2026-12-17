// Package convo is a consumer-side example for #51: durable, application-owned memory for a conversation
// that several people handle over weeks. The history is an append-only event log; the compact state shown
// to a fresh session is derived from it, never edited. Confirmed commitments are kept apart from inferred
// suggestions, and a correction supersedes an earlier event without deleting it.
package convo

import (
	"errors"
	"fmt"
	"sort"
	"time"
)

type Kind string

const (
	Message    Kind = "message"
	Commitment Kind = "commitment" // someone promised something
	Fulfilled  Kind = "fulfilled"  // refers to a commitment via Ref
	Preference Kind = "preference" // a stated preference (e.g. contact time); a later one supersedes
	Correction Kind = "correction" // refers to an earlier event via Ref; supersedes it
	Suggestion Kind = "suggestion" // inferred, not confirmed by the customer or staff
)

type Event struct {
	ID      string
	At      time.Time
	Speaker string
	Kind    Kind
	Text    string
	Key     string // preferences with the same key supersede each other
	Ref     string // the event this one refers to
	Source  string // where it came from (ticket, call note)
}

type Log struct{ events []Event }

var ErrOutOfOrder = errors.New("events must be appended in time order")
var ErrDuplicate = errors.New("duplicate event id")
var ErrUnknownRef = errors.New("referenced event does not exist")

// Append adds an event. The log is never edited or truncated.
func (l *Log) Append(e Event) error {
	for _, x := range l.events {
		if x.ID == e.ID {
			return ErrDuplicate
		}
	}
	if n := len(l.events); n > 0 && e.At.Before(l.events[n-1].At) {
		return ErrOutOfOrder
	}
	if e.Ref != "" && l.find(e.Ref) < 0 {
		return fmt.Errorf("%w: %s", ErrUnknownRef, e.Ref)
	}
	if (e.Kind == Fulfilled || e.Kind == Correction) && e.Ref == "" {
		return fmt.Errorf("%w: %s needs a ref", ErrUnknownRef, e.Kind)
	}
	l.events = append(l.events, e)
	return nil
}

func (l *Log) find(id string) int {
	for i, e := range l.events {
		if e.ID == id {
			return i
		}
	}
	return -1
}

// Get fetches one earlier event on demand (what a fresh session does instead of replaying everything).
func (l *Log) Get(id string) (Event, bool) {
	if i := l.find(id); i >= 0 {
		return l.events[i], true
	}
	return Event{}, false
}

type Item struct {
	EventID string `json:"event_id"`
	Text    string `json:"text"`
	Speaker string `json:"speaker"`
	Source  string `json:"source"`
}
type State struct {
	Pending     []Item          `json:"pending"`
	Fulfilled   []Item          `json:"fulfilled"`
	Superseded  []Item          `json:"superseded"`
	Preferences map[string]Item `json:"preferences"`
	Suggestions []Item          `json:"suggestions"` // inferred, never treated as commitments
	Events      int             `json:"events_seen"`
}

func item(e Event) Item { return Item{e.ID, e.Text, e.Speaker, e.Source} }

// Derive folds the whole log into a compact state.
func (l *Log) Derive() State { return l.DeriveFrom(State{}, 0) }

// DeriveFrom continues from a state computed over the first n events, folding only the new ones. A
// correction or fulfilment of an old event is handled by moving that item between lists.
func (l *Log) DeriveFrom(prev State, n int) State {
	st := prev
	if st.Preferences == nil {
		st.Preferences = map[string]Item{}
	}
	move := func(list *[]Item, id string) (Item, bool) {
		for i, it := range *list {
			if it.EventID == id {
				*list = append((*list)[:i:i], (*list)[i+1:]...)
				return it, true
			}
		}
		return Item{}, false
	}
	for _, e := range l.events[n:] {
		switch e.Kind {
		case Commitment:
			st.Pending = append(st.Pending, item(e))
		case Fulfilled:
			if it, ok := move(&st.Pending, e.Ref); ok {
				it.Source = e.Source
				st.Fulfilled = append(st.Fulfilled, it)
			}
		case Preference:
			if old, ok := st.Preferences[e.Key]; ok {
				st.Superseded = append(st.Superseded, old)
			}
			st.Preferences[e.Key] = item(e)
		case Correction:
			for _, list := range []*[]Item{&st.Pending, &st.Fulfilled, &st.Suggestions} {
				if it, ok := move(list, e.Ref); ok {
					st.Superseded = append(st.Superseded, it)
				}
			}
			if e.Text != "" {
				st.Pending = append(st.Pending, item(e))
			}
		case Suggestion:
			st.Suggestions = append(st.Suggestions, item(e))
		}
	}
	st.Events = len(l.events)
	return st
}

// Brief renders the state as a short, stable text for a fresh session. It lists IDs so earlier turns can be fetched.
func (s State) Brief() string {
	out := ""
	sec := func(title string, items []Item) {
		if len(items) == 0 {
			return
		}
		out += title + ":\n"
		for _, it := range items {
			out += fmt.Sprintf("- %s (%s, %s)\n", it.Text, it.EventID, it.Speaker)
		}
	}
	sec("Open commitments", s.Pending)
	sec("Completed", s.Fulfilled)
	keys := make([]string, 0, len(s.Preferences))
	for k := range s.Preferences {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var prefs []Item
	for _, k := range keys {
		it := s.Preferences[k]
		it.Text = k + ": " + it.Text
		prefs = append(prefs, it)
	}
	sec("Current preferences", prefs)
	sec("Inferred, unconfirmed", s.Suggestions)
	sec("Superseded (do not act on)", s.Superseded)
	return out
}

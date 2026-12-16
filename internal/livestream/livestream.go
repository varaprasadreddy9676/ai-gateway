// Package livestream is the provider-neutral core of live transcription: the versioned handshake,
// sequencing, de-duplication, gap reporting, segment revisions, a bounded resumable event log, and
// bounded subscriber queues. Transport (WebSocket, SSE) and provider adapters sit outside it.
package livestream

import (
	"errors"
	"fmt"
	"sort"
	"sync"
)

const ProtocolVersion = 1

// Operation names a distinct stream output. Transcription keeps the original language; translation
// is a separate output linked to its source segment.
type Operation string

const (
	Transcription Operation = "transcription"
	Translation   Operation = "translation"
)

type Format struct {
	Encoding   string `json:"encoding"` // pcm_s16le | opus | mulaw
	SampleRate int    `json:"sample_rate"`
	Channels   int    `json:"channels"`
}

type Handshake struct {
	Version         int         `json:"version"`
	Format          Format      `json:"format"`
	Language        string      `json:"language"` // "" or "auto" requests detection
	Operations      []Operation `json:"operations"`
	TargetLanguages []string    `json:"target_languages,omitempty"`
}

// Capabilities is what one provider adapter supports. An adapter that supports nothing is "no
// provider": the gateway answers with an explicit unsupported response before any audio is read.
type Capabilities struct {
	Encodings       []string
	MaxChannels     int
	SourceLanguages []string
	AutoDetect      bool
	TargetLanguages map[string][]string // source -> targets
	Simultaneous    bool                // transcription and translation in one stream
	Resumable       bool
}

type Problem struct{ Field, Reason string }

func (p *Problem) Error() string { return p.Field + ": " + p.Reason }

func has(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// Validate checks the handshake against the adapter before any audio is accepted.
func (h Handshake) Validate(c Capabilities) *Problem {
	if h.Version != ProtocolVersion {
		return &Problem{"version", fmt.Sprintf("unsupported protocol version %d (supported: %d)", h.Version, ProtocolVersion)}
	}
	if !has(c.Encodings, h.Format.Encoding) {
		return &Problem{"format.encoding", "unsupported encoding " + h.Format.Encoding}
	}
	if h.Format.SampleRate < 8000 || h.Format.SampleRate > 48000 {
		return &Problem{"format.sample_rate", "must be between 8000 and 48000"}
	}
	if h.Format.Channels < 1 || h.Format.Channels > c.MaxChannels {
		return &Problem{"format.channels", fmt.Sprintf("must be between 1 and %d", c.MaxChannels)}
	}
	if len(h.Operations) == 0 {
		return &Problem{"operations", "at least one operation is required"}
	}
	wantT, wantX := false, false
	for _, op := range h.Operations {
		switch op {
		case Transcription:
			wantT = true
		case Translation:
			wantX = true
		default:
			return &Problem{"operations", "unknown operation " + string(op)}
		}
	}
	auto := h.Language == "" || h.Language == "auto"
	if auto && !c.AutoDetect {
		return &Problem{"language", "automatic language detection is not supported"}
	}
	if !auto && !has(c.SourceLanguages, h.Language) {
		return &Problem{"language", "unsupported source language " + h.Language}
	}
	if wantX {
		if len(h.TargetLanguages) == 0 {
			return &Problem{"target_languages", "required for translation"}
		}
		if auto {
			return &Problem{"language", "translation requires an explicit source language"}
		}
		for _, tl := range h.TargetLanguages {
			if !has(c.TargetLanguages[h.Language], tl) {
				return &Problem{"target_languages", fmt.Sprintf("translation %s->%s is not supported", h.Language, tl)}
			}
		}
	}
	if wantT && wantX && !c.Simultaneous {
		return &Problem{"operations", "simultaneous transcription and translation is not supported by this provider"}
	}
	return nil
}

// Chunk is one client audio chunk. Seq increases by one per channel; a retransmission reuses its Seq.
type Chunk struct {
	Channel int
	Seq     int64
	Data    []byte
	Millis  int
}

// Hypothesis is what an adapter returns for a chunk.
type Hypothesis struct {
	Operation Operation
	Segment   string // stable segment id
	Source    string // for translations: the source segment id
	Language  string
	Text      string
	Final     bool
	Err       string // adapter-reported failure of this output
}

type Adapter interface {
	Capabilities() Capabilities
	Process(Chunk) []Hypothesis
}

// Event is one entry of the ordered, resumable stream.
type Event struct {
	Seq       int64     `json:"seq"`
	Type      string    `json:"type"` // partial | final | gap | duplicate_ignored | translation_error | dropped
	Operation Operation `json:"operation,omitempty"`
	Segment   string    `json:"segment,omitempty"`
	Source    string    `json:"source_segment,omitempty"`
	Revision  int       `json:"revision,omitempty"`
	Language  string    `json:"language,omitempty"`
	Text      string    `json:"text,omitempty"`
	Channel   int       `json:"channel,omitempty"`
	From, To  int64     `json:"-"`
	Detail    string    `json:"detail,omitempty"`
}

var (
	ErrResumeExpired = errors.New("livestream: events before that cursor are no longer retained")
	ErrSlowConsumer  = errors.New("livestream: subscriber too slow; reconnect and resume from the last cursor")
)

type Usage struct {
	AudioMillis map[Operation]int64 `json:"audio_ms_by_operation"`
}

// Session holds one stream's state. It is safe for concurrent use.
type Session struct {
	mu        sync.Mutex
	hs        Handshake
	adapter   Adapter
	retain    int
	events    []Event
	next      int64
	nextChunk map[int]int64
	revisions map[string]int
	finalized map[string]bool
	subs      map[*Subscriber]struct{}
	usage     Usage
	closed    bool
}

func NewSession(h Handshake, a Adapter, retain int) (*Session, *Problem) {
	if p := h.Validate(a.Capabilities()); p != nil {
		return nil, p
	}
	if retain <= 0 {
		retain = 1024
	}
	return &Session{hs: h, adapter: a, retain: retain, next: 1, nextChunk: map[int]int64{}, revisions: map[string]int{},
		finalized: map[string]bool{}, subs: map[*Subscriber]struct{}{}, usage: Usage{AudioMillis: map[Operation]int64{}}}, nil
}

func (s *Session) emit(e Event) {
	e.Seq = s.next
	s.next++
	s.events = append(s.events, e)
	if len(s.events) > s.retain {
		s.events = s.events[len(s.events)-s.retain:]
	}
	for sub := range s.subs {
		sub.offer(e)
	}
}

// Feed accepts a chunk. Retransmitted chunks are ignored (and noted), a jump in Seq is reported as a
// gap and processing continues from the new position, so nothing is silently lost or duplicated.
func (s *Session) Feed(c Chunk) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	want := s.nextChunk[c.Channel]
	switch {
	case c.Seq < want:
		s.emit(Event{Type: "duplicate_ignored", Channel: c.Channel, From: c.Seq, To: c.Seq, Detail: fmt.Sprintf("chunk %d already received", c.Seq)})
		return
	case c.Seq > want:
		s.emit(Event{Type: "gap", Channel: c.Channel, From: want, To: c.Seq - 1, Detail: fmt.Sprintf("chunks %d-%d were not received", want, c.Seq-1)})
	}
	s.nextChunk[c.Channel] = c.Seq + 1
	for _, op := range s.hs.Operations {
		s.usage.AudioMillis[op] += int64(c.Millis)
	}
	for _, h := range s.adapter.Process(c) {
		s.apply(c.Channel, h)
	}
}

func (s *Session) apply(channel int, h Hypothesis) {
	key := string(h.Operation) + "/" + h.Segment
	if h.Err != "" {
		// A failed output never touches finalized original captions.
		s.emit(Event{Type: string(h.Operation) + "_error", Operation: h.Operation, Segment: h.Segment, Source: h.Source, Channel: channel, Detail: h.Err})
		return
	}
	if s.finalized[key] {
		return // a segment is final exactly once; late hypotheses are dropped
	}
	s.revisions[key]++
	typ := "partial"
	if h.Final {
		typ = "final"
		s.finalized[key] = true
	}
	s.emit(Event{Type: typ, Operation: h.Operation, Segment: h.Segment, Source: h.Source, Revision: s.revisions[key], Language: h.Language, Text: h.Text, Channel: channel})
}

// Resume returns the events after cursor, or ErrResumeExpired if the log no longer reaches back that
// far. Adapters that cannot resume advertise Resumable=false and the gateway does not offer this.
func (s *Session) Resume(cursor int64) ([]Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.events) > 0 && cursor+1 < s.events[0].Seq {
		return nil, ErrResumeExpired
	}
	var out []Event
	for _, e := range s.events {
		if e.Seq > cursor {
			out = append(out, e)
		}
	}
	return out, nil
}

func (s *Session) Usage() Usage {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := Usage{AudioMillis: map[Operation]int64{}}
	for k, v := range s.usage.AudioMillis {
		u.AudioMillis[k] = v
	}
	return u
}

func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for sub := range s.subs {
		sub.close(nil)
	}
}

// Subscriber is a bounded view of the stream. Partial events that do not fit are dropped and
// reported once as a "dropped" event (they are superseded by later revisions); a final event that
// does not fit disconnects the subscriber, which then resumes from its last cursor. The queue never
// grows past its capacity.
type Subscriber struct {
	mu      sync.Mutex
	cap     int
	queue   []Event
	dropped int
	err     error
	done    bool
	wake    chan struct{}
}

func (s *Session) Subscribe(capacity int) *Subscriber {
	if capacity < 2 {
		capacity = 2
	}
	sub := &Subscriber{cap: capacity, wake: make(chan struct{}, 1)}
	s.mu.Lock()
	s.subs[sub] = struct{}{}
	s.mu.Unlock()
	return sub
}

func (b *Subscriber) offer(e Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done {
		return
	}
	if len(b.queue) >= b.cap-1 { // one slot is reserved for the dropped marker
		if e.Type == "partial" {
			b.dropped++
			return
		}
		b.done, b.err = true, ErrSlowConsumer
		b.signal()
		return
	}
	b.queue = append(b.queue, e)
	b.signal()
}

func (b *Subscriber) signal() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (b *Subscriber) close(err error) {
	b.mu.Lock()
	b.done, b.err = true, err
	b.mu.Unlock()
	b.signal()
}

// Drain returns queued events, a drop marker if partials were skipped, and the terminal error if any.
func (b *Subscriber) Drain() ([]Event, error, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.queue
	b.queue = nil
	if b.dropped > 0 {
		out = append(out, Event{Type: "dropped", Detail: fmt.Sprintf("%d partial events were skipped; the next revision supersedes them", b.dropped)})
		b.dropped = 0
	}
	return out, b.err, b.done
}

func (b *Subscriber) Wake() <-chan struct{} { return b.wake }
func (b *Subscriber) Len() int              { b.mu.Lock(); defer b.mu.Unlock(); return len(b.queue) }

// Finals returns the final events of a list in segment order, for assertions and clients.
func Finals(events []Event, op Operation) []Event {
	var out []Event
	for _, e := range events {
		if e.Type == "final" && e.Operation == op {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

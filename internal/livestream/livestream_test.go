package livestream

import (
	"fmt"
	"testing"
	"time"
)

// scripted is a deterministic adapter: every chunk with Seq%3==2 finalizes the segment that the
// previous chunks built up (revisions as partials), and optionally emits a translation of the final.
type scripted struct {
	caps      Capabilities
	failTrans bool
}

func (a *scripted) Capabilities() Capabilities { return a.caps }
func (a *scripted) Process(c Chunk) []Hypothesis {
	seg := fmt.Sprintf("ch%d-seg%d", c.Channel, c.Seq/3)
	text := fmt.Sprintf("hola %d", c.Seq/3)
	final := c.Seq%3 == 2
	out := []Hypothesis{{Operation: Transcription, Segment: seg, Language: "es", Text: text, Final: final}}
	if final {
		h := Hypothesis{Operation: Translation, Segment: "tr-" + seg, Source: seg, Language: "en", Text: fmt.Sprintf("hello %d", c.Seq/3), Final: true}
		if a.failTrans {
			h.Err = "translation backend unavailable"
		}
		out = append(out, h)
	}
	return out
}

func caps() Capabilities {
	return Capabilities{Encodings: []string{"pcm_s16le"}, MaxChannels: 2, SourceLanguages: []string{"es", "en"}, AutoDetect: false,
		TargetLanguages: map[string][]string{"es": {"en"}}, Simultaneous: true, Resumable: true}
}

func hs(ops ...Operation) Handshake {
	return Handshake{Version: 1, Format: Format{"pcm_s16le", 16000, 2}, Language: "es", Operations: ops, TargetLanguages: []string{"en"}}
}

func TestUnsupportedRequestsFailBeforeAnyAudio(t *testing.T) {
	c := caps()
	for name, mut := range map[string]func(*Handshake){
		"version":      func(h *Handshake) { h.Version = 2 },
		"encoding":     func(h *Handshake) { h.Format.Encoding = "opus" },
		"channels":     func(h *Handshake) { h.Format.Channels = 6 },
		"language":     func(h *Handshake) { h.Language = "fr" },
		"auto detect":  func(h *Handshake) { h.Language = "auto" },
		"pair":         func(h *Handshake) { h.TargetLanguages = []string{"de"} },
		"no operation": func(h *Handshake) { h.Operations = nil },
	} {
		h := hs(Transcription, Translation)
		mut(&h)
		if _, p := NewSession(h, &scripted{caps: c}, 0); p == nil {
			t.Errorf("%s accepted", name)
		}
	}
	nc := c
	nc.Simultaneous = false
	if _, p := NewSession(hs(Transcription, Translation), &scripted{caps: nc}, 0); p == nil || p.Field != "operations" {
		t.Fatalf("simultaneous output must be refused explicitly: %v", p)
	}
	if _, p := NewSession(hs(Transcription), &scripted{caps: nc}, 0); p != nil {
		t.Fatal(p)
	}
}

func TestGapsDuplicatesAndReconnectNeverDuplicateFinals(t *testing.T) {
	s, _ := NewSession(hs(Transcription, Translation), &scripted{caps: caps()}, 0)
	// channel 0: chunks 0,1,2 then a retransmission of 1 and 2 (reconnect), then a gap (4 lost).
	for _, q := range []int64{0, 1, 2, 1, 2, 3, 5} {
		s.Feed(Chunk{Channel: 0, Seq: q, Millis: 20})
	}
	// channel 1 interleaved.
	for q := int64(0); q < 3; q++ {
		s.Feed(Chunk{Channel: 1, Seq: q, Millis: 20})
	}
	ev, err := s.Resume(0)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	var dups, gaps int
	for _, e := range ev {
		switch e.Type {
		case "final":
			seen[string(e.Operation)+e.Segment]++
		case "duplicate_ignored":
			dups++
		case "gap":
			gaps++
			if e.From != 4 || e.To != 4 {
				t.Fatalf("gap range %d-%d", e.From, e.To)
			}
		}
	}
	for k, n := range seen {
		if n != 1 {
			t.Errorf("%s finalized %d times", k, n)
		}
	}
	if dups != 2 || gaps != 1 {
		t.Fatalf("dups=%d gaps=%d", dups, gaps)
	}
	if len(Finals(ev, Transcription)) != 3 { // ch0 seg0, ch1 seg0, ch0 seg1 (chunk 5 is Seq/3=1, final)
		t.Fatalf("finals=%d", len(Finals(ev, Transcription)))
	}
	// Strictly monotonic sequence numbers, and every translation points at an existing source segment.
	last := int64(0)
	sources := map[string]bool{}
	for _, e := range ev {
		if e.Seq != last+1 {
			t.Fatalf("non-monotonic seq %d after %d", e.Seq, last)
		}
		last = e.Seq
		if e.Type == "final" && e.Operation == Transcription {
			sources[e.Segment] = true
		}
		if e.Operation == Translation && !sources[e.Source] {
			t.Fatalf("translation %s links to unknown source %q", e.Segment, e.Source)
		}
	}
	// Revisions increase for partials of one segment.
	var revs []int
	for _, e := range ev {
		if e.Segment == "ch0-seg0" && e.Operation == Transcription {
			revs = append(revs, e.Revision)
		}
	}
	if fmt.Sprint(revs) != "[1 2 3]" {
		t.Fatalf("revisions %v", revs)
	}
	// Reconnect: a client that saw up to seq 4 resumes and gets exactly the rest, once.
	rest, _ := s.Resume(4)
	if int64(len(rest)) != last-4 {
		t.Fatalf("resume returned %d, want %d", len(rest), last-4)
	}
	u := s.Usage()
	if u.AudioMillis[Transcription] != u.AudioMillis[Translation] || u.AudioMillis[Transcription] == 0 {
		t.Fatalf("usage by operation: %v", u.AudioMillis)
	}
}

func TestTranslationFailureNeverReplacesOriginalCaptions(t *testing.T) {
	s, _ := NewSession(hs(Transcription, Translation), &scripted{caps: caps(), failTrans: true}, 0)
	for q := int64(0); q < 3; q++ {
		s.Feed(Chunk{Channel: 0, Seq: q, Millis: 20})
	}
	ev, _ := s.Resume(0)
	if len(Finals(ev, Transcription)) != 1 || Finals(ev, Transcription)[0].Text != "hola 0" {
		t.Fatalf("original caption lost or changed: %+v", ev)
	}
	found := false
	for _, e := range ev {
		found = found || e.Type == "translation_error"
		if e.Operation == Translation && e.Type == "final" {
			t.Fatal("a failed translation produced a final")
		}
	}
	if !found {
		t.Fatal("translation failure not reported")
	}
}

func TestSlowConsumerIsBoundedAndFinalsAreNeverSilentlyLost(t *testing.T) {
	s, _ := NewSession(hs(Transcription), &scripted{caps: caps()}, 50)
	slow := s.Subscribe(4)
	for q := int64(0); q < 2000; q++ { // the consumer never drains
		s.Feed(Chunk{Channel: 0, Seq: q, Millis: 20})
		if slow.Len() > 4 {
			t.Fatalf("queue grew to %d", slow.Len())
		}
	}
	evs, err, done := slow.Drain()
	if !done || err != ErrSlowConsumer {
		t.Fatalf("slow consumer must be disconnected explicitly: done=%v err=%v (%d events)", done, err, len(evs))
	}
	// It reconnects: resume past the retained window reports that loss explicitly instead of hiding it.
	if _, err := s.Resume(0); err != ErrResumeExpired {
		t.Fatalf("expected ErrResumeExpired, got %v", err)
	}
	// A consumer that drains keeps up and sees drop markers only for partials.
	s2, _ := NewSession(hs(Transcription), &scripted{caps: caps()}, 0)
	fast := s2.Subscribe(64)
	var finals int
	for q := int64(0); q < 300; q++ {
		s2.Feed(Chunk{Channel: 0, Seq: q, Millis: 20})
		evs, err, _ := fast.Drain()
		if err != nil {
			t.Fatal(err)
		}
		finals += len(Finals(evs, Transcription))
	}
	if finals != 100 {
		t.Fatalf("finals=%d", finals)
	}
}

// TestLatencyOfFixture reports time to first partial and first final for the synthetic fixture. The
// adapter is in-process, so this measures the protocol layer only (published in docs/LIVE_TRANSCRIPTION.md).
func TestLatencyOfFixture(t *testing.T) {
	s, _ := NewSession(hs(Transcription), &scripted{caps: caps()}, 0)
	sub := s.Subscribe(16)
	start := time.Now()
	var firstPartial, firstFinal time.Duration
	for q := int64(0); q < 3; q++ {
		s.Feed(Chunk{Channel: 0, Seq: q, Millis: 20})
		evs, _, _ := sub.Drain()
		for _, e := range evs {
			if e.Type == "partial" && firstPartial == 0 {
				firstPartial = time.Since(start)
			}
			if e.Type == "final" && firstFinal == 0 {
				firstFinal = time.Since(start)
			}
		}
	}
	if firstPartial == 0 || firstFinal == 0 || firstFinal < firstPartial {
		t.Fatalf("partial=%v final=%v", firstPartial, firstFinal)
	}
	t.Logf("protocol-layer latency: first partial %v, first final %v", firstPartial, firstFinal)
}

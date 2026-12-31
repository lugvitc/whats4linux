package model

import "testing"

func TestAuxSame(t *testing.T) {
	q, md, p, c, lp, r := &Quote{MessageID: "q"}, &Media{Mime: "image/png"}, &Poll{Question: "?"},
		&ContactCard{DisplayName: "A"}, &LinkPreview{URL: "u"}, &ReactionSet{Items: []Reaction{{SenderID: "s", Emoji: "👍"}}}
	ev := &CalendarEvent{Title: "Dinner"}
	full := Message{ID: "1", Quote: q, Media: md, Poll: p, Event: ev, Contact: c, LinkPreview: lp, Reactions: r}

	if !(Message{}).AuxSame(Message{ID: "other", Text: "differs"}) {
		t.Fatal("nil/nil aux must be same")
	}
	if !full.AuxSame(Message{Quote: q, Media: md, Poll: p, Event: ev, Contact: c, LinkPreview: lp, Reactions: r}) {
		t.Fatal("same pointers must be same")
	}
	// Equal-but-distinct values are not the same (identity, not equality).
	copies := []func(m *Message){
		func(m *Message) { v := *q; m.Quote = &v },
		func(m *Message) { v := *md; m.Media = &v },
		func(m *Message) { v := *ev; m.Event = &v },
		func(m *Message) { v := *p; m.Poll = &v },
		func(m *Message) { v := *c; m.Contact = &v },
		func(m *Message) { v := *lp; m.LinkPreview = &v },
		func(m *Message) { v := *r; m.Reactions = &v },
	}
	for i, f := range copies {
		o := full
		f(&o)
		if full.AuxSame(o) || o.AuxSame(full) {
			t.Errorf("field %d: distinct pointer reported same", i)
		}
	}
	// One side nil.
	nils := []func(m *Message){
		func(m *Message) { m.Quote = nil },
		func(m *Message) { m.Media = nil },
		func(m *Message) { m.Poll = nil },
		func(m *Message) { m.Event = nil },
		func(m *Message) { m.Contact = nil },
		func(m *Message) { m.LinkPreview = nil },
		func(m *Message) { m.Reactions = nil },
	}
	for i, f := range nils {
		o := full
		f(&o)
		if full.AuxSame(o) {
			t.Errorf("field %d: nil vs set reported same", i)
		}
	}
}

func TestErrorsDistinct(t *testing.T) {
	errs := []error{ErrUnsupported, ErrNotAllowed, ErrExpired, ErrNotFound, ErrInvalid, ErrClosed, ErrSessionEnded}
	seen := map[string]bool{}
	for _, e := range errs {
		if e == nil || seen[e.Error()] {
			t.Fatalf("error %v nil or duplicate", e)
		}
		seen[e.Error()] = true
	}
}

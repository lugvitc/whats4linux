package view

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func auxMsg() model.Message {
	m := msg("1", "a@s.whatsapp.net", false, time.Unix(10, 0))
	m.SenderName, m.Status, m.Kind, m.ReplyToID = "Ann", model.StatusDelivered, model.KindImage, "q"
	m.Quote = &model.Quote{MessageID: "q", Text: "quoted"}
	m.Media = &model.Media{Mime: "image/jpeg", State: model.MediaReady, LocalPath: "/x.jpg"}
	m.Poll = &model.Poll{Question: "?"}
	m.Contact = &model.ContactCard{DisplayName: "C"}
	m.LinkPreview = &model.LinkPreview{URL: "https://x"}
	m.Reactions = &model.ReactionSet{Items: []model.Reaction{{SenderID: "b", Emoji: "👍"}}}
	return m
}

// An edit (EventMessageUpdate) carries no aux data: the merge keeps old's.
func TestMergeUpdateKeepsAux(t *testing.T) {
	old := auxMsg()
	edit := msg("1", "a@s.whatsapp.net", false, old.At)
	edit.Text, edit.Edited, edit.Kind = "edited caption", true, model.KindImage
	got := mergeUpdate(old, edit)
	// An edit drops the old text's link preview; everything else is kept.
	if got.LinkPreview != nil {
		t.Fatalf("edit kept the old link preview: %+v", got.LinkPreview)
	}
	got.LinkPreview = old.LinkPreview
	if !got.AuxSame(old) {
		t.Fatalf("aux lost: %+v", got)
	}
	if got.Text != "edited caption" || !got.Edited || got.SenderName != "Ann" || got.Status != model.StatusDelivered {
		t.Fatalf("merge fields: %+v", got)
	}
	// Through the public paths too.
	// A non-edit update (e.g. a re-fetch without aux, a status change) keeps all.
	upd := edit
	upd.Edited = false
	cur := []model.Message{old}
	if out, ok := ReplaceMessage(cur, upd); !ok || !out[0].AuxSame(old) {
		t.Fatal("ReplaceMessage lost aux")
	}
	if out := AppendNew(cur, upd); len(out) != 1 || !out[0].AuxSame(old) {
		t.Fatal("AppendNew lost aux")
	}
	if out := MergeMessages(cur, []model.Message{upd}); len(out) != 1 || !out[0].AuxSame(old) {
		t.Fatal("MergeMessages lost aux")
	}
	// A revoke keeps the pointers (parts check Deleted).
	rev := upd
	rev.Deleted, rev.Kind, rev.Text = true, model.KindDeleted, ""
	if got := mergeUpdate(old, rev); !got.AuxSame(old) || !got.Deleted {
		t.Fatal("revoke merge")
	}
	// Old's values are untouched.
	if old.Reactions.Items[0].Emoji != "👍" || old.Quote.Text != "quoted" {
		t.Fatal("old aux mutated")
	}
}

// Non-nil aux pointers in the update replace old's, field by field.
func TestMergeUpdateReplacesAux(t *testing.T) {
	old := auxMsg()
	upd := old
	upd.Quote, upd.Media, upd.Poll = nil, nil, nil
	upd.Contact = &model.ContactCard{DisplayName: "new"}
	upd.LinkPreview = &model.LinkPreview{URL: "https://new"}
	upd.Reactions = &model.ReactionSet{} // reactions all removed: empty, not nil
	got := mergeUpdate(old, upd)
	if got.Quote != old.Quote || got.Media != old.Media || got.Poll != old.Poll {
		t.Fatal("nil fields must keep old pointers")
	}
	if got.Contact != upd.Contact || got.LinkPreview != upd.LinkPreview || got.Reactions != upd.Reactions {
		t.Fatal("set fields must replace")
	}
	if len(got.Reactions.Items) != 0 {
		t.Fatal("empty reaction set must win over old")
	}
	// No aux on either side stays nil.
	plain := msg("2", "a", false, time.Unix(1, 0))
	if got := mergeUpdate(plain, plain); !got.AuxSame(model.Message{}) {
		t.Fatal("nil aux invented")
	}
}

// M7: an edit carrying a new preview uses it; one without drops the old.
func TestMergeUpdateEditLinkPreview(t *testing.T) {
	old := auxMsg()
	old.Kind = model.KindText
	edit := old
	edit.Quote, edit.Media, edit.Poll, edit.Contact, edit.Reactions = nil, nil, nil, nil, nil
	edit.Text, edit.Edited = "see https://new", true
	edit.LinkPreview = &model.LinkPreview{URL: "https://new"}
	got := mergeUpdate(old, edit)
	if got.LinkPreview != edit.LinkPreview || got.Quote != old.Quote || got.Reactions != old.Reactions {
		t.Fatalf("edit with preview: %+v", got)
	}
	edit.LinkPreview = nil
	if got := mergeUpdate(old, edit); got.LinkPreview != nil {
		t.Fatal("edit without preview kept the old one")
	}
	// Already-edited old merged with an enriched re-fetch keeps the fetch's.
	old.Edited = true
	edit.LinkPreview = &model.LinkPreview{URL: "https://refetch"}
	if got := mergeUpdate(old, edit); got.LinkPreview.URL != "https://refetch" {
		t.Fatal("re-fetch preview")
	}
}

func TestCaptionRichWithNames(t *testing.T) {
	const ravi = "919800000001@s.whatsapp.net"
	names := func(jid string) (string, bool) {
		if jid == ravi {
			return "Ravi", true
		}
		return "", false
	}
	text, ents := textfmt.Parse("*hi* @919800000001 there", []string{ravi})
	m := model.Message{Kind: model.KindImage, Text: text, Entities: ents, FileName: "x.jpg"}

	got, spans := CaptionRichWithNames(m, names)
	if got != "hi @Ravi there" {
		t.Fatalf("caption = %q", got)
	}
	var bold, mention bool
	for _, sp := range spans {
		switch got[sp.Start:sp.End] {
		case "hi":
			bold = sp.Bold
		case "@Ravi":
			mention = true
		}
	}
	if !bold || !mention {
		t.Fatalf("spans %+v", spans)
	}
	// Equal to BubbleRichWithNames minus the placeholder line.
	full, fullSpans, ph := BubbleRichWithNames(m, names)
	if full[ph+1:] != got || len(fullSpans) != len(spans) || fullSpans[0].Start-ph-1 != spans[0].Start {
		t.Fatalf("not the bubble body: %q vs %q", full, got)
	}
	// nil NameFunc keeps the text as sent.
	if got, _ := CaptionRichWithNames(m, nil); got != "hi @919800000001 there" {
		t.Fatalf("nil names = %q", got)
	}
	// Unknown name falls back to the number.
	if got, _ := CaptionRichWithNames(m, func(string) (string, bool) { return "", false }); got != "hi @919800000001 there" {
		t.Fatalf("unknown name = %q", got)
	}
	// Media without caption.
	m.Text, m.Entities = "", nil
	if got, spans := CaptionRichWithNames(m, names); got != "" || spans != nil {
		t.Fatalf("no caption = %q %+v", got, spans)
	}
	// Deleted: no caption (the bubble shows the deleted placeholder instead).
	m.Text, m.Entities, m.Deleted = text, ents, true
	if got, spans := CaptionRichWithNames(m, names); got != "" || spans != nil {
		t.Fatalf("deleted = %q %+v", got, spans)
	}
	m.Deleted, m.Kind = false, model.KindDeleted
	if got, _ := CaptionRichWithNames(m, names); got != "" {
		t.Fatalf("KindDeleted = %q", got)
	}
	// Text messages: the whole body.
	m.Kind = model.KindText
	if got, _ := CaptionRichWithNames(m, names); got != "hi @Ravi there" {
		t.Fatalf("text = %q", got)
	}
}

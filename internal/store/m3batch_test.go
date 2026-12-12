package store

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func TestUniqueIDs(t *testing.T) {
	got := uniqueIDs([]string{"b", "", "a", "b", "a", "c"})
	if !reflect.DeepEqual(got, []string{"b", "a", "c"}) {
		t.Fatalf("uniqueIDs = %v", got)
	}
	if got := uniqueIDs(nil); len(got) != 0 {
		t.Fatalf("uniqueIDs(nil) = %v", got)
	}
}

func TestMessagesByID(t *testing.T) {
	s := newTestStore(t)
	ids := make([]string, 0, 1200)
	for i := range 1200 { // more than two bind chunks
		id := fmt.Sprintf("m%04d", i)
		ids = append(ids, id)
		m := msg("c", id, int64(i), "hi *you*")
		m.Text, m.Entities = "hi you", []model.Entity{{Type: textfmt.Bold, Offset: 3, Length: 3}}
		mustSave(t, s, m)
	}
	mustSave(t, s, msg("other", "x", 1, "elsewhere"))
	reply := msg("c", "r", 5000, "answer")
	reply.ReplyToID, reply.ReplyToSender = "gone", "q@s.whatsapp.net"
	reply.ReplyToKind, reply.ReplyToText = model.KindImage, "caption"
	mustSave(t, s, reply)
	if err := s.MarkDeleted("c", "m0007"); err != nil {
		t.Fatal(err)
	}

	want := append([]string{"r", "missing", "x", "", "m0001"}, ids...) // dup m0001, foreign x
	got, err := s.MessagesByID("c", want)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1201 {
		t.Fatalf("found %d messages", len(got))
	}
	if m := got["m1199"]; m.Text != "hi you" || len(m.Entities) != 1 || m.Entities[0].Type != textfmt.Bold {
		t.Fatalf("entities of last chunk: %+v", m)
	}
	if m := got["m0000"]; len(m.Entities) != 1 {
		t.Fatalf("entities of first chunk: %+v", m)
	}
	if m := got["m0007"]; m.Kind != model.KindDeleted || m.Text != "" || len(m.Entities) != 0 {
		t.Fatalf("revoked = %+v", m)
	}
	if r := got["r"]; r.ReplyToKind != model.KindImage || r.ReplyToText != "caption" || r.ReplyToSender != "q@s.whatsapp.net" {
		t.Fatalf("reply context = %+v", r)
	}
	if _, ok := got["x"]; ok {
		t.Fatal("message of another chat returned")
	}
	for _, c := range []struct {
		chat string
		ids  []string
	}{{"c", nil}, {"", ids}, {"c", []string{""}}} {
		if got, err := s.MessagesByID(c.chat, c.ids); err != nil || len(got) != 0 {
			t.Fatalf("MessagesByID(%q, %d ids) = %v, %v", c.chat, len(c.ids), got, err)
		}
	}
}

func TestMessagesByIDErrors(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "1", 1, "x"))
	mustExec(t, s, `DROP TABLE message_entities`)
	if _, err := s.MessagesByID("c", []string{"1"}); err == nil {
		t.Fatal("entity read must fail")
	}
	mustExec(t, s, `DROP TABLE messages`)
	if _, err := s.MessagesByID("c", []string{"1"}); err == nil {
		t.Fatal("message read must fail")
	}
}

func TestMessagesByIDScanError(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "1", 1, "x"))
	mustExec(t, s, `UPDATE messages SET ts = 'not a time' WHERE id = '1'`)
	if _, err := s.MessagesByID("c", []string{"1"}); err == nil {
		t.Fatal("bad row must fail")
	}
}

func TestReplyContextRoundTrip(t *testing.T) {
	s := newTestStore(t)
	long := strings.Repeat("é", 2048) // 4 KiB of two-byte runes
	m := msg("c", "r", 1, "reply")
	m.ReplyToID, m.ReplyToKind, m.ReplyToText = "q", model.KindText, "x"+long
	mustSave(t, s, m)
	got, err := s.MessagesByID("c", []string{"r"})
	if err != nil {
		t.Fatal(err)
	}
	r := got["r"]
	if len(r.ReplyToText) > model.MaxReplyText || !utf8.ValidString(r.ReplyToText) || !strings.HasPrefix(r.ReplyToText, "xé") {
		t.Fatalf("cut reply text: %d bytes valid=%v", len(r.ReplyToText), utf8.ValidString(r.ReplyToText))
	}
	if len(r.ReplyToText) != model.MaxReplyText-1 { // "x" + 511 runes; the 512th would split
		t.Fatalf("cut at %d bytes", len(r.ReplyToText))
	}
}

func TestLinkPreviewsFor(t *testing.T) {
	s := newTestStore(t)
	ids := make([]string, 0, 1200)
	for i := range 1200 {
		id := fmt.Sprintf("m%04d", i)
		ids = append(ids, id)
		mustSave(t, s, msg("c", id, int64(i), "https://x"))
		if i%3 == 0 {
			lp := LinkPreview{URL: "https://x/" + id, Title: "T", Description: "D"}
			if i%2 == 0 {
				lp.Thumbnail = []byte{1, 2, 3}
			} else {
				lp.DirectPath, lp.MediaKey = "/p", []byte{9}
			}
			if err := s.SaveLinkPreview("c", id, lp); err != nil {
				t.Fatal(err)
			}
		}
	}
	got, err := s.LinkPreviewsFor("c", append(ids, "m0000", "", "nope"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 400 {
		t.Fatalf("previews = %d", len(got))
	}
	if lp := got["m0000"]; lp.URL != "https://x/m0000" || lp.Title != "T" || lp.Description != "D" ||
		!reflect.DeepEqual(lp.Thumbnail, []byte{1, 2, 3}) || lp.DirectPath != "" {
		t.Fatalf("embedded = %+v", lp)
	}
	if lp := got["m1197"]; lp.Thumbnail != nil || lp.DirectPath != "/p" || !reflect.DeepEqual(lp.MediaKey, []byte{9}) {
		t.Fatalf("reference = %+v", lp)
	}
	if _, ok := got["m0001"]; ok {
		t.Fatal("m0001 has no preview")
	}
	if got, err := s.LinkPreviewsFor("", ids); err != nil || len(got) != 0 {
		t.Fatalf("empty chat = %v, %v", got, err)
	}
	mustExec(t, s, `DROP TABLE link_previews`)
	if _, err := s.LinkPreviewsFor("c", ids); err == nil {
		t.Fatal("LinkPreviewsFor must fail")
	}
}

func TestThumbnailsFor(t *testing.T) {
	s := newTestStore(t)
	for i, id := range []string{"img", "none", "marker", "doc"} {
		mustSave(t, s, msg("c", id, int64(i), ""))
	}
	for id, thumb := range map[string][]byte{"img": {0xff, 0xd8}, "marker": {0}, "doc": nil} {
		if err := s.SaveMedia("c", id, Media{Type: 1, Thumbnail: thumb}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ThumbnailsFor("c", []string{"img", "none", "marker", "doc", "img", "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !reflect.DeepEqual(got["img"], []byte{0xff, 0xd8}) || !reflect.DeepEqual(got["marker"], []byte{0}) {
		t.Fatalf("thumbnails = %v", got)
	}
	if got, err := s.ThumbnailsFor("c", nil); err != nil || len(got) != 0 {
		t.Fatalf("no ids = %v, %v", got, err)
	}
	mustExec(t, s, `DROP TABLE message_media`)
	if _, err := s.ThumbnailsFor("c", []string{"img"}); err == nil {
		t.Fatal("ThumbnailsFor must fail")
	}
}

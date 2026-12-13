package view

import (
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func TestPreviewDocumentFileName(t *testing.T) {
	long := strings.Repeat("ø", 300) + ".pdf" // 604 bytes
	cases := []struct {
		name string
		c    model.Chat
		want string
	}{
		{"name only", model.Chat{LastKind: model.KindDocument, LastFileName: "report.pdf"}, "📄 report.pdf"},
		{"name and caption", model.Chat{LastKind: model.KindDocument, LastFileName: "report.pdf", LastMessage: "Q3 numbers"},
			"📄 report.pdf · Q3 numbers"},
		{"caption without name", model.Chat{LastKind: model.KindDocument, LastMessage: "see"}, "📄 Document: see"},
		{"no name no caption", model.Chat{LastKind: model.KindDocument}, "📄 Document"},
		{"blank name", model.Chat{LastKind: model.KindDocument, LastFileName: " \t "}, "📄 Document"},
		{"newline in name", model.Chat{LastKind: model.KindDocument, LastFileName: "a\nb\r\nc.txt"}, "📄 a b c.txt"},
		{"control chars", model.Chat{LastKind: model.KindDocument, LastFileName: "a\x00b\x7f.txt"}, "📄 a b .txt"},
		{"bidi spoof stripped", model.Chat{LastKind: model.KindDocument, LastFileName: "invoice‮fdp.exe"}, "📄 invoicefdp.exe"},
		{"rtl isolated", model.Chat{LastKind: model.KindDocument, LastFileName: "تقرير.pdf", LastMessage: "ok"},
			"📄 ⁨تقرير.pdf⁩ · ok"},
		{"emoji name", model.Chat{LastKind: model.KindDocument, LastFileName: "🎉 party.ics"}, "📄 🎉 party.ics"},
		{"invalid utf8", model.Chat{LastKind: model.KindDocument, LastFileName: "a\xffb.txt"}, "📄 a�b.txt"},
		{"group sender", model.Chat{Kind: model.ChatGroup, LastSender: "Ann", LastKind: model.KindDocument, LastFileName: "x.zip"},
			"Ann: 📄 x.zip"},
		{"name ignored for other kinds", model.Chat{LastKind: model.KindImage, LastFileName: "x.jpg"}, "📷 Photo"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := PreviewText(c.c); got != c.want {
				t.Fatalf("got %q want %q", got, c.want)
			}
		})
	}
	// A very long name is cut on a rune boundary with an ellipsis.
	got := PreviewText(model.Chat{LastKind: model.KindDocument, LastFileName: long})
	if !strings.HasPrefix(got, "📄 ø") || !strings.HasSuffix(got, "…") || len(got) > len("📄 ")+maxPreviewFileName+len("…") {
		t.Fatalf("long name: %d bytes %q", len(got), got)
	}
	if !strings.HasPrefix(strings.TrimSuffix(got, "…"), "📄 "+strings.Repeat("ø", maxPreviewFileName/2)) {
		t.Fatal("long name not cut at a rune boundary")
	}
}

func TestPreviewGIF(t *testing.T) {
	cases := []struct {
		name string
		c    model.Chat
		want string
	}{
		{"gif", model.Chat{LastKind: model.KindVideo, LastGIF: true}, "🎞 GIF"},
		{"gif caption", model.Chat{LastKind: model.KindVideo, LastGIF: true, LastMessage: "lol"}, "🎞 GIF: lol"},
		{"video", model.Chat{LastKind: model.KindVideo}, "🎥 Video"},
		{"video caption", model.Chat{LastKind: model.KindVideo, LastMessage: "clip"}, "🎥 Video: clip"},
		{"gif flag on image ignored", model.Chat{LastKind: model.KindImage, LastGIF: true}, "📷 Photo"},
		{"gif flag on deleted ignored", model.Chat{LastKind: model.KindDeleted, LastGIF: true}, "🚫 This message was deleted"},
	}
	for _, c := range cases {
		if got := PreviewText(c.c); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestPreviewCaptionSeparators(t *testing.T) {
	cases := []struct {
		name string
		c    model.Chat
		want string
	}{
		{"photo caption", model.Chat{LastKind: model.KindImage, LastMessage: "sunset"}, "📷 Photo: sunset"},
		{"blank caption", model.Chat{LastKind: model.KindImage, LastMessage: "  \n\t "}, "📷 Photo"},
		{"caption trimmed and joined", model.Chat{LastKind: model.KindImage, LastMessage: "  a \n\n  b\t\tc  "}, "📷 Photo: a b c"},
		{"text whitespace joined", model.Chat{LastMessage: "x  \r\n\r\n y"}, "x y"},
		{"emoji caption", model.Chat{LastKind: model.KindVideo, LastMessage: "🎂🎉"}, "🎥 Video: 🎂🎉"},
		{"rtl caption", model.Chat{LastKind: model.KindImage, LastMessage: "مرحبا"}, "📷 Photo: مرحبا"},
		{"audio", model.Chat{LastKind: model.KindAudio}, "🎵 Audio"},
		{"sticker", model.Chat{LastKind: model.KindSticker}, "Sticker"},
		{"poll question", model.Chat{LastKind: model.KindPoll, LastMessage: "Lunch?"}, "📊 Lunch?"},
		{"poll multiline question", model.Chat{LastKind: model.KindPoll, LastMessage: "Where\nto?"}, "📊 Where to?"},
		{"poll without question", model.Chat{LastKind: model.KindPoll}, "📊 Poll"},
		{"group poll", model.Chat{Kind: model.ChatGroup, LastSender: "Bo", LastKind: model.KindPoll, LastMessage: "Q"}, "Bo: 📊 Q"},
	}
	for _, c := range cases {
		if got := PreviewText(c.c); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
	// Styles follow the text through trimming and the label prefix.
	c := model.Chat{LastKind: model.KindDocument, LastFileName: "f.pdf", LastMessage: "  *hi*  there",
		LastEntities: []model.Entity{ent(textfmt.Bold, 2, 4)}}
	text, spans := PreviewRich(c)
	if text != "📄 f.pdf · *hi* there" {
		t.Fatalf("text %q", text)
	}
	start := len("📄 f.pdf · ")
	spansEqual(t, spans, []AttrSpan{{Start: start, End: start + 4, Bold: true}})
	// A span over trimmed whitespace only vanishes.
	_, spans = PreviewRich(model.Chat{LastKind: model.KindImage, LastMessage: "   ", LastEntities: []model.Entity{ent(textfmt.Bold, 0, 3)}})
	if len(spans) != 0 {
		t.Fatalf("blank caption spans %+v", spans)
	}
}

func TestCollapseSpaces(t *testing.T) {
	for in, want := range map[string]string{
		"":         "",
		"   ":      "",
		"a":        "a",
		" a ":      "a",
		"a  b":     "a b",
		"a\t\tb":   "a b",
		"a \v\f b": "a b",
		"ä  ö":     "ä ö",
		"a  b":     "a  b", // not ASCII space: kept
	} {
		if got, _ := collapseSpaces(in, nil); got != want {
			t.Errorf("collapseSpaces(%q) = %q, want %q", in, got, want)
		}
	}
	got, spans := collapseSpaces("  ab  cd ", []AttrSpan{{Start: 2, End: 8, Italic: true}})
	if got != "ab cd" {
		t.Fatalf("%q", got)
	}
	spansEqual(t, spans, []AttrSpan{{Start: 0, End: 5, Italic: true}})
}

func TestApplyNewMessageKeepsFileName(t *testing.T) {
	now := time.Unix(100, 0)
	doc := model.Message{ID: "1", ChatID: "c@s.whatsapp.net", Kind: model.KindDocument, FileName: "a.pdf", Text: "cap", At: now}
	out := ApplyNewMessage(nil, doc, "", "C")
	if out[0].LastFileName != "a.pdf" || out[0].LastGIF || PreviewText(out[0]) != "📄 a.pdf · cap" {
		t.Fatalf("doc: %+v %q", out[0], PreviewText(out[0]))
	}
	// The name may only be on the media.
	doc2 := doc
	doc2.ID, doc2.FileName, doc2.Media = "1b", "", &model.Media{FileName: "m.pdf"}
	if out := ApplyNewMessage(nil, doc2, "", "C"); out[0].LastFileName != "m.pdf" {
		t.Fatalf("media name: %+v", out[0])
	}
	gif := model.Message{ID: "2", ChatID: doc.ChatID, Kind: model.KindVideo, Media: &model.Media{GIF: true}, At: now.Add(time.Second)}
	out = ApplyNewMessage(out, gif, "", "C")
	if out[0].LastFileName != "" || !out[0].LastGIF || PreviewText(out[0]) != "🎞 GIF" {
		t.Fatalf("gif: %+v", out[0])
	}
	txt := model.Message{ID: "3", ChatID: doc.ChatID, Kind: model.KindText, Text: "hi", Media: &model.Media{GIF: true, FileName: "x"}, At: now.Add(2 * time.Second)}
	out = ApplyNewMessage(out, txt, "", "C")
	if out[0].LastFileName != "" || out[0].LastGIF {
		t.Fatalf("text kept media fields: %+v", out[0])
	}
	del := doc
	del.ID, del.Deleted = "4", true
	del.At = now.Add(3 * time.Second)
	out = ApplyNewMessage(out, del, "", "C")
	if out[0].LastFileName != "" || out[0].LastKind != model.KindDeleted {
		t.Fatalf("deleted kept the name: %+v", out[0])
	}
}

func TestSameChatMediaFields(t *testing.T) {
	a := model.Chat{ID: "x", LastFileName: "a"}
	if b := a; !SameChat(a, b) {
		t.Fatal("equal chats differ")
	}
	if b := a; func() bool { b.LastFileName = "b"; return SameChat(a, b) }() {
		t.Fatal("file name ignored")
	}
	if b := a; func() bool { b.LastGIF = true; return SameChat(a, b) }() {
		t.Fatal("gif ignored")
	}
}

func TestApplyNewMessageVideoNote(t *testing.T) {
	now := time.Unix(100, 0)
	note := model.Message{ID: "1", ChatID: "c@s.whatsapp.net", Kind: model.KindVideo, Media: &model.Media{VideoNote: true}, At: now}
	plain := model.Message{ID: "2", ChatID: note.ChatID, Kind: model.KindVideo, Media: &model.Media{}, At: now.Add(time.Second)}
	// video note, then a plain video: the flag is cleared
	out := ApplyNewMessage(nil, note, "", "C")
	if !out[0].LastVideoNote || out[0].LastGIF {
		t.Fatalf("note: %+v", out[0])
	}
	out = ApplyNewMessage(out, plain, "", "C")
	if out[0].LastVideoNote {
		t.Fatalf("plain after note kept the flag: %+v", out[0])
	}
	// plain video, then a video note: the flag is set
	note2 := note
	note2.ID, note2.At = "3", now.Add(2*time.Second)
	out = ApplyNewMessage(ApplyNewMessage(nil, plain, "", "C"), note2, "", "C")
	if !out[0].LastVideoNote {
		t.Fatalf("note after plain: %+v", out[0])
	}
	// a video without media, a text with a video-note media and a revoked
	// video note are not video notes
	for _, m := range []model.Message{
		{ID: "4", ChatID: note.ChatID, Kind: model.KindVideo, At: now.Add(3 * time.Second)},
		{ID: "5", ChatID: note.ChatID, Kind: model.KindText, Text: "x", Media: &model.Media{VideoNote: true}, At: now.Add(4 * time.Second)},
		{ID: "6", ChatID: note.ChatID, Kind: model.KindVideo, Deleted: true, Media: &model.Media{VideoNote: true}, At: now.Add(5 * time.Second)},
	} {
		out = ApplyNewMessage(ApplyNewMessage(nil, note, "", "C"), m, "", "C")
		if out[0].LastVideoNote {
			t.Fatalf("%s: %+v", m.ID, out[0])
		}
	}
}

func TestChatMediaFieldsVideoNote(t *testing.T) {
	if _, gif, vn := ChatMediaFields(model.Message{Kind: model.KindVideo, Media: &model.Media{VideoNote: true}}); gif || !vn {
		t.Fatalf("note: gif=%v vn=%v", gif, vn)
	}
	if _, gif, vn := ChatMediaFields(model.Message{Kind: model.KindVideo, Media: &model.Media{GIF: true}}); !gif || vn {
		t.Fatalf("gif: gif=%v vn=%v", gif, vn)
	}
}

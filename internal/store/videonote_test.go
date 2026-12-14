package store

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestVideoNoteSummaryAndPreview(t *testing.T) {
	s := newTestStore(t)
	chat := "d@s.whatsapp.net"
	note := msg(chat, "n", 10, "")
	note.Kind = model.KindVideo
	mustSave(t, s, note)
	if err := s.SaveMedia(chat, "n", Media{Type: 2, DirectPath: "/v", MediaKey: []byte{1}, PTV: true}); err != nil {
		t.Fatal(err)
	}
	sums, err := s.MediaSummaries(chat, []string{"n"})
	if err != nil || !sums["n"].PTV {
		t.Fatalf("summary %+v %v", sums, err)
	}
	if md, _ := s.Media(chat, "n"); !md.Summary().PTV {
		t.Fatal("Summary() lost PTV")
	}
	if err := s.TouchChat(chat, "n", time.Unix(10, 0), false); err != nil {
		t.Fatal(err)
	}
	if c := chatByID(t, s, chat); c.LastKind != model.KindVideo || !c.LastVideoNote {
		t.Fatalf("preview %+v", c)
	}
	// A plain video after it is not a video note; a revoked note is none.
	vid := msg(chat, "v", 20, "clip")
	vid.Kind = model.KindVideo
	mustSave(t, s, vid)
	if err := s.SaveMedia(chat, "v", Media{Type: 2}); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchChat(chat, "v", time.Unix(20, 0), false); err != nil {
		t.Fatal(err)
	}
	if c := chatByID(t, s, chat); c.LastVideoNote {
		t.Fatalf("plain video previewed as a note %+v", c)
	}
	if err := s.RetimeMessage(chat, "v", time.Unix(5, 0)); err != nil {
		t.Fatal(err)
	}
	if c := chatByID(t, s, chat); !c.LastVideoNote {
		t.Fatalf("note not previewed again %+v", c)
	}
	if err := s.MarkDeleted(chat, "n"); err != nil {
		t.Fatal(err)
	}
	if c := chatByID(t, s, chat); c.LastVideoNote || c.LastKind != model.KindDeleted {
		t.Fatalf("revoked note %+v", c)
	}
}

package store

import (
	"errors"
	"reflect"
	"testing"
)

func sampleMedia() Media {
	return Media{
		Type: 2, URL: "https://mmg/x", Mimetype: "image/png", DirectPath: "/v/t62/x",
		MediaKey: []byte{1, 2}, FileSHA256: []byte{3}, FileEncSHA256: []byte{4, 5},
		Width: 640, Height: 480, FileName: "pic.png", GifPlayback: true, Thumbnail: []byte{0xff, 0xd8},
		MediaKeyTimestamp: 1700000000,
	}
}

func TestSaveMessageSeqWithMediaRollsBackTogether(t *testing.T) {
	s := newTestStore(t)
	mustExec(t, s, `CREATE TRIGGER fail_media BEFORE INSERT ON message_media BEGIN SELECT RAISE(ABORT, 'disk failure'); END`)
	m := msg("c", "atomic", 1, "photo")
	if _, err := s.SaveMessageSeqWithMedia(m, sampleMedia()); err == nil {
		t.Fatal("media failure did not fail the message save")
	}
	if ok, err := s.HasMessage("c", "atomic"); err != nil || ok {
		t.Fatalf("message survived failed media write: %v, %v", ok, err)
	}
	mustExec(t, s, `DROP TRIGGER fail_media`)
	if _, err := s.SaveMessageSeqWithMedia(m, sampleMedia()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Media("c", "atomic"); err != nil {
		t.Fatal(err)
	}
}

func TestMediaRoundTrip(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "1", 1, "caption"))
	want := sampleMedia()
	if err := s.SaveMedia("c", "1", want); err != nil {
		t.Fatal(err)
	}
	got, err := s.Media("c", "1")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Media = %+v, %v; want %+v", got, err, want)
	}
	// FileName flows into Message (Task 5 LEFT JOIN).
	m, _ := s.Message("c", "1")
	if m.FileName != "pic.png" {
		t.Fatalf("FileName = %q", m.FileName)
	}

	// Upsert replaces fields but keeps a cached thumbnail when the new one is nil.
	upd := Media{Type: 3, Mimetype: "video/mp4", FileName: "v.mp4"}
	if err := s.SaveMedia("c", "1", upd); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Media("c", "1")
	upd.Thumbnail = want.Thumbnail
	if !reflect.DeepEqual(got, upd) {
		t.Fatalf("after upsert = %+v, want %+v", got, upd)
	}

	// Empty optional fields round-trip as zero values (NULL columns).
	mustSave(t, s, msg("c", "2", 2, ""))
	mustExec(t, s, `INSERT INTO message_media (chat_jid, message_id, type) VALUES ('c', '2', 4)`)
	got, err = s.Media("c", "2")
	if err != nil || !reflect.DeepEqual(got, Media{Type: 4}) {
		t.Fatalf("null media = %+v, %v", got, err)
	}
}

func TestMediaNotFound(t *testing.T) {
	s := newTestStore(t)
	if err := s.SaveMedia("c", "nope", sampleMedia()); !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("SaveMedia missing message: %v", err)
	}
	if !errors.Is(ErrMessageNotFound, ErrNotFound) {
		t.Fatal("ErrMessageNotFound must wrap ErrNotFound")
	}
	mustSave(t, s, msg("c", "1", 1, "x"))
	if _, err := s.Media("c", "1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Media without row: %v", err)
	}
	if _, err := s.Thumbnail("c", "1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Thumbnail without row: %v", err)
	}
	if err := s.CacheThumbnail("c", "1", []byte{1}); !errors.Is(err, ErrNotFound) || errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("CacheThumbnail without media row: %v", err)
	}
	if err := s.CacheThumbnail("c", "nope", []byte{1}); !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("CacheThumbnail missing message: %v", err)
	}
	// Same ID in another chat is a different message.
	if err := s.SaveMedia("other", "1", sampleMedia()); !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("SaveMedia other chat: %v", err)
	}
	for _, k := range [][2]string{{"", "1"}, {"c", ""}} {
		if err := s.SaveMedia(k[0], k[1], Media{}); err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("SaveMedia(%q,%q) must fail validation: %v", k[0], k[1], err)
		}
		if err := s.CacheThumbnail(k[0], k[1], nil); err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("CacheThumbnail(%q,%q) must fail validation: %v", k[0], k[1], err)
		}
	}
}

func TestThumbnail(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "1", 1, ""))
	m := sampleMedia()
	m.Thumbnail = nil
	if err := s.SaveMedia("c", "1", m); err != nil {
		t.Fatal(err)
	}
	th, err := s.Thumbnail("c", "1")
	if err != nil || th != nil {
		t.Fatalf("no thumbnail = %v, %v", th, err)
	}
	big := make([]byte, 1<<20)
	big[0], big[len(big)-1] = 7, 9
	if err := s.CacheThumbnail("c", "1", big); err != nil {
		t.Fatal(err)
	}
	th, _ = s.Thumbnail("c", "1")
	if !reflect.DeepEqual(th, big) {
		t.Fatalf("thumbnail len %d", len(th))
	}
	// Caching nil clears it.
	if err := s.CacheThumbnail("c", "1", nil); err != nil {
		t.Fatal(err)
	}
	if th, _ := s.Thumbnail("c", "1"); th != nil {
		t.Fatalf("cleared thumbnail = %v", th)
	}
}

func TestMessageWithMedia(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "1", 1, "text only"))
	m, media, err := s.MessageWithMedia("c", "1")
	if err != nil || media != nil || m.Text != "text only" {
		t.Fatalf("text message: %+v %+v %v", m, media, err)
	}
	mustSave(t, s, msg("c", "2", 2, "cap"))
	if err := s.SaveMedia("c", "2", sampleMedia()); err != nil {
		t.Fatal(err)
	}
	m, media, err = s.MessageWithMedia("c", "2")
	if err != nil || media == nil || media.FileName != "pic.png" || m.ID != "2" {
		t.Fatalf("media message: %+v %+v %v", m, media, err)
	}
	if _, _, err := s.MessageWithMedia("c", "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestMediaCascadeAndMerge(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(lid, "1", 1, ""))
	if err := s.SaveMedia(lid, "1", sampleMedia()); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Media(pn, "1"); err != nil {
		t.Fatalf("media did not follow merge: %v", err)
	}
	mustExec(t, s, `DELETE FROM messages WHERE chat_jid = ? AND id = '1'`, pn)
	if n := count(t, s, `SELECT COUNT(*) FROM message_media`); n != 0 {
		t.Fatalf("media rows after delete: %d", n)
	}
}

func TestMediaDBErrors(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "1", 1, ""))
	mustExec(t, s, `DROP TABLE message_media`)
	if err := s.SaveMedia("c", "1", Media{}); err == nil {
		t.Fatal("SaveMedia must fail")
	}
	if err := s.CacheThumbnail("c", "1", nil); err == nil {
		t.Fatal("CacheThumbnail must fail")
	}
	if _, err := s.Media("c", "1"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("Media: %v", err)
	}
	if _, err := s.Thumbnail("c", "1"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("Thumbnail: %v", err)
	}
	if _, _, err := s.MessageWithMedia("c", "1"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("MessageWithMedia: %v", err)
	}
	mustExec(t, s, `DROP TABLE messages`)
	if err := s.SaveMedia("c", "1", Media{}); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("SaveMedia without messages table: %v", err)
	}
}

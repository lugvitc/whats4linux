package store

import (
	"bytes"
	"fmt"
	"reflect"
	"testing"
)

func TestMediaSummaries(t *testing.T) {
	s := newTestStore(t)
	const chat, other = "c@s.whatsapp.net", "o@s.whatsapp.net"
	sha := bytes.Repeat([]byte{7}, 32)

	// No IDs, no chat, no rows.
	for _, tc := range []struct {
		chat string
		ids  []string
	}{{chat, nil}, {"", []string{"a"}}, {chat, []string{"missing"}}} {
		got, err := s.MediaSummaries(tc.chat, tc.ids)
		if err != nil || len(got) != 0 {
			t.Fatalf("MediaSummaries(%q, %v) = %v, %v", tc.chat, tc.ids, got, err)
		}
	}

	mustSave(t, s, msg(chat, "img", 1, ""))
	mustSave(t, s, msg(chat, "doc", 2, ""))
	mustSave(t, s, msg(chat, "marker", 3, ""))
	mustSave(t, s, msg(chat, "text", 4, "plain"))
	mustSave(t, s, msg(chat, "bare", 5, ""))
	mustSave(t, s, msg(other, "img", 1, ""))
	full := Media{
		Type: 1, Mimetype: "image/jpeg", DirectPath: "/d", MediaKey: []byte{1}, FileSHA256: sha,
		Width: 640, Height: 480, Thumbnail: []byte{0xff, 0xd8}, FileLength: 12345,
	}
	if err := s.SaveMedia(chat, "img", full); err != nil {
		t.Fatal(err)
	}
	doc := Media{Type: 4, Mimetype: "application/pdf", FileName: "r.pdf", DirectPath: "/d", Seconds: 0}
	if err := s.SaveMedia(chat, "doc", doc); err != nil {
		t.Fatal(err)
	}
	voice := Media{Type: 3, Mimetype: "audio/ogg; codecs=opus", MediaKey: []byte{1}, Thumbnail: []byte{0}, Seconds: 7, PTT: true, GifPlayback: true}
	if err := s.SaveMedia(chat, "marker", voice); err != nil {
		t.Fatal(err)
	}
	mustExec(t, s, `INSERT INTO message_media (chat_jid, message_id, type) VALUES (?, 'bare', 2)`, chat)
	if err := s.SaveMedia(other, "img", Media{Type: 2}); err != nil {
		t.Fatal(err)
	}

	got, err := s.MediaSummaries(chat, []string{"img", "doc", "marker", "text", "bare", "nope"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]MediaSummary{
		"img": {Type: 1, Mimetype: "image/jpeg", Width: 640, Height: 480, FileSHA256: sha, HasThumb: true,
			CanDownload: true, FileLength: 12345},
		"doc":    {Type: 4, Mimetype: "application/pdf", FileName: "r.pdf"},
		"marker": {Type: 3, Mimetype: "audio/ogg; codecs=opus", GifPlayback: true, Seconds: 7, PTT: true},
		"bare":   {Type: 2},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("summaries\n got %+v\nwant %+v", got, want)
	}
	// The summary of a full row agrees with the query.
	for id, m := range map[string]Media{"img": full, "doc": doc, "marker": voice} {
		if sum := m.Summary(); !reflect.DeepEqual(sum, want[id]) {
			t.Fatalf("%s: Summary() %+v, want %+v", id, sum, want[id])
		}
	}
	if sum := (Media{FileSHA256: []byte{}, FileLength: -1, Seconds: -3}).Summary(); sum.FileSHA256 != nil || sum.FileLength != 0 || sum.Seconds != 0 {
		t.Fatalf("negative/empty summary %+v", sum)
	}
	// The other chat's row is not returned for this chat and vice versa.
	if got, _ := s.MediaSummaries(other, []string{"img", "doc"}); len(got) != 1 || got["img"].Type != 2 {
		t.Fatalf("other chat %+v", got)
	}
}

// Channel media is not encrypted: it has a path and the file's hash but
// neither a key nor the hash of an encrypted file. The query and the
// methods of Media follow the same rule.
func TestMediaCanDownload(t *testing.T) {
	s := newTestStore(t)
	const chat = "1@newsletter"
	key, sha, enc := []byte{1}, bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{8}, 32)
	for i, tc := range []struct {
		name         string
		m            Media
		can, isPlain bool
	}{
		{"encrypted", Media{DirectPath: "/d", MediaKey: key, FileSHA256: sha, FileEncSHA256: enc}, true, false},
		{"only a key", Media{DirectPath: "/d", MediaKey: key}, true, false},
		{"channel", Media{DirectPath: "/d", FileSHA256: sha}, true, true},
		{"channel, empty blobs", Media{DirectPath: "/d", MediaKey: []byte{}, FileSHA256: sha, FileEncSHA256: []byte{}}, true, true},
		{"channel without path", Media{FileSHA256: sha}, false, true},
		{"channel without hash", Media{DirectPath: "/d"}, false, false}, // could not be checked
		{"key lost", Media{DirectPath: "/d", FileSHA256: sha, FileEncSHA256: enc}, false, false},
		{"no path", Media{MediaKey: key, FileSHA256: sha, FileEncSHA256: enc}, false, false},
		{"nothing", Media{}, false, false},
	} {
		id := fmt.Sprintf("m%d", i)
		tc.m.Type = 1
		mustSave(t, s, msg(chat, id, int64(i+1), ""))
		if err := s.SaveMedia(chat, id, tc.m); err != nil {
			t.Fatal(err)
		}
		got, err := s.MediaSummaries(chat, []string{id})
		if err != nil || got[id].CanDownload != tc.can || tc.m.Summary().CanDownload != tc.can || tc.m.CanDownload() != tc.can || tc.m.Plain() != tc.isPlain {
			t.Errorf("%s: query %v, summary %v, media %v, plain %v; want %v, %v (%v)", tc.name, got[id].CanDownload,
				tc.m.Summary().CanDownload, tc.m.CanDownload(), tc.m.Plain(), tc.can, tc.isPlain, err)
		}
	}
}

func TestMediaSummariesChunks(t *testing.T) {
	s := newTestStore(t)
	const chat = "c@s.whatsapp.net"
	ids := make([]string, 1200)
	for i := range ids {
		ids[i] = fmt.Sprintf("m%04d", i)
		mustSave(t, s, msg(chat, ids[i], int64(i), ""))
		if i%3 == 0 {
			mustExec(t, s, `INSERT INTO message_media (chat_jid, message_id, type, width) VALUES (?, ?, 1, ?)`, chat, ids[i], i)
		}
	}
	got, err := s.MediaSummaries(chat, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 400 {
		t.Fatalf("got %d summaries, want 400", len(got))
	}
	if got["m1197"].Width != 1197 || got["m0000"].Type != 1 {
		t.Fatalf("chunk rows %+v %+v", got["m1197"], got["m0000"])
	}
	if _, ok := got["m0001"]; ok {
		t.Fatal("message without media row returned")
	}
}

func TestMediaSummariesClosed(t *testing.T) {
	s := newTestStore(t)
	_ = s.Close()
	if _, err := s.MediaSummaries("c@s.whatsapp.net", []string{"a"}); err == nil {
		t.Fatal("closed store: no error")
	}
}

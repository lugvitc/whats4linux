package store

import (
	"errors"
	"reflect"
	"testing"
)

func TestLinkPreviewRoundTrip(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "1", 1, "see https://example.com"))
	if _, err := s.LinkPreview("c", "1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no preview: %v", err)
	}
	in := LinkPreview{
		URL: "https://example.com", Title: "Example", Description: "An example",
		Thumbnail: []byte{1, 2, 3}, DirectPath: "/thumb", MediaKey: []byte{4},
		FileSHA256: []byte{5}, FileEncSHA256: []byte{6},
	}
	if err := s.SaveLinkPreview("c", "1", in); err != nil {
		t.Fatal(err)
	}
	got, err := s.LinkPreview("c", "1")
	if err != nil || !reflect.DeepEqual(got, in) {
		t.Fatalf("LinkPreview = %+v, %v", got, err)
	}
	// Re-save without a thumbnail keeps the cached one.
	upd := LinkPreview{URL: "https://example.org", Title: "Org"}
	if err := s.SaveLinkPreview("c", "1", upd); err != nil {
		t.Fatal(err)
	}
	got, _ = s.LinkPreview("c", "1")
	upd.Thumbnail = in.Thumbnail
	if !reflect.DeepEqual(got, upd) {
		t.Fatalf("after upsert = %+v, want %+v", got, upd)
	}
	poster := []byte("jpeg poster")
	if err := s.CacheLinkPreviewThumbnail("c", "1", poster); err != nil {
		t.Fatal(err)
	}
	got, _ = s.LinkPreview("c", "1")
	if !reflect.DeepEqual(got.Thumbnail, poster) {
		t.Fatalf("poster = %q", got.Thumbnail)
	}
	// All-NULL row (only keys) scans to the zero value.
	mustSave(t, s, msg("c", "2", 2, ""))
	mustExec(t, s, `INSERT INTO link_previews (chat_jid, message_id) VALUES ('c', '2')`)
	if got, err := s.LinkPreview("c", "2"); err != nil || !reflect.DeepEqual(got, LinkPreview{}) {
		t.Fatalf("null preview = %+v, %v", got, err)
	}
}

func TestLinkPreviewErrors(t *testing.T) {
	s := newTestStore(t)
	if err := s.SaveLinkPreview("c", "nope", LinkPreview{}); !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("SaveLinkPreview missing: %v", err)
	}
	if err := s.CacheLinkPreviewThumbnail("c", "nope", nil); !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("CacheLinkPreviewThumbnail missing message: %v", err)
	}
	mustSave(t, s, msg("c", "1", 1, ""))
	if err := s.CacheLinkPreviewThumbnail("c", "1", []byte{1}); !errors.Is(err, ErrNotFound) || errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("CacheLinkPreviewThumbnail without preview: %v", err)
	}
	if err := s.SaveLinkPreview("", "1", LinkPreview{}); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("validation: %v", err)
	}
	if err := s.CacheLinkPreviewThumbnail("c", "", nil); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("validation: %v", err)
	}
	mustExec(t, s, `DROP TABLE link_previews`)
	if err := s.SaveLinkPreview("c", "1", LinkPreview{}); err == nil {
		t.Fatal("SaveLinkPreview must fail")
	}
	if err := s.CacheLinkPreviewThumbnail("c", "1", nil); err == nil {
		t.Fatal("CacheLinkPreviewThumbnail must fail")
	}
	if _, err := s.LinkPreview("c", "1"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("LinkPreview: %v", err)
	}
}

func TestLinkPreviewCascadeAndMerge(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(lid, "1", 1, ""))
	if err := s.SaveLinkPreview(lid, "1", LinkPreview{URL: "u"}); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}
	if lp, err := s.LinkPreview(pn, "1"); err != nil || lp.URL != "u" {
		t.Fatalf("after merge = %+v, %v", lp, err)
	}
	mustExec(t, s, `DELETE FROM messages`)
	if n := count(t, s, `SELECT COUNT(*) FROM link_previews`); n != 0 {
		t.Fatalf("rows after delete = %d", n)
	}
}

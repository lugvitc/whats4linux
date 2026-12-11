package store

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAvatarRoundTrip(t *testing.T) {
	s, cache := newImageStore(t)
	now := clock(s, time.Unix(100, 0))
	if _, _, err := s.Avatar("a@s"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no avatar: %v", err)
	}
	v1 := []byte("avatar one")
	p1, err := s.SaveAvatar("a@s", v1, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if p1 != filepath.Join(cache, "avatars", hexSHA(v1)+".png") {
		t.Fatalf("path = %s", p1)
	}
	if b, _ := os.ReadFile(p1); !bytes.Equal(b, v1) {
		t.Fatal("content differs")
	}
	path, at, err := s.Avatar("a@s")
	if err != nil || path != p1 || !at.Equal(*now) {
		t.Fatalf("Avatar = %s %v %v", path, at, err)
	}
	// Another JID with the same picture shares the file.
	pb, err := s.SaveAvatar("b@s", v1, "image/png")
	if err != nil || pb != p1 {
		t.Fatalf("shared = %s, %v", pb, err)
	}
	// Replacing a's avatar keeps the shared old file (b uses it).
	*now = now.Add(time.Hour)
	v2 := []byte("avatar two")
	p2, err := s.SaveAvatar("a@s", v2, "image/jpeg")
	if err != nil || p2 == p1 || !fileExists(p1) {
		t.Fatalf("replace: %s, %v, old exists=%v", p2, err, fileExists(p1))
	}
	path, at, _ = s.Avatar("a@s")
	if path != p2 || !at.Equal(*now) {
		t.Fatalf("after replace = %s %v", path, at)
	}
	// Replacing b's avatar now frees the old file.
	v3 := []byte("avatar three")
	if _, err := s.SaveAvatar("b@s", v3, "image/webp"); err != nil {
		t.Fatal(err)
	}
	if fileExists(p1) {
		t.Fatal("unreferenced old avatar file must be removed")
	}
	// Saving the same picture again is idempotent and keeps the file.
	if p, err := s.SaveAvatar("a@s", v2, "image/jpeg"); err != nil || p != p2 || !fileExists(p2) {
		t.Fatalf("same picture again: %s %v", p, err)
	}
	// A vanished file reads as not found.
	if err := os.Remove(p2); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Avatar("a@s"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("vanished file: %v", err)
	}
}

func TestDeleteAvatar(t *testing.T) {
	s, _ := newImageStore(t)
	v := []byte("pic")
	p, _ := s.SaveAvatar("a@s", v, "")
	if _, err := s.SaveAvatar("b@s", v, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAvatar("a@s"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Avatar("a@s"); !errors.Is(err, ErrNotFound) || !fileExists(p) {
		t.Fatalf("delete shared: %v, file=%v", err, fileExists(p))
	}
	if err := s.DeleteAvatar("b@s"); err != nil {
		t.Fatal(err)
	}
	if fileExists(p) {
		t.Fatal("last reference deleted: file must go")
	}
	if err := s.DeleteAvatar("never@s"); err != nil {
		t.Fatalf("delete missing: %v", err)
	}
	// File already gone is fine.
	p, _ = s.SaveAvatar("c@s", v, "")
	_ = os.Remove(p)
	if err := s.DeleteAvatar("c@s"); err != nil {
		t.Fatal(err)
	}
}

func TestAvatarsSurviveImageEviction(t *testing.T) {
	s, _ := newImageStore(t)
	p, err := s.SaveAvatar("a@s", blob(1000, 'a'), "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveImage("m", blob(10, 'm'), "", 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.EvictImages(0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Avatar("a@s"); err != nil || !fileExists(p) {
		t.Fatalf("avatar evicted: %v", err)
	}
}

func TestAvatarErrors(t *testing.T) {
	s, cache := newImageStore(t)
	if _, err := s.SaveAvatar("", []byte{1}, ""); err == nil {
		t.Fatal("empty jid must fail")
	}
	if _, err := s.SaveAvatar("a", nil, ""); err == nil {
		t.Fatal("empty data must fail")
	}
	if err := s.DeleteAvatar(""); err == nil {
		t.Fatal("DeleteAvatar empty jid must fail")
	}
	noCache := newTestStore(t)
	if _, err := noCache.SaveAvatar("a", []byte{1}, ""); !errors.Is(err, ErrNoCacheDir) {
		t.Fatalf("no cache: %v", err)
	}
	if _, _, err := noCache.Avatar("a"); !errors.Is(err, ErrNoCacheDir) {
		t.Fatalf("Avatar no cache: %v", err)
	}
	if err := noCache.DeleteAvatar("a"); !errors.Is(err, ErrNoCacheDir) {
		t.Fatalf("DeleteAvatar no cache: %v", err)
	}
	// Directory blocked by a file.
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "avatars"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveAvatar("a", []byte{1}, ""); err == nil {
		t.Fatal("SaveAvatar must fail when the dir cannot be created")
	}
	_ = os.Remove(filepath.Join(cache, "avatars"))

	if _, err := s.SaveAvatar("a", []byte{1}, ""); err != nil {
		t.Fatal(err)
	}
	mustExec(t, s, `DROP TABLE avatars`)
	if _, err := s.SaveAvatar("a", []byte{2}, ""); err == nil {
		t.Fatal("SaveAvatar must fail")
	}
	if _, _, err := s.Avatar("a"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("Avatar: %v", err)
	}
	if err := s.DeleteAvatar("a"); err == nil {
		t.Fatal("DeleteAvatar must fail")
	}
}

func TestAvatarCorruptNames(t *testing.T) {
	s, cache := newImageStore(t)
	victim := filepath.Join(cache, "x")
	if err := os.MkdirAll(filepath.Join(cache, "avatars"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(victim, []byte("v"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i, bad := range []string{"../x", "", ".", "..", "a/b"} {
		jid := fmt.Sprintf("j%d@s", i)
		mustExec(t, s, `INSERT INTO avatars (jid, path, updated_at) VALUES (?, ?, 1)`, jid, bad)
		if _, _, err := s.Avatar(jid); !errors.Is(err, ErrCorruptRow) {
			t.Fatalf("Avatar with %q = %v, want ErrCorruptRow", bad, err)
		}
		// Replacing and deleting must not touch a file named by the corrupt row.
		if _, err := s.SaveAvatar(jid, []byte("new"), ""); err != nil {
			t.Fatal(err)
		}
		mustExec(t, s, `UPDATE avatars SET path = ? WHERE jid = ?`, bad, jid)
		if err := s.DeleteAvatar(jid); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Avatar(jid); !errors.Is(err, ErrNotFound) {
			t.Fatalf("corrupt row not deleted: %v", err)
		}
		if !fileExists(victim) {
			t.Fatalf("%q: file outside avatars/ removed", bad)
		}
	}
}

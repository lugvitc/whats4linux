package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestArchivePreferenceAndDecisionSurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1700000000, 0)
	if err := s.SetArchive(lid, true, at); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.UnarchiveOnMessage(lid, at.Add(time.Second)); err != nil || changed {
		t.Fatalf("missing preference: changed=%v err=%v", changed, err)
	}
	if err := s.SetAutoUnarchive(true, at); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SetAutoUnarchive(false, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.UnarchiveOnMessage(lid, at.Add(time.Second)); err != nil || !changed {
		t.Fatalf("after reopen: changed=%v err=%v", changed, err)
	}
	if err := s.SetArchive(lid, true, at); err != nil {
		t.Fatal(err)
	}
	if err := s.SetArchive(pn, true, at); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}
	if chat, err := s.Chat(pn); err != nil || chat.Archived {
		t.Fatalf("stale archive after merge: archived=%v err=%v", chat.Archived, err)
	}
}

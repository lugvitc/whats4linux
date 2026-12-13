package backend

import (
	"context"
	"slices"
	"testing"
)

// Contacts sharing a display name (one person stored under its number and
// its LID, or two people with one name) all match a term, whether the
// shared name matches or not; blank names never match.
func TestMentionedBySharedNames(t *testing.T) {
	b, _ := newTestBackend(t)
	b.contacts = fakeContacts{
		"201@s.whatsapp.net": {FullName: "Sam Same"},
		"202@lid":            {FullName: "Sam Same"},
		"203@s.whatsapp.net": {PushName: "Sam Same"},
		"204@s.whatsapp.net": {FullName: "Other"},
		"205@s.whatsapp.net": {FullName: "Other"},
		"206@s.whatsapp.net": {PushName: " "},
		"207@s.whatsapp.net": {PushName: " "},
	}
	got := b.mentionedBy(context.Background(), "SAME")
	slices.Sort(got)
	want := []string{"201@s.whatsapp.net", "202@lid", "203@s.whatsapp.net"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := b.mentionedBy(context.Background(), "zzz"); len(got) != 0 {
		t.Fatalf("no name matches: %q", got)
	}
	// Every non-blank name contains the empty term; blank names never match.
	got = b.mentionedBy(context.Background(), "")
	slices.Sort(got)
	want = []string{"201@s.whatsapp.net", "202@lid", "203@s.whatsapp.net", "204@s.whatsapp.net", "205@s.whatsapp.net"}
	if !slices.Equal(got, want) {
		t.Fatalf("empty term: %q, want %q", got, want)
	}
}

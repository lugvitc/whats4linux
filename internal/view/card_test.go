package view

import (
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// A business card survives updates without aux data (status, star,
// re-fetch) and revokes (parts check Deleted), but an edit drops it: the
// store deletes the card of an edited message.
func TestMergeUpdateCard(t *testing.T) {
	old := msg("1", "b@s.whatsapp.net", false, time.Unix(10, 0))
	old.Card = &model.BusinessCard{Format: model.CardButtons, Actions: []model.CardAction{{Kind: model.ActionReply, Label: "Yes", ID: "y"}}}
	upd := old
	upd.Card, upd.Status = nil, model.StatusRead
	if got := mergeUpdate(old, upd); got.Card != old.Card {
		t.Fatal("update without aux lost the card")
	}
	rev := upd
	rev.Deleted, rev.Kind = true, model.KindDeleted
	if got := mergeUpdate(old, rev); got.Card != old.Card || !got.Deleted {
		t.Fatal("revoke merge")
	}
	edit := upd
	edit.Edited, edit.Text = true, "plain now"
	if got := mergeUpdate(old, edit); got.Card != nil {
		t.Fatal("edit kept the card")
	}
	fresh := &model.BusinessCard{Format: model.CardList}
	upd.Card = fresh
	if got := mergeUpdate(old, upd); got.Card != fresh {
		t.Fatal("a new card must replace the old one")
	}
}

// model.CardURL (checked when a card is decoded) never accepts a link the
// UI's launcher guard refuses, and normalizes it the same way.
func TestCardURLParity(t *testing.T) {
	links := []string{
		"https://example.com/a?b=1&c=2", "http://example.com", "HTTPS://Example.com/x", "HtTp://x.io/%zz",
		"javascript:alert(1)", "file:///etc/passwd", "https:///nohost", "//example.com", "example.com",
		"https://user:pw@example.com", "https://example.com/\nx", "https://example.com/\x7f", "https://exa mple.com",
		"https://x.io/\xff", "https://[::1]:8080/p", "https://[::1", "mailto:a@b.c", "ftp://example.com",
		"https://example.com/" + strings.Repeat("a", model.MaxCardField), "https://例え.jp/パス", "",
		"https://example.com:99999", "https://example.com#frag", "https://%65xample.com",
	}
	for _, l := range links {
		got, ok := model.CardURL(l)
		want, wok := OpenableLink(l)
		if ok && (!wok || got != want) {
			t.Errorf("%q: card %q %v, launcher %q %v", l, got, ok, want, wok)
		}
		if !ok && wok && len(l) <= model.MaxCardField {
			t.Errorf("%q refused by the card rule only", l)
		}
	}
}

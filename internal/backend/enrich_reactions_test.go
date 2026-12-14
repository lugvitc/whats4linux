package backend

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	waLog "go.mau.fi/whatsmeow/util/log"
)

type reactionsFn = func(*store.Store, string, []string) (map[string][]store.Reaction, error)

func TestReactionsEnricher(t *testing.T) {
	b, _ := newPairedFake(t)
	for _, id := range []string{"a", "b", "c"} {
		saveMsg(t, b, model.Message{ID: id, ChatID: group, SenderID: "999@s.whatsapp.net"})
	}
	for _, r := range [][3]string{{"a", "999@s.whatsapp.net", "👍"}, {"a", ownPN, "❤️"}, {"a", "555@s.whatsapp.net", "😂"},
		{"a", "999@s.whatsapp.net", "🔥"}, {"b", "778@lid", "🙏"}} {
		if err := b.st().AddReaction(group, r[0], r[1], r[2]); err != nil {
			t.Fatal(err)
		}
	}
	calls := countSeam(t, &reactionsForSeam, func(f reactionsFn, c *atomic.Int32) reactionsFn {
		return func(st *store.Store, chat string, ids []string) (map[string][]store.Reaction, error) {
			c.Add(1)
			return f(st, chat, ids)
		}
	})
	keep := &model.ReactionSet{}
	msgs := []model.Message{{ID: "a", ChatID: group}, {ID: "b", ChatID: group}, {ID: "c", ChatID: group},
		{ID: "a", ChatID: group, Reactions: keep}, {ID: "", ChatID: group}}
	enrichReactions(b, group, msgs)
	if calls.Load() != 1 {
		t.Fatalf("ReactionsFor calls = %d", calls.Load())
	}
	a := msgs[0].Reactions
	if a == nil || len(a.Items) != 3 {
		t.Fatalf("a = %+v", a)
	}
	// One entry per sender; a changed reaction moves to the end (store order).
	if a.Items[0].SenderID != ownPN || !a.Items[0].FromMe || a.Items[0].Emoji != "❤️" ||
		a.Items[1].SenderID != "555@s.whatsapp.net" || a.Items[1].FromMe ||
		a.Items[2].SenderID != "999@s.whatsapp.net" || a.Items[2].Emoji != "🔥" {
		t.Fatalf("a items %+v", a.Items)
	}
	if bb := msgs[1].Reactions; bb == nil || len(bb.Items) != 1 || !bb.Items[0].FromMe {
		t.Fatalf("b (own LID) = %+v", bb)
	}
	if msgs[2].Reactions != nil {
		t.Fatal("c has no reactions: nil expected")
	}
	if msgs[3].Reactions != keep || msgs[4].Reactions != nil {
		t.Fatal("existing set replaced or empty ID enriched")
	}
	// All already enriched: no query.
	enrichReactions(b, group, msgs[3:4])
	if calls.Load() != 1 {
		t.Fatalf("calls = %d", calls.Load())
	}
}

func TestReactionsEnricherErrors(t *testing.T) {
	b, _ := newPairedFake(t)
	lg := &recordLog{Logger: waLog.Noop}
	b.log = lg
	orig := reactionsForSeam
	t.Cleanup(func() { reactionsForSeam = orig })
	reactionsForSeam = func(*store.Store, string, []string) (map[string][]store.Reaction, error) {
		return nil, errors.New("db down")
	}
	msgs := []model.Message{{ID: "a", ChatID: dm}}
	enrichReactions(b, dm, msgs)
	if msgs[0].Reactions != nil || !strings.Contains(logged(lg), "enrich reactions") {
		t.Fatal("error not logged or set attached")
	}
	// Corrupt rows (empty emoji or sender) are dropped; nothing left = nil.
	reactionsForSeam = func(*store.Store, string, []string) (map[string][]store.Reaction, error) {
		return map[string][]store.Reaction{"a": {{MessageID: "a", SenderJID: "", Emoji: "x"}, {MessageID: "a", SenderJID: "s", Emoji: ""}}}, nil
	}
	enrichReactions(b, dm, msgs)
	if msgs[0].Reactions != nil {
		t.Fatalf("corrupt rows: %+v", msgs[0].Reactions)
	}
	enrichReactions(&Backend{}, dm, msgs) // no store
}

type linkPreviewsFn = func(*store.Store, string, []string) (map[string]store.LinkPreview, error)

func TestLinkPreviewEnricher(t *testing.T) {
	b, _ := newPairedFake(t)
	for _, id := range []string{"emb", "ref", "none", "keyless"} {
		saveMsg(t, b, model.Message{ID: id, ChatID: dm, SenderID: dm, Text: "https://example.com"})
	}
	saveMsg(t, b, model.Message{ID: "img", ChatID: dm, SenderID: dm, Kind: model.KindImage})
	for id, lp := range map[string]store.LinkPreview{
		"emb":     {URL: "https://example.com", Title: "Example", Description: "Desc", Thumbnail: []byte("jpeg")},
		"ref":     {URL: "https://r.example", Title: "R", DirectPath: "/v/t", MediaKey: []byte{1}},
		"keyless": {URL: "https://k.example", DirectPath: "/v/t"},
		"img":     {URL: "https://i.example"},
	} {
		if err := b.st().SaveLinkPreview(dm, id, lp); err != nil {
			t.Fatal(err)
		}
	}
	calls := countSeam(t, &linkPreviewsForSeam, func(f linkPreviewsFn, c *atomic.Int32) linkPreviewsFn {
		return func(st *store.Store, chat string, ids []string) (map[string]store.LinkPreview, error) {
			c.Add(1)
			return f(st, chat, ids)
		}
	})
	keep := &model.LinkPreview{URL: "kept"}
	msgs := []model.Message{
		{ID: "emb", ChatID: dm, Kind: model.KindText}, {ID: "ref", ChatID: dm, Kind: model.KindText},
		{ID: "none", ChatID: dm, Kind: model.KindText}, {ID: "keyless", ChatID: dm, Kind: model.KindText},
		{ID: "img", ChatID: dm, Kind: model.KindImage}, {ID: "emb", ChatID: dm, Kind: model.KindText, LinkPreview: keep},
		{ID: "emb", ChatID: dm, Kind: model.KindDeleted, Deleted: true},
	}
	enrichLinkPreviews(b, dm, msgs)
	if calls.Load() != 1 {
		t.Fatalf("LinkPreviewsFor calls = %d", calls.Load())
	}
	emb := msgs[0].LinkPreview
	if emb == nil || emb.URL != "https://example.com" || emb.Title != "Example" || emb.Description != "Desc" || !emb.HasPoster || emb.ThumbPath == "" {
		t.Fatalf("embedded %+v", emb)
	}
	if data, err := os.ReadFile(emb.ThumbPath); err != nil || string(data) != "jpeg" {
		t.Fatalf("poster file %q %v", data, err)
	}
	if ref := msgs[1].LinkPreview; ref == nil || !ref.HasPoster || ref.ThumbPath != "" || ref.Title != "R" {
		t.Fatalf("reference %+v", ref)
	}
	if msgs[2].LinkPreview != nil {
		t.Fatal("message without preview got one")
	}
	if kl := msgs[3].LinkPreview; kl == nil || kl.HasPoster {
		t.Fatalf("reference without key %+v", kl)
	}
	if msgs[4].LinkPreview != nil || msgs[5].LinkPreview != keep || msgs[6].LinkPreview != nil {
		t.Fatal("non-text, existing or deleted message enriched")
	}
	// Nothing previewable: no query.
	enrichLinkPreviews(b, dm, msgs[4:])
	if calls.Load() != 1 {
		t.Fatalf("calls = %d", calls.Load())
	}
}

func TestLinkPreviewEnricherErrors(t *testing.T) {
	b, _ := newPairedFake(t)
	lg := &recordLog{Logger: waLog.Noop}
	b.log = lg
	saveMsg(t, b, model.Message{ID: "emb", ChatID: dm, SenderID: dm})
	if err := b.st().SaveLinkPreview(dm, "emb", store.LinkPreview{URL: "u", Thumbnail: []byte("p")}); err != nil {
		t.Fatal(err)
	}
	// Unwritable cache: the preview is attached without a poster file.
	b.paths.thumbs = filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(b.paths.thumbs, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	msgs := []model.Message{{ID: "emb", ChatID: dm}}
	enrichLinkPreviews(b, dm, msgs)
	// Nothing could fetch the poster later either (no download reference):
	// no poster area is reserved.
	if lp := msgs[0].LinkPreview; lp == nil || lp.ThumbPath != "" || lp.HasPoster || !strings.Contains(logged(lg), "poster") {
		t.Fatalf("unwritable cache: %+v", lp)
	}
	// With a download reference the previewer may still produce it.
	saveMsg(t, b, model.Message{ID: "ref", ChatID: dm, SenderID: dm})
	if err := b.st().SaveLinkPreview(dm, "ref", store.LinkPreview{URL: "u", Thumbnail: []byte("p"),
		DirectPath: "/v/t62/x", MediaKey: []byte("k")}); err != nil {
		t.Fatal(err)
	}
	ref := []model.Message{{ID: "ref", ChatID: dm}}
	enrichLinkPreviews(b, dm, ref)
	if lp := ref[0].LinkPreview; lp == nil || lp.ThumbPath != "" || !lp.HasPoster {
		t.Fatalf("unwritable cache with a download reference: %+v", lp)
	}
	orig := linkPreviewsForSeam
	t.Cleanup(func() { linkPreviewsForSeam = orig })
	linkPreviewsForSeam = func(*store.Store, string, []string) (map[string]store.LinkPreview, error) {
		return nil, errors.New("db down")
	}
	msgs[0].LinkPreview = nil
	enrichLinkPreviews(b, dm, msgs)
	if msgs[0].LinkPreview != nil || !strings.Contains(logged(lg), "enrich link previews") {
		t.Fatal("store error")
	}
	enrichLinkPreviews(&Backend{}, dm, msgs) // no store
}

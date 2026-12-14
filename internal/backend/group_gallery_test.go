package backend

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func TestGalleryKinds(t *testing.T) {
	for k, want := range map[model.GalleryKind]struct {
		kinds []model.MessageKind
		links bool
	}{
		model.GalleryMedia: {[]model.MessageKind{model.KindImage, model.KindVideo}, false},
		model.GalleryDocs:  {[]model.MessageKind{model.KindDocument}, false},
		model.GalleryLinks: {nil, true},
	} {
		kinds, links, err := galleryKinds(k)
		if err != nil || !reflect.DeepEqual(kinds, want.kinds) || links != want.links {
			t.Errorf("kind %d: %v %v %v", k, kinds, links, err)
		}
	}
	for _, k := range []model.GalleryKind{-1, 3, 99} {
		if _, _, err := galleryKinds(k); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("kind %d: %v", k, err)
		}
	}
}

func galleryMsg(chat, id, sender string, at time.Time, kind model.MessageKind, fromMe bool) model.Message {
	return model.Message{ID: id, ChatID: chat, SenderID: sender, At: at, Kind: kind, FromMe: fromMe}
}

func galleryIDList(ms []model.Message) string {
	ids := make([]string, len(ms))
	for i, m := range ms {
		ids[i] = m.ID
	}
	return strings.Join(ids, ",")
}

func TestChatGallery(t *testing.T) {
	ctx := context.Background()
	b, _ := newTestBackend(t)
	pn := "999@s.whatsapp.net"
	save := func(m model.Message) {
		t.Helper()
		if err := b.st().SaveMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	save(galleryMsg(pn, "img", pn, t0, model.KindImage, false))
	save(galleryMsg(pn, "vid", "777@s.whatsapp.net", t0.Add(time.Second), model.KindVideo, true))
	save(galleryMsg(pn, "doc", pn, t0.Add(2*time.Second), model.KindDocument, false))
	link := galleryMsg(pn, "link", pn, t0.Add(3*time.Second), model.KindText, false)
	link.Text = "x.io 😀"
	link.Entities = []model.Entity{{Type: textfmt.URL, Offset: 0, Length: 4, Data: "https://x.io"}}
	save(link)
	save(galleryMsg(pn, "txt", pn, t0.Add(4*time.Second), model.KindText, false))
	save(galleryMsg(dm, "other", dm, t0, model.KindImage, false))

	var mu sync.Mutex
	var enriched []string
	withEnricher(t, "zz-gallery-test", func(_ *Backend, chatID string, msgs []model.Message) {
		mu.Lock()
		defer mu.Unlock()
		for i := range msgs {
			enriched = append(enriched, chatID+"/"+msgs[i].ID)
			msgs[i].Media = &model.Media{}
		}
	})
	got, err := b.ChatGallery(ctx, pn, model.GalleryMedia, 50, nil)
	if err != nil || galleryIDList(got) != "vid,img" {
		t.Fatalf("media %q %v", galleryIDList(got), err)
	}
	if got[1].SenderName != "Nine Nine" || got[0].SenderName != "" || got[0].Media == nil {
		t.Fatalf("names/media %+v", got)
	}
	if strings.Join(enriched, " ") != pn+"/vid "+pn+"/img" {
		t.Fatalf("enriched %v", enriched)
	}
	// A mapped LID reads its phone-number chat; cursor paging.
	got, err = b.ChatGallery(ctx, "111@lid", model.GalleryMedia, 1, &model.Cursor{At: t0.Add(time.Second), ID: "vid"})
	if err != nil || galleryIDList(got) != "img" {
		t.Fatalf("lid page %q %v", galleryIDList(got), err)
	}
	if got, _ := b.ChatGallery(ctx, pn, model.GalleryDocs, 50, nil); galleryIDList(got) != "doc" {
		t.Fatalf("docs %q", galleryIDList(got))
	}
	if got, _ := b.ChatGallery(ctx, pn, model.GalleryLinks, 50, nil); galleryIDList(got) != "link" || got[0].Entities[0].Type != textfmt.URL {
		t.Fatalf("links %+v", got)
	}
	if got, err := b.ChatGallery(ctx, "42@s.whatsapp.net", model.GalleryMedia, 50, nil); err != nil || len(got) != 0 {
		t.Fatalf("unknown chat %v %v", got, err)
	}
}

func TestChatGalleryErrors(t *testing.T) {
	ctx := context.Background()
	b, _ := newTestBackend(t)
	if _, err := b.ChatGallery(ctx, dm, model.GalleryKind(7), 10, nil); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("kind: %v", err)
	}
	for _, chat := range []string{"", "x@@", strings.Repeat("1", 10<<10) + "@s.whatsapp.net"} {
		if _, err := b.ChatGallery(ctx, chat, model.GalleryMedia, 10, nil); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%.30q: %v", chat, err)
		}
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.ChatGallery(cctx, dm, model.GalleryMedia, 10, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	breakStore(t, b)
	if _, err := b.ChatGallery(ctx, dm, model.GalleryMedia, 10, nil); err == nil {
		t.Fatal("broken store")
	}
	_ = b.Close()
	if _, err := b.ChatGallery(ctx, dm, model.GalleryMedia, 10, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

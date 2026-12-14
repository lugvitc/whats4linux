package backend

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"

	"github.com/lugvitc/whats4linux/internal/model"
)

// withEnricher registers f for the duration of the test.
func withEnricher(t *testing.T, name string, f enricher) {
	t.Helper()
	registerEnricher(name, f)
	t.Cleanup(func() {
		enrichMu.Lock()
		defer enrichMu.Unlock()
		delete(enrichers, name)
	})
}

// recordLog is a waLog.Logger that keeps warnings and errors.
type recordLog struct {
	waLog.Logger
	mu    sync.Mutex
	lines []string
}

func (l *recordLog) Warnf(f string, a ...any)  { l.add("W "+f, a...) }
func (l *recordLog) Errorf(f string, a ...any) { l.add("E "+f, a...) }
func (l *recordLog) add(f string, a ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(f, a...))
}

// tagQuote is a test enricher: it attaches a Quote carrying tag to every
// message, recording the chat and the order it ran in.
func tagQuote(tag string, order *[]string, mu *sync.Mutex) enricher {
	return func(_ *Backend, chatID string, msgs []model.Message) {
		mu.Lock()
		*order = append(*order, tag+":"+chatID)
		mu.Unlock()
		for i := range msgs {
			msgs[i].Quote = &model.Quote{MessageID: msgs[i].ID, Text: tag}
		}
	}
}

func TestEnricherOrderAndPanic(t *testing.T) {
	var (
		mu    sync.Mutex
		order []string
	)
	withEnricher(t, "test-b", tagQuote("b", &order, &mu))
	withEnricher(t, "test-a", func(_ *Backend, chatID string, msgs []model.Message) {
		mu.Lock()
		order = append(order, "a:"+chatID)
		mu.Unlock()
		for i := range msgs {
			msgs[i].Reactions = &model.ReactionSet{}
		}
	})
	withEnricher(t, "test-c-panics", func(*Backend, string, []model.Message) { panic("boom") })
	withEnricher(t, "test-d", tagQuote("d", &order, &mu))

	lg := &recordLog{Logger: waLog.Noop}
	b := &Backend{log: lg}
	msgs := []model.Message{{ID: "1", ChatID: "c"}, {ID: "2", ChatID: "c"}}
	b.enrich("c", msgs)
	if fmt.Sprint(order) != "[a:c b:c d:c]" {
		t.Fatalf("order %v", order)
	}
	// d ran last (after the panic) and overwrote b's quote.
	for _, m := range msgs {
		if m.Quote == nil || m.Quote.Text != "d" || m.Reactions == nil {
			t.Fatalf("message %+v", m)
		}
	}
	lg.mu.Lock()
	logged := strings.Join(lg.lines, "\n")
	lg.mu.Unlock()
	if !strings.Contains(logged, "test-c-panics") || !strings.Contains(logged, "boom") {
		t.Fatalf("panic not logged: %q", logged)
	}
	// Nothing to enrich: enrichers are not called.
	order = nil
	b.enrich("c", nil)
	b.enrich("c", []model.Message{})
	if len(order) != 0 {
		t.Fatalf("enrichers ran for no messages: %v", order)
	}
}

func TestEnrichWithoutEnrichers(t *testing.T) {
	b := &Backend{log: waLog.Noop}
	msgs := []model.Message{{ID: "1"}}
	b.enrich("c", msgs) // the registry is empty outside tests
	if !msgs[0].AuxSame(model.Message{}) {
		t.Fatal("aux set without enrichers")
	}
}

func TestRegisterEnricherPanics(t *testing.T) {
	withEnricher(t, "test-dup", func(*Backend, string, []model.Message) {})
	cases := map[string]func(){
		"empty name": func() { registerEnricher("", func(*Backend, string, []model.Message) {}) },
		"nil func":   func() { registerEnricher("test-nil", nil) },
		"duplicate":  func() { registerEnricher("test-dup", func(*Backend, string, []model.Message) {}) },
	}
	for name, f := range cases {
		func() {
			defer func() {
				r := recover()
				if r == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			f()
		}()
	}
	enrichMu.RLock()
	_, leaked := enrichers["test-nil"]
	enrichMu.RUnlock()
	if leaked {
		t.Fatal("nil enricher registered")
	}
}

func TestFetchMessagesEnriched(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(group, "999@s.whatsapp.net", "1", false, t0, text("a")))
	b.handleEvent(msgEvent(group, "777@s.whatsapp.net", "2", true, t0.Add(time.Second), text("b")))
	drain(b)
	var (
		mu    sync.Mutex
		order []string
	)
	withEnricher(t, "test-fetch", func(_ *Backend, chatID string, msgs []model.Message) {
		mu.Lock()
		order = append(order, chatID)
		mu.Unlock()
		for i := range msgs {
			// Runs after fillSenderNames.
			msgs[i].Quote = &model.Quote{MessageID: msgs[i].ID, Text: msgs[i].SenderName}
		}
	})
	msgs, err := b.FetchMessages(context.Background(), group, 50, nil)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("fetch %+v %v", msgs, err)
	}
	if msgs[0].Quote == nil || msgs[0].Quote.Text != "Nine Nine" || msgs[1].Quote == nil || msgs[1].Quote.MessageID != "2" {
		t.Fatalf("not enriched: %+v", msgs)
	}
	if fmt.Sprint(order) != "["+group+"]" {
		t.Fatalf("enricher calls %v", order)
	}
	// An empty page does not call enrichers.
	cur := model.CursorOf(msgs[0])
	if older, err := b.FetchMessages(context.Background(), group, 50, &cur); err != nil || len(older) != 0 || len(order) != 1 {
		t.Fatalf("older %+v %v calls %v", older, err, order)
	}
}

func TestLiveMessageEnriched(t *testing.T) {
	b, _ := newTestBackend(t)
	withEnricher(t, "test-live", func(_ *Backend, chatID string, msgs []model.Message) {
		for i := range msgs {
			msgs[i].LinkPreview = &model.LinkPreview{URL: "https://" + msgs[i].ID}
		}
	})
	b.handleEvent(msgEvent(dm, dm, "live1", false, t0, text("hi")))
	evs := ofType(drain(b), model.EventNewMessage)
	if len(evs) != 1 || evs[0].Message.LinkPreview == nil || evs[0].Message.LinkPreview.URL != "https://live1" {
		t.Fatalf("live event %+v", evs)
	}
	// Edits are not enriched (the UI merge keeps the aux data).
	edit := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key: mkey("live1"), EditedMessage: text("edited")}}
	b.handleEvent(msgEvent(dm, dm, "edit1", false, t0.Add(time.Second), edit))
	for _, ev := range ofType(drain(b), model.EventMessageUpdate) {
		if ev.Message != nil && ev.Message.LinkPreview != nil {
			t.Fatalf("edit enriched: %+v", ev.Message)
		}
	}
}

func TestSendEnriched(t *testing.T) {
	b, fk := newPairedFake(t)
	fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: time.Now()}, nil
	}
	calls := 0
	withEnricher(t, "test-send", func(_ *Backend, chatID string, msgs []model.Message) {
		calls++
		for i := range msgs {
			msgs[i].Reactions = &model.ReactionSet{Items: []model.Reaction{{SenderID: "x", Emoji: "👍"}}}
		}
	})
	m, err := b.SendText(context.Background(), dm, "hello")
	if err != nil {
		t.Fatal(err)
	}
	if m.Reactions == nil || len(m.Reactions.Items) != 1 || m.Status != model.StatusSent {
		t.Fatalf("result %+v", m)
	}
	evs := ofType(drain(b), model.EventNewMessage)
	if len(evs) != 1 || evs[0].Message.Reactions != m.Reactions {
		t.Fatalf("pending echo not enriched with the result's aux: %+v", evs)
	}
	if calls != 1 {
		t.Fatalf("enricher ran %d times", calls)
	}
}

// I1: enrichment runs after the sent image is cached, so a media enricher
// sees it ready in both the pending echo and the result.
func TestSendImageEnrichedAfterCache(t *testing.T) {
	b, fk := newPairedFake(t)
	fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: time.Now()}, nil
	}
	fk.upload = func(_ context.Context, data []byte, _ whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
		return whatsmeow.UploadResponse{URL: "https://mmg.example/u", DirectPath: "/u", MediaKey: []byte{9},
			FileEncSHA256: []byte{8}, FileSHA256: []byte{7}, FileLength: uint64(len(data))}, nil
	}
	withEnricher(t, "test-media", func(b *Backend, _ string, msgs []model.Message) {
		for i := range msgs {
			md := &model.Media{Mime: "image/png", State: model.MediaRemote}
			if img, err := b.st().Image(msgs[i].ID); err == nil {
				md = &model.Media{Mime: img.Mime, State: model.MediaReady, LocalPath: img.Path}
			}
			msgs[i].Media = md
		}
	})
	file := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(file, testPNG(t, 4, 3), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := b.Send(context.Background(), dm, Outgoing{Kind: OutImage, Path: file, Mime: "image/png"})
	if err != nil {
		t.Fatal(err)
	}
	if m.Media == nil || m.Media.State != model.MediaReady || m.Media.LocalPath == "" {
		t.Fatalf("result media %+v", m.Media)
	}
	evs := ofType(drain(b), model.EventNewMessage)
	if len(evs) != 1 || evs[0].Message.Media != m.Media {
		t.Fatalf("echo media %+v", evs)
	}
	if _, err := os.Stat(m.Media.LocalPath); err != nil {
		t.Fatalf("cached file: %v", err)
	}
}

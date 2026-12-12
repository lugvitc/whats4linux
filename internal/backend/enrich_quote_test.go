package backend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow/proto/waE2E"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

const ownPN = "777@s.whatsapp.net" // newPairedFake's account

func saveMsg(t *testing.T, b *Backend, m model.Message) {
	t.Helper()
	if m.Kind == 0 && m.Text == "" {
		m.Text = "x"
	}
	if m.At.IsZero() {
		m.At = t0
	}
	if err := b.st().SaveMessage(m); err != nil {
		t.Fatalf("SaveMessage %s: %v", m.ID, err)
	}
}

func saveMediaRow(t *testing.T, b *Backend, chat, id string, typ mtypes.MediaType, thumb []byte) {
	t.Helper()
	if err := b.st().SaveMedia(chat, id, store.Media{Type: int(typ), Mimetype: "image/jpeg", FileName: id + ".bin", Thumbnail: thumb}); err != nil {
		t.Fatal(err)
	}
}

// countSeam wraps a seam so a test can count its calls.
func countSeam[F any](t *testing.T, seam *F, wrap func(F, *atomic.Int32) F) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	orig := *seam
	*seam = wrap(orig, &n)
	t.Cleanup(func() { *seam = orig })
	return &n
}

type msgsByIDFn = func(*store.Store, string, []string) (map[string]model.Message, error)

func countMessagesByID(t *testing.T) *atomic.Int32 {
	return countSeam(t, &messagesByIDSeam, func(f msgsByIDFn, n *atomic.Int32) msgsByIDFn {
		return func(st *store.Store, c string, ids []string) (map[string]model.Message, error) {
			n.Add(1)
			return f(st, c, ids)
		}
	})
}

func TestQuoteEnricher(t *testing.T) {
	b, _ := newPairedFake(t)
	bold := []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 5}}
	saveMsg(t, b, model.Message{ID: "txt", ChatID: group, SenderID: "999@s.whatsapp.net", Kind: model.KindText,
		Text: "hello world", Entities: bold})
	saveMsg(t, b, model.Message{ID: "mine", ChatID: group, SenderID: ownPN, FromMe: true, Text: "my text"})
	saveMsg(t, b, model.Message{ID: "rev", ChatID: group, SenderID: "999@s.whatsapp.net", Text: "secret"})
	if err := b.st().MarkDeleted(group, "rev"); err != nil {
		t.Fatal(err)
	}
	// Media: cached thumbnail file, stored blob only, unavailable marker,
	// a document (no thumbnail), a video without any preview.
	for id, k := range map[string]model.MessageKind{"imgc": model.KindImage, "imgb": model.KindImage,
		"stk": model.KindSticker, "doc": model.KindDocument, "vid": model.KindVideo} {
		saveMsg(t, b, model.Message{ID: id, ChatID: group, SenderID: "999@s.whatsapp.net", Kind: k, FileName: id + ".bin"})
	}
	saveMediaRow(t, b, group, "imgc", mtypes.MediaTypeImage, []byte{1})
	saveMediaRow(t, b, group, "imgb", mtypes.MediaTypeImage, []byte{0xff, 0xd8, 0xff})
	saveMediaRow(t, b, group, "stk", mtypes.MediaTypeSticker, thumbnailUnavailable)
	saveMediaRow(t, b, group, "doc", mtypes.MediaTypeDocument, nil)
	saveMediaRow(t, b, group, "vid", mtypes.MediaTypeVideo, nil)
	cached := b.thumbCachePath(group, "imgc")
	if err := os.MkdirAll(filepath.Dir(cached), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cached, []byte("cached"), 0o600); err != nil {
		t.Fatal(err)
	}

	reply := func(id, to string) model.Message {
		return model.Message{ID: id, ChatID: group, SenderID: "555@s.whatsapp.net", ReplyToID: to, Text: "re"}
	}
	existing := &model.Quote{MessageID: "keep"}
	msgs := []model.Message{
		reply("r1", "txt"), reply("r2", "mine"), reply("r3", "rev"), reply("r4", "imgc"), reply("r5", "imgb"),
		reply("r6", "stk"), reply("r7", "doc"), reply("r8", "vid"), reply("r9", "txt"),
		{ID: "plain", ChatID: group, Text: "no reply"},
		{ID: "pin", ChatID: group, Kind: model.KindPinNotice, ReplyToID: "txt"},
		{ID: "del", ChatID: group, Kind: model.KindDeleted, Deleted: true, ReplyToID: "txt"},
		{ID: "has", ChatID: group, ReplyToID: "txt", Quote: existing},
		{ID: "own-missing", ChatID: group, ReplyToID: "gone", ReplyToSender: ownPN, ReplyToKind: model.KindImage, ReplyToText: "cap"},
		{ID: "lid-missing", ChatID: group, ReplyToID: "gone2", ReplyToSender: "778@lid"},
		{ID: "bare-missing", ChatID: group, ReplyToID: "gone3"},
	}
	calls := countMessagesByID(t)
	enrichQuotes(b, group, msgs)
	if calls.Load() != 1 {
		t.Fatalf("MessagesByID calls = %d", calls.Load())
	}
	q := func(i int) *model.Quote { return msgs[i].Quote }
	if g := q(0); g == nil || g.MessageID != "txt" || g.SenderID != "999@s.whatsapp.net" || g.FromMe || g.Missing ||
		g.Kind != model.KindText || g.Text != "hello world" || len(g.Entities) != 1 || g.ThumbPath != "" {
		t.Fatalf("text quote %+v", g)
	}
	if q(8) != q(0) {
		t.Fatal("two replies to one message should share the quote")
	}
	if g := q(1); g == nil || !g.FromMe || g.SenderID != ownPN {
		t.Fatalf("own quote %+v", g)
	}
	if g := q(2); g == nil || g.Kind != model.KindDeleted || g.Text != "" {
		t.Fatalf("revoked quote %+v", g)
	}
	if g := q(3); g == nil || g.ThumbPath != cached || g.Kind != model.KindImage || g.FileName != "imgc.bin" {
		t.Fatalf("cached thumb quote %+v", g)
	}
	if g := q(4); g == nil || g.ThumbPath != b.thumbCachePath(group, "imgb") {
		t.Fatalf("blob thumb quote %+v", g)
	} else if data, err := os.ReadFile(g.ThumbPath); err != nil || string(data) != "\xff\xd8\xff" {
		t.Fatalf("written thumb %q %v", data, err)
	}
	if g := q(5); g == nil || g.ThumbPath != "" || g.Kind != model.KindSticker {
		t.Fatalf("unavailable thumb quote %+v", g)
	}
	if g := q(6); g == nil || g.ThumbPath != "" || g.FileName != "doc.bin" {
		t.Fatalf("document quote %+v", g)
	}
	if g := q(7); g == nil || g.ThumbPath != "" || g.Kind != model.KindVideo {
		t.Fatalf("video without preview %+v", g)
	}
	if q(9) != nil || q(10) != nil || q(11) != nil {
		t.Fatal("non-replies, pin notices and deleted replies get no quote")
	}
	if q(12) != existing {
		t.Fatal("existing quote replaced")
	}
	if g := q(13); g == nil || !g.Missing || !g.FromMe || g.Kind != model.KindImage || g.Text != "cap" || g.MessageID != "gone" {
		t.Fatalf("own missing %+v", g)
	}
	if g := q(14); g == nil || !g.FromMe || g.SenderID != "778@lid" {
		t.Fatalf("own LID missing %+v", g)
	}
	if g := q(15); g == nil || !g.Missing || g.FromMe || g.SenderID != "" || g.Kind != model.KindText || g.Text != "" {
		t.Fatalf("missing without context %+v", g)
	}
	// Nothing to do: no query.
	enrichQuotes(b, group, []model.Message{{ID: "x", ChatID: group}})
	enrichQuotes(b, group, nil)
	if calls.Load() != 1 {
		t.Fatalf("calls without replies = %d", calls.Load())
	}
}

func TestQuoteMissingUsesReplyContext(t *testing.T) {
	b, _ := newPairedFake(t)
	// A reply to a message from before our history, quoting a video.
	live := replyTo("what is this", "ancient", "")
	live.ExtendedTextMessage.ContextInfo.QuotedMessage = &waE2E.Message{VideoMessage: &waE2E.VideoMessage{
		Caption: proto.String("holiday *2019*")}}
	live.ExtendedTextMessage.ContextInfo.Participant = proto.String("999@s.whatsapp.net")
	drain(b)
	b.handleEvent(msgEvent(dm, dm, "r", false, t0, live))
	// The live event carries the quote too.
	if evs := ofType(drain(b), model.EventNewMessage); len(evs) != 1 || evs[0].Message.Quote == nil || !evs[0].Message.Quote.Missing {
		t.Fatalf("live event %+v", evs)
	}
	msgs, err := b.FetchMessages(context.Background(), dm, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("messages %+v", msgs)
	}
	q := msgs[0].Quote
	if q == nil || !q.Missing || q.MessageID != "ancient" || q.Kind != model.KindVideo || q.Text != "holiday 2019" ||
		q.SenderID != "999@s.whatsapp.net" || q.FromMe {
		t.Fatalf("missing quote %+v", q)
	}
	// The original arrives later (history gap filled): the next page shows it.
	b.handleEvent(msgEvent(dm, "999@s.whatsapp.net", "ancient", false, t0.Add(-time.Hour), text("the original")))
	msgs, err = b.FetchMessages(context.Background(), dm, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		if m.ID == "r" && (m.Quote == nil || m.Quote.Missing || m.Quote.Text != "the original") {
			t.Fatalf("found quote %+v", m.Quote)
		}
	}
}

func TestQuoteEnricherErrors(t *testing.T) {
	b, _ := newPairedFake(t)
	lg := &recordLog{Logger: waLog.Noop}
	b.log = lg
	saveMsg(t, b, model.Message{ID: "img", ChatID: dm, SenderID: dm, Kind: model.KindImage})
	saveMediaRow(t, b, dm, "img", mtypes.MediaTypeImage, []byte{1, 2})

	orig := messagesByIDSeam
	messagesByIDSeam = func(*store.Store, string, []string) (map[string]model.Message, error) {
		return nil, errors.New("db down")
	}
	msgs := []model.Message{{ID: "r", ChatID: dm, ReplyToID: "img"}}
	enrichQuotes(b, dm, msgs)
	messagesByIDSeam = orig
	if msgs[0].Quote != nil || !strings.Contains(logged(lg), "enrich quotes") {
		t.Fatalf("store error: %+v %s", msgs[0].Quote, logged(lg))
	}

	origT := thumbnailsForSeam
	thumbnailsForSeam = func(*store.Store, string, []string) (map[string][]byte, error) {
		return nil, errors.New("thumbs down")
	}
	enrichQuotes(b, dm, msgs)
	thumbnailsForSeam = origT
	if msgs[0].Quote == nil || msgs[0].Quote.ThumbPath != "" || !strings.Contains(logged(lg), "quote thumbnails") {
		t.Fatalf("thumbnail error: %+v", msgs[0].Quote)
	}

	// Unwritable cache: the quote has no thumbnail, the failure is logged.
	b.paths.thumbs = filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(b.paths.thumbs, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	msgs[0].Quote = nil
	enrichQuotes(b, dm, msgs)
	if msgs[0].Quote == nil || msgs[0].Quote.ThumbPath != "" || !strings.Contains(logged(lg), "cache quote thumbnail") {
		t.Fatalf("unwritable cache: %+v", msgs[0].Quote)
	}

	// No store: nothing happens.
	nb := &Backend{}
	msgs[0].Quote = nil
	enrichQuotes(nb, dm, msgs)
	if msgs[0].Quote != nil {
		t.Fatal("quote without a store")
	}
}

func TestOwnJIDs(t *testing.T) {
	b, _ := newPairedFake(t)
	own := b.ownJIDs()
	if !own[ownPN] || !own["778@lid"] || len(own) != 2 {
		t.Fatalf("ownJIDs = %v", own)
	}
	nb, _ := newTestBackend(t) // unpaired
	if len(nb.ownJIDs()) != 0 {
		t.Fatalf("unpaired ownJIDs = %v", nb.ownJIDs())
	}
}

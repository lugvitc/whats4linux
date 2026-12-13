package backend

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

const (
	fwdB = "556@s.whatsapp.net"
	fwdC = "557@s.whatsapp.net"
	fwdD = "558@s.whatsapp.net"
	fwdE = "559@s.whatsapp.net"
	fwdF = "560@s.whatsapp.net"
)

// theirRow is a text message of actDM's peer.
func theirRow(id, text string) model.Message {
	return model.Message{ID: id, ChatID: actDM, SenderID: actDM, At: t0.Add(-time.Hour), Kind: model.KindText,
		Text: text, Status: model.StatusRead}
}

func TestForwardText(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	m := theirRow("t1", "hi @999 x")
	m.Entities = []model.Entity{{Type: textfmt.Mention, Offset: 3, Length: 4, Data: actPeer}, {Type: textfmt.Bold, Offset: 8, Length: 1}}
	seedRow(t, b, m)
	drain(b)
	out, err := b.ForwardMessage(context.Background(), actDM, "t1", []string{fwdB, actGroup})
	if err != nil {
		t.Fatal(err)
	}
	all := sends.all()
	if len(out) != 2 || len(all) != 2 || all[0].to.String() != fwdB || all[1].to.String() != actGroup {
		t.Fatalf("out %d sends %+v", len(out), all)
	}
	etm := all[0].msg.GetExtendedTextMessage()
	ci := etm.GetContextInfo()
	if etm.GetText() != "hi @999 *x*" || !ci.GetIsForwarded() || ci.GetForwardingScore() != 1 ||
		len(ci.GetMentionedJID()) != 1 || ci.GetMentionedJID()[0] != actPeer {
		t.Fatalf("forward %v", etm)
	}
	for _, s := range out {
		if !s.FromMe || !s.Forwarded || s.ForwardingScore != 1 || s.Text != "hi @999 x" || s.Status != model.StatusSent {
			t.Fatalf("result %+v", s)
		}
		stored, err := b.st().Message(s.ChatID, s.ID)
		if err != nil || !stored.Forwarded || stored.ForwardingScore != 1 {
			t.Fatalf("stored %+v %v", stored, err)
		}
	}
	news := 0
	for _, ev := range drain(b) {
		if ev.Type == model.EventNewMessage {
			news++
		}
	}
	if news != 2 {
		t.Fatalf("%d pending echoes", news)
	}
}

func TestForwardScore(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	ctx := context.Background()
	own := ownRow(actDM, "own", t0.Add(-time.Hour), "mine")
	seedRow(t, b, own)
	if _, err := b.ForwardMessage(ctx, actDM, "own", []string{fwdB}); err != nil {
		t.Fatal(err)
	}
	if s := sends.last(t); s.msg.GetConversation() != "mine" || s.msg.GetExtendedTextMessage() != nil {
		t.Fatalf("own original forwarded with a label: %v", s.msg)
	}
	fwd := theirRow("f3", "chain")
	fwd.Forwarded, fwd.ForwardingScore = true, 3
	seedRow(t, b, fwd)
	if out, err := b.ForwardMessage(ctx, actDM, "f3", []string{fwdB}); err != nil || out[0].ForwardingScore != 4 {
		t.Fatalf("score 3 -> %+v %v", out, err)
	}
	if ci := sends.last(t).msg.GetExtendedTextMessage().GetContextInfo(); ci.GetForwardingScore() != 4 {
		t.Fatalf("ci %v", ci)
	}
	ownFwd := ownRow(actDM, "ownfwd", t0.Add(-time.Hour), "again")
	ownFwd.Forwarded = true
	seedRow(t, b, ownFwd)
	if out, err := b.ForwardMessage(ctx, actDM, "ownfwd", []string{fwdB}); err != nil || out[0].ForwardingScore != 2 {
		t.Fatalf("own forward re-forwarded %+v %v", out, err)
	}
	// Forwarded many times: one chat at a time, and the label stays.
	many := theirRow("many", "viral")
	many.Forwarded, many.ForwardingScore = true, model.ForwardedManyScore
	seedRow(t, b, many)
	if _, err := b.ForwardMessage(ctx, actDM, "many", []string{fwdB, fwdC}); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("many to two: %v", err)
	}
	if out, err := b.ForwardMessage(ctx, actDM, "many", []string{fwdB}); err != nil || out[0].ForwardingScore != 6 {
		t.Fatalf("many to one %+v %v", out, err)
	}
}

func TestForwardMedia(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	m := theirRow("img", "a caption")
	m.Kind = model.KindImage
	seedRow(t, b, m)
	if err := b.st().SaveMedia(actDM, "img", store.Media{Type: int(mtypes.MediaTypeImage), URL: "https://mmg/x", DirectPath: "/v/x",
		Mimetype: "image/jpeg", MediaKey: []byte("key"), FileSHA256: []byte("sha"), FileEncSHA256: []byte("enc"),
		Width: 30, Height: 20, FileLength: 77, Thumbnail: []byte("thumb")}); err != nil {
		t.Fatal(err)
	}
	out, err := b.ForwardMessage(context.Background(), actDM, "img", []string{fwdB})
	if err != nil {
		t.Fatal(err)
	}
	img := sends.last(t).msg.GetImageMessage()
	if img == nil || string(img.GetMediaKey()) != "key" || img.GetDirectPath() != "/v/x" || img.GetCaption() != "a caption" ||
		!img.GetContextInfo().GetIsForwarded() || string(img.GetFileSHA256()) != "sha" {
		t.Fatalf("media forward %v", sends.last(t).msg)
	}
	if out[0].Kind != model.KindImage || out[0].Text != "a caption" {
		t.Fatalf("result %+v", out[0])
	}
	md, err := b.st().Media(fwdB, out[0].ID)
	if err != nil || string(md.MediaKey) != "key" || md.DirectPath != "/v/x" {
		t.Fatalf("stored media of the copy %+v %v", md, err)
	}
	// Media without its server reference cannot be forwarded.
	nokey := theirRow("nokey", "")
	nokey.Kind = model.KindVideo
	seedRow(t, b, nokey)
	if err := b.st().SaveMedia(actDM, "nokey", store.Media{Type: int(mtypes.MediaTypeVideo), DirectPath: "/v/y"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ForwardMessage(context.Background(), actDM, "nokey", []string{fwdB}); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("media without key: %v", err)
	}
	norow := theirRow("norow", "")
	norow.Kind = model.KindSticker
	seedRow(t, b, norow)
	if _, err := b.ForwardMessage(context.Background(), actDM, "norow", []string{fwdB}); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("media without row: %v", err)
	}
}

func TestForwardTargets(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	ctx := context.Background()
	seedRow(t, b, theirRow("t1", "x"))
	five := []string{fwdB, fwdC, fwdD, fwdE, fwdF}
	if out, err := b.ForwardMessage(ctx, actDM, "t1", five); err != nil || len(out) != 5 {
		t.Fatalf("five: %d %v", len(out), err)
	}
	cases := map[string][]string{
		"none":      nil,
		"six":       append(append([]string(nil), five...), "561@s.whatsapp.net"),
		"duplicate": {fwdB, fwdB},
		"dup lid":   {actPeer, "111@lid"},
		"malformed": {"not a jid"},
		"empty":     {""},
	}
	for name, ids := range cases {
		if _, err := b.ForwardMessage(ctx, actDM, "t1", ids); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, id := range map[string]string{"newsletter": "120363000000000001@newsletter", "broadcast": "status@broadcast"} {
		if _, err := b.ForwardMessage(ctx, actDM, "t1", []string{id}); !errors.Is(err, model.ErrNotAllowed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := len(sends.all()); n != 5 {
		t.Fatalf("%d sends", n)
	}
}

func TestForwardRejects(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	ctx := context.Background()
	rows := map[string]func(*model.Message){
		"deleted": func(m *model.Message) { m.Deleted = true },
		"notice":  func(m *model.Message) { m.Kind, m.Text = model.KindPinNotice, "" },
		"pending": func(m *model.Message) { m.FromMe, m.SenderID, m.Status = true, actOwn, model.StatusPending },
		"viewonce": func(m *model.Message) {
			m.Kind, m.ViewOnce = model.KindImage, true
		},
		"poll":        func(m *model.Message) { m.Kind = model.KindPoll },
		"contact":     func(m *model.Message) { m.Kind = model.KindContact },
		"location":    func(m *model.Message) { m.Kind = model.KindLocation },
		"unsupported": func(m *model.Message) { m.Kind = model.KindUnsupported },
		"blank":       func(m *model.Message) { m.Text = " " },
	}
	for id, f := range rows {
		m := theirRow(id, "t")
		f(&m)
		seedRow(t, b, m)
		if _, err := b.ForwardMessage(ctx, actDM, id, []string{fwdB}); !errors.Is(err, model.ErrNotAllowed) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if _, err := b.ForwardMessage(ctx, actDM, "missing", []string{fwdB}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	if _, err := b.ForwardMessage(ctx, actDM, "", []string{fwdB}); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("empty id: %v", err)
	}
	if _, err := b.ForwardMessage(ctx, "", "x", []string{fwdB}); !errors.Is(err, model.ErrInvalid) {
		t.Errorf("empty chat: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.ForwardMessage(cctx, actDM, "deleted", []string{fwdB}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	nb, _ := newTestBackend(t)
	if _, err := nb.ForwardMessage(ctx, actDM, "x", []string{fwdB}); err == nil {
		t.Error("forward without a session")
	}
	breakStore(t, b)
	if _, err := b.ForwardMessage(ctx, actDM, "x", []string{fwdB}); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Errorf("broken store: %v", err)
	}
}

func TestForwardPartialFailure(t *testing.T) {
	b, g, _, sends := newActionFake(t)
	seedRow(t, b, theirRow("t1", "x"))
	base := g.fakeWA.send
	g.fakeWA.send = func(ctx context.Context, to types.JID, msg *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		if to.String() == fwdC {
			return whatsmeow.SendResponse{}, errors.New("refused")
		}
		return base(ctx, to, msg, extra)
	}
	out, err := b.ForwardMessage(context.Background(), actDM, "t1", []string{fwdB, fwdC, fwdD})
	if err == nil || !strings.Contains(err.Error(), fwdC) || strings.Contains(err.Error(), fwdB) {
		t.Fatalf("err %v", err)
	}
	// Every stored copy is returned, the failed one as failed.
	if len(out) != 3 || out[0].ChatID != fwdB || out[1].ChatID != fwdC || out[2].ChatID != fwdD || len(sends.all()) != 2 ||
		out[0].Status != model.StatusSent || out[1].Status != model.StatusFailed || out[2].Status != model.StatusSent {
		t.Fatalf("out %+v sends %d", out, len(sends.all()))
	}
	msgs, _ := b.st().Messages(fwdC, 10, nil)
	if len(msgs) != 1 || msgs[0].Status != model.StatusFailed || msgs[0].ID != out[1].ID {
		t.Fatalf("failed copy %+v", msgs)
	}
}

// A complete failure still returns the copies it stored (as failed), so
// the UI does not offer to send them again.
func TestForwardCompleteFailureReturnsStoredCopies(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	seedRow(t, b, theirRow("t1", "x"))
	sends.fail(errors.New("refused"))
	out, err := b.ForwardMessage(context.Background(), actDM, "t1", []string{fwdB, fwdC})
	if err == nil || len(out) != 2 || out[0].Status != model.StatusFailed || out[1].Status != model.StatusFailed {
		t.Fatalf("out %+v err %v", out, err)
	}
	// A copy that could not be stored is not returned.
	breakStore(t, b)
	if out, err := b.ForwardMessage(context.Background(), actDM, "t1", []string{fwdB}); err == nil || len(out) != 0 {
		t.Fatalf("broken store: out %+v err %v", out, err)
	}
}

func TestForwardScoreHelper(t *testing.T) {
	cases := []struct {
		m    model.Message
		want int
	}{
		{model.Message{FromMe: true}, 0},
		{model.Message{}, 1},
		{model.Message{FromMe: true, Forwarded: true}, 2},
		{model.Message{Forwarded: true, ForwardingScore: 1}, 2},
		{model.Message{Forwarded: true, ForwardingScore: 127}, 128},
	}
	for _, c := range cases {
		if got := forwardScore(c.m); got != c.want {
			t.Errorf("%+v: %d", c.m, got)
		}
	}
}

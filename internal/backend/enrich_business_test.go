package backend

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

// bizCountQueries counts BusinessCardsFor batches for the rest of the test.
func bizCountQueries(t *testing.T) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	orig := cardsForSeam
	cardsForSeam = func(st *store.Store, chatID string, ids []string) (map[string]model.BusinessCard, error) {
		n.Add(1)
		return orig(st, chatID, ids)
	}
	t.Cleanup(func() { cardsForSeam = orig })
	return &n
}

func bizListMessage() *waE2E.Message {
	return &waE2E.Message{ListMessage: &waE2E.ListMessage{
		Title: proto.String("Choose"), Description: proto.String("Plans"), FooterText: proto.String("Acme"),
		Sections: []*waE2E.ListMessage_Section{{Title: proto.String("Plans"), Rows: []*waE2E.ListMessage_Row{
			{RowID: proto.String("plan-42"), Title: proto.String("Annual"), Description: proto.String("save")},
		}}},
	}}
}

func TestSaveNewStoresCard(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(dm, dm, "card1", false, t0, bizListMessage()))
	card, err := b.st().BusinessCard(dm, "card1")
	if err != nil || card.Format != model.CardList || card.Footer != "Acme" || len(card.Actions) != 1 ||
		card.Actions[0].ID != "plan-42" {
		t.Fatalf("stored card %+v %v", card, err)
	}
	evs := ofType(drain(b), model.EventNewMessage)
	if len(evs) != 1 || evs[0].Message.Card == nil || !evs[0].Message.Card.Equal(&card) || evs[0].Message.Text != "Choose\nPlans" {
		t.Fatalf("published %+v", evs)
	}
	// Paging attaches it again (FetchMessages enriches).
	page, err := b.FetchMessages(context.Background(), dm, 10, nil)
	if err != nil || len(page) != 1 || page[0].Card == nil || page[0].Card.Actions[0].Label != "Annual" {
		t.Fatalf("page %+v %v", page, err)
	}
	// A header image card stores its media too.
	b.handleEvent(msgEvent(dm, dm, "card2", false, t0.Add(1), &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
		Header: &waE2E.InteractiveMessage_Header{Media: &waE2E.InteractiveMessage_Header_ImageMessage{ImageMessage: &waE2E.ImageMessage{
			DirectPath: proto.String("/v/i"), Width: proto.Uint32(640), Height: proto.Uint32(480)}}},
		Body:               &waE2E.InteractiveMessage_Body{Text: proto.String("Pick")},
		InteractiveMessage: nativeFlow(flowButton("quick_reply", `{"display_text":"Go","id":"go"}`)),
	}}))
	if md, err := b.st().Media(dm, "card2"); err != nil || md.Width != 640 || md.DirectPath != "/v/i" {
		t.Fatalf("header media %+v %v", md, err)
	}
	if c, err := b.st().BusinessCard(dm, "card2"); err != nil || c.Actions[0].Flow != model.FlowQuickReply {
		t.Fatalf("card2 %+v %v", c, err)
	}
	// A revoke hides the card; an edit drops it.
	b.handleEvent(msgEvent(dm, dm, "rv", false, t0.Add(2), &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: mkey("card1")}}))
	b.handleEvent(msgEvent(dm, dm, "ed", false, t0.Add(3), &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: mkey("card2"), EditedMessage: text("plain")}}))
	if cards, err := b.st().BusinessCardsFor(dm, []string{"card1", "card2"}); err != nil || len(cards) != 0 {
		t.Fatalf("cards after revoke/edit %+v %v", cards, err)
	}
	page, _ = b.FetchMessages(context.Background(), dm, 10, nil)
	for _, m := range page {
		if m.Card != nil {
			t.Fatalf("card on %s after revoke/edit", m.ID)
		}
	}
}

// An edit by someone else (wrong sender) is ignored: the card stays.
func TestEditFromOtherSenderKeepsCard(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(group, dm, "card1", false, t0, bizListMessage()))
	b.handleEvent(msgEvent(group, "777@s.whatsapp.net", "ed", false, t0.Add(1), &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: mkey("card1"), EditedMessage: text("hijack")}}))
	if _, err := b.st().BusinessCard(group, "card1"); err != nil {
		t.Fatalf("card dropped by a foreign edit: %v", err)
	}
	if m := mustMsg(t, b, group, "card1"); m.Text != "Choose\nPlans" || m.Edited {
		t.Fatalf("foreign edit applied %+v", m)
	}
}

func TestHistoryCardStored(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT.Enum(),
		Conversations: []*waHistorySync.Conversation{{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{
			webMsg("h1", dm, false, t0.Unix(), &waE2E.Message{ViewOnceMessage: fp(bizListMessage())}),
		}}},
	}})
	if c, err := b.st().BusinessCard(dm, "h1"); err != nil || c.Format != model.CardList {
		t.Fatalf("history card %+v %v", c, err)
	}
	if len(ofType(drain(b), model.EventNewMessage)) != 0 {
		t.Fatal("history published a message")
	}
}

func TestEnrichCardsOneQuery(t *testing.T) {
	b, _ := newTestBackend(t)
	for i, id := range []string{"c1", "c2", "plain"} {
		m := bizListMessage()
		if id == "plain" {
			m = text("hello")
		}
		b.handleEvent(msgEvent(dm, dm, id, false, t0.Add(time.Duration(i)*time.Second), m))
	}
	drain(b)
	n := bizCountQueries(t)
	kept := &model.BusinessCard{Format: model.CardButtons}
	msgs := []model.Message{
		{ID: "c1", ChatID: dm},
		{ID: "plain", ChatID: dm},
		{ID: "c2", ChatID: dm, Card: kept},
		{ID: "unknown", ChatID: dm},
	}
	enrichCards(b, dm, msgs)
	if got := n.Load(); got != 1 {
		t.Fatalf("%d queries, want 1", got)
	}
	if msgs[0].Card == nil || msgs[0].Card.Actions[0].ID != "plan-42" || msgs[1].Card != nil || msgs[2].Card != kept || msgs[3].Card != nil {
		t.Fatalf("enriched %+v", msgs)
	}
	// Nothing to look up: no query.
	enrichCards(b, dm, []model.Message{{ID: "c1", Card: kept}, {ID: "x", Deleted: true}, {ID: "y", Kind: model.KindDeleted}})
	enrichCards(b, dm, nil)
	if got := n.Load(); got != 1 {
		t.Fatalf("%d queries after no-op batches", got)
	}
	// A store error leaves every card nil.
	breakStore(t, b)
	fresh := []model.Message{{ID: "c1", ChatID: dm}}
	enrichCards(b, dm, fresh)
	if fresh[0].Card != nil {
		t.Fatal("card attached despite a store error")
	}
}

func TestEnrichSkipsDeleted(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(dm, dm, "c1", false, t0, bizListMessage()))
	drain(b)
	msgs := []model.Message{{ID: "c1", ChatID: dm, Deleted: true}, {ID: "c1", ChatID: dm, Kind: model.KindDeleted}}
	enrichCards(b, dm, msgs)
	if msgs[0].Card != nil || msgs[1].Card != nil {
		t.Fatal("deleted message got a card")
	}
	// Without a store (logged out) nothing happens.
	nb := &Backend{}
	nb.sess.Store(&session{})
	enrichCards(nb, dm, []model.Message{{ID: "c1"}})
}

func TestEnrichCardsRegistered(t *testing.T) {
	enrichMu.RLock()
	defer enrichMu.RUnlock()
	if enrichers["business"] == nil {
		t.Fatal("business enricher not registered")
	}
}

// bizLog records every log line (all levels).
type bizLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *bizLog) add(f string, a ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(f, a...))
}
func (l *bizLog) Debugf(f string, a ...any) { l.add(f, a...) }
func (l *bizLog) Infof(f string, a ...any)  { l.add(f, a...) }
func (l *bizLog) Warnf(f string, a ...any)  { l.add(f, a...) }
func (l *bizLog) Errorf(f string, a ...any) { l.add(f, a...) }
func (l *bizLog) Sub(string) waLog.Logger   { return l }
func (l *bizLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// Logs never carry card content (labels, IDs, URLs, body), also when
// saving fails.
func TestCardLogsNoContent(t *testing.T) {
	b, _ := newTestBackend(t)
	logs := &bizLog{}
	b.log = logs
	b.handleEvent(msgEvent(dm, dm, "c1", false, t0, bizListMessage()))
	b.handleEvent(msgEvent(group, "777@s.whatsapp.net", "ed", false, t0.Add(1), &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: mkey("c1"), EditedMessage: bizListMessage()}}))
	c := convert(info(dm, dm, false), bizListMessage(), testCanon)
	c.msg.ID = "c2"
	breakStore(t, b)
	b.saveNew(c, true)
	enrichCards(b, dm, []model.Message{{ID: "c1"}})
	if len(logs.lines) == 0 {
		t.Fatal("nothing logged: the test does not exercise the failure paths")
	}
	for _, secret := range []string{"Choose", "Plans", "Annual", "plan-42", "Acme", "save"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("log leaks %q: %s", secret, logs.String())
		}
	}
}

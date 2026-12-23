package gtkui

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// forwardBackend is a message-actions backend that forwards.
type forwardBackend struct{ menuActionsBackend }

func (forwardBackend) ForwardMessage(context.Context, string, string, []string) ([]model.Message, error) {
	return nil, nil
}

func TestForwardTargetChats(t *testing.T) {
	all := []model.Chat{
		{ID: "a@s.whatsapp.net", Name: "Alice", Kind: model.ChatDirect},
		{ID: "g@g.us", Name: "Group", Kind: model.ChatGroup},
		{ID: "n@newsletter", Name: "News", Kind: model.ChatNewsletter},
		{ID: "status@broadcast", Kind: model.ChatBroadcast},
		{ID: "c@g.us", Name: "Community", Kind: model.ChatCommunity},
		{ID: "", Kind: model.ChatDirect},
	}
	got := forwardTargetChats(all)
	if len(got) != 2 || got[0].ID != "a@s.whatsapp.net" || got[1].ID != "g@g.us" {
		t.Fatalf("targets %+v", got)
	}
	cases := map[string][]string{
		"":       {"a@s.whatsapp.net", "g@g.us"},
		"  ali ": {"a@s.whatsapp.net"},
		"GROUP":  {"g@g.us"},
		"zzz":    nil,
	}
	for q, want := range cases {
		var ids []string
		for _, c := range filterForwardChats(got, q) {
			ids = append(ids, c.ID)
		}
		if fmt.Sprint(ids) != fmt.Sprint(want) {
			t.Errorf("%q: %v", q, ids)
		}
	}
	num := []model.Chat{{ID: "919800030001@s.whatsapp.net", Kind: model.ChatDirect}}
	if len(filterForwardChats(num, "+9198000")) != 1 || len(filterForwardChats(num, "+")) != 0 {
		t.Fatal("number search")
	}
	if forwardChatName(model.Chat{ID: "919800030001@s.whatsapp.net"}) == "" || forwardChatName(model.Chat{Name: "N"}) != "N" {
		t.Fatal("names")
	}
}

func TestForwardErrorTextAndLabels(t *testing.T) {
	cases := map[error]string{
		fmt.Errorf("x: %w", model.ErrOffline):    "Couldn't forward the message. Check your connection.",
		fmt.Errorf("x: %w", model.ErrNotAllowed): "This message can't be forwarded",
		fmt.Errorf("x: %w", model.ErrExpired):    "Media expired",
		fmt.Errorf("x: %w", model.ErrTooLarge):   "File too large to forward",
		errors.New("boom"):                       "Couldn't forward the message",
	}
	for err, want := range cases {
		if got := forwardErrorText(err); got != want {
			t.Errorf("%v: %q", err, got)
		}
	}
	for in, want := range map[string]string{"": "", "Forwarded": "Forwarded", "Forwarded many times": "Forwarded many times", "x": "x"} {
		if got := forwardedText(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestForwardVisible(t *testing.T) {
	now := menuT0
	m := model.Message{ID: "1", ChatID: "c", Kind: model.KindText, Text: "hi", Status: model.StatusRead, At: menuT0}
	h, _ := menuHost(menuActionsBackend{}, &now)
	if forwardVisible(MessageActionCtx{Host: h, Msg: m}) || forwarderOf(nil) != nil {
		t.Fatal("forward without a forwarder")
	}
	h2, _ := menuHost(forwardBackend{}, &now)
	if !forwardVisible(MessageActionCtx{Host: h2, Msg: m}) {
		t.Fatal("forward hidden")
	}
	m.Kind = model.KindPoll
	if forwardVisible(MessageActionCtx{Host: h2, Msg: m}) {
		t.Fatal("poll forwardable")
	}
	if openForwardDialog(nil, model.Chat{ID: "c"}, m) != nil || openForwardDialog(h, model.Chat{ID: "c"}, m) != nil {
		t.Fatal("dialog without host or forwarder")
	}
}

type recordingRetry struct {
	retried, forwarded []string
}

func (r *recordingRetry) ForwardMessage(_ context.Context, _ string, _ string, to []string) ([]model.Message, error) {
	r.forwarded = append(r.forwarded, to...)
	return nil, nil
}
func (r *recordingRetry) RetryMessage(_ context.Context, chat, id string) error {
	r.retried = append(r.retried, chat+"/"+id)
	return nil
}

func TestForwardRetryFailedDestinationsOnly(t *testing.T) {
	d := &forwardDialog{selected: []string{"ok", "failed", "unattempted"}, all: []model.Chat{{ID: "ok"}, {ID: "failed"}, {ID: "unattempted"}}}
	if !d.keepFailures([]model.Message{{ChatID: "ok", ID: "sent", Status: model.StatusSent}, {ChatID: "failed", ID: "reuse", Status: model.StatusFailed}}) {
		t.Fatal("lost failures")
	}
	if len(d.all) != 2 || len(d.selected) != 2 {
		t.Fatal("successful chat still selected")
	}
	svc := new(recordingRetry)
	if _, err := forwardSelected(context.Background(), svc, "origin", "original", d.selected, d.retryIDs); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(svc.retried) != "[failed/reuse]" || fmt.Sprint(svc.forwarded) != "[unattempted]" {
		t.Fatalf("duplicate or missing copies %+v", svc)
	}
}

func TestForwardDoesNotRetryUnconfirmedCopy(t *testing.T) {
	d := &forwardDialog{selected: []string{"unknown", "failed"}, all: []model.Chat{{ID: "unknown"}, {ID: "failed"}}}
	if !d.keepFailures([]model.Message{{ChatID: "unknown", ID: "maybe", Status: model.StatusUnconfirmed}, {ChatID: "failed", ID: "retry", Status: model.StatusFailed}}) {
		t.Fatal("lost failed copy")
	}
	if fmt.Sprint(d.selected) != "[failed]" || d.retryIDs["unknown"] != "" {
		t.Fatalf("unconfirmed copy selected for retry: %v", d.selected)
	}
}

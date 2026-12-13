package fake

import (
	"context"
	"errors"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestFakeForward(t *testing.T) {
	b := newMB(t, "m3")
	drain(b)
	src := msgOf(t, b, M3DirectID, M3MsgQuoteTarget)
	out, err := b.ForwardMessage(bg, M3DirectID, M3MsgQuoteTarget, []string{M3GroupID, M3MarkedUnreadID})
	if err != nil || len(out) != 2 {
		t.Fatalf("%d %v", len(out), err)
	}
	for i, to := range []string{M3GroupID, M3MarkedUnreadID} {
		m := out[i]
		if m.ChatID != to || !m.FromMe || !m.Forwarded || m.ForwardingScore != 1 || m.Text != src.Text || m.Kind != src.Kind {
			t.Fatalf("copy %d %+v", i, m)
		}
		if got := msgOf(t, b, to, m.ID); got.ID != m.ID {
			t.Fatalf("copy %d not stored", i)
		}
	}
	ev := waitFor(t, b, isType(model.EventNewMessage))
	if ev.Message == nil || !ev.Message.Forwarded {
		t.Fatalf("echo %+v", ev)
	}
	// Our own original: no label; a forward of it again: score 2.
	own, err := b.ForwardMessage(bg, M3DirectID, M3MsgOwnRecent, []string{M3GroupID})
	if err != nil || own[0].Forwarded || own[0].ForwardingScore != 0 {
		t.Fatalf("own %+v %v", own, err)
	}
	b.mu.Lock()
	j, _ := b.msgIndexLocked(M3GroupID, out[0].ID)
	b.msgs[M3GroupID][j].Status = model.StatusSent // acknowledged (pending copies cannot be forwarded)
	b.mu.Unlock()
	if _, err := b.ForwardMessage(bg, M3GroupID, own[0].ID, []string{M3DirectID}); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("pending copy forwarded: %v", err)
	}
	again, err := b.ForwardMessage(bg, M3GroupID, out[0].ID, []string{M3DirectID})
	if err != nil || again[0].ForwardingScore != 2 {
		t.Fatalf("again %+v %v", again, err)
	}
}

func TestFakeForwardLimits(t *testing.T) {
	b := newMB(t, "m3")
	ids := func(n int) []string {
		var out []string
		for _, c := range []string{M3GroupID, M3MarkedUnreadID, M3DirectID} {
			out = append(out, c)
		}
		b.mu.Lock()
		for id, c := range b.chats {
			if len(out) >= n {
				break
			}
			if (c.Kind == model.ChatDirect || c.Kind == model.ChatGroup) && id != M3GroupID && id != M3MarkedUnreadID && id != M3DirectID {
				out = append(out, id)
			}
		}
		b.mu.Unlock()
		return out[:n]
	}
	if _, err := b.ForwardMessage(bg, M3DirectID, M3MsgQuoteTarget, nil); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("zero: %v", err)
	}
	if out, err := b.ForwardMessage(bg, M3DirectID, M3MsgQuoteTarget, ids(5)); err != nil || len(out) != 5 {
		t.Fatalf("five: %d %v", len(out), err)
	}
	if _, err := b.ForwardMessage(bg, M3DirectID, M3MsgQuoteTarget, ids(6)); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("six: %v", err)
	}
	if _, err := b.ForwardMessage(bg, M3DirectID, M3MsgQuoteTarget, []string{M3GroupID, M3GroupID}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("dup: %v", err)
	}
	if _, err := b.ForwardMessage(bg, M3GroupID, M3MsgPinNotice, []string{M3DirectID}); err == nil {
		t.Fatal("notice forwarded")
	}
	if _, err := b.ForwardMessage(bg, M3DirectID, "missing", []string{M3GroupID}); err == nil {
		t.Fatal("missing forwarded")
	}
	if _, err := b.ForwardMessage(bg, M3DirectID, M3MsgQuoteTarget, []string{"nobody@s.whatsapp.net"}); err == nil {
		t.Fatal("unknown target")
	}
	// Forwarded many times: one chat at a time.
	b.mu.Lock()
	i, _ := b.msgIndexLocked(M3DirectID, M3MsgQuoteTarget)
	b.msgs[M3DirectID][i].Forwarded, b.msgs[M3DirectID][i].ForwardingScore = true, model.ForwardedManyScore
	b.mu.Unlock()
	if _, err := b.ForwardMessage(bg, M3DirectID, M3MsgQuoteTarget, ids(2)); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("many to two: %v", err)
	}
	if out, err := b.ForwardMessage(bg, M3DirectID, M3MsgQuoteTarget, ids(1)); err != nil || out[0].ForwardingScore != 6 {
		t.Fatalf("many to one %+v %v", out, err)
	}
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if _, err := b.ForwardMessage(ctx, M3DirectID, M3MsgQuoteTarget, ids(1)); err == nil {
		t.Fatal("cancelled")
	}
}

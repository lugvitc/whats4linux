package gtkui

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/notify"
)

// toastRecorder is a notify.Toaster that records what it is asked.
type toastRecorder struct {
	mu        sync.Mutex
	shown     []notify.Options
	withdrawn []string
	closed    bool
	handler   func(notify.Action)
}

func (r *toastRecorder) SetHandler(h func(notify.Action)) { r.handler = h }

func (r *toastRecorder) Show(o notify.Options) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.shown = append(r.shown, o)
}

func (r *toastRecorder) Withdraw(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.withdrawn = append(r.withdrawn, id)
}

func (r *toastRecorder) Close() { r.closed = true }

// toastGroups is a backend of which only GroupDetails works.
type toastGroups struct {
	model.Backend
	model.GroupService
	info model.GroupInfo
	err  error
	wait bool // until the lookup's context ends
}

func (b toastGroups) GroupDetails(ctx context.Context, _ string) (model.GroupInfo, error) {
	if b.wait {
		<-ctx.Done()
		return model.GroupInfo{}, ctx.Err()
	}
	return b.info, b.err
}

func TestToastReplyable(t *testing.T) {
	const group, direct = "g@g.us", "a@s.whatsapp.net"
	member := model.GroupInfo{SelfIsMember: true}
	announce := model.GroupInfo{SelfIsMember: true, Announce: true}
	admin := model.GroupInfo{SelfIsMember: true, Announce: true, SelfIsAdmin: true}
	for _, c := range []struct {
		name    string
		b       model.Backend
		chat    string
		message string
		want    bool
	}{
		{"direct chat", toastGroups{err: errors.New("asked about a contact")}, direct, "m", true},
		{"notice without a message", toastGroups{}, direct, "", false},
		{"group", toastGroups{info: member}, group, "m", true},
		{"announcement group", toastGroups{info: announce}, group, "m", false},
		{"announcement group, admin", toastGroups{info: admin}, group, "m", true},
		{"left group", toastGroups{}, group, "m", false},
		{"group gone", toastGroups{err: model.ErrNotFound}, group, "m", false},
		{"lookup failed", toastGroups{info: announce, err: errors.New("offline")}, group, "m", true},
		{"no group service", struct{ model.Backend }{}, group, "m", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := &ui{ctx: context.Background(), b: c.b}
			if got := u.toastReplyable(model.Notification{ChatID: c.chat, MessageID: c.message}); got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := toastSendLock(ctx, toastGroups{wait: true}, group); r != lockNone {
		t.Fatalf("lookup without an answer: %v", r)
	}
}

func TestSendToast(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &toastRecorder{}
	u := &ui{ctx: ctx, logouts: 1, toasts: r, toastSession: "s"}
	n := model.Notification{ChatID: "a@s.whatsapp.net", MessageID: "m", Title: "Ev\u202eil", Body: "<b>1\n2</b>"}
	u.sendToast(n, "", true, 0)
	if len(r.shown) != 0 || u.notified != nil {
		t.Fatal("toast of the account that logged out")
	}
	u.sendToast(n, "/a.jpg", true, 1)
	want := notify.Options{ID: "chat:a@s.whatsapp.net", Session: "s", Title: "Evil", Body: "<b>1 2</b>",
		AvatarPath: "/a.jpg", ChatID: n.ChatID, MessageID: "m", Reply: true}
	if !slices.Equal(r.shown, []notify.Options{want}) || u.notified[n.ChatID] != "m" {
		t.Fatalf("shown %+v notified %v", r.shown, u.notified)
	}
	// Stale: withdrawn once, on the toaster (u.app is nil).
	read := model.Event{Type: model.EventChatUpdate, Chat: &model.Chat{ID: n.ChatID}}
	u.withdrawStale(read)
	u.withdrawStale(read)
	if !slices.Equal(r.withdrawn, []string{want.ID}) || len(u.notified) != 0 {
		t.Fatalf("withdrawn %q notified %v", r.withdrawn, u.notified)
	}
	u.withdrawAllNotifications()
	if !r.closed || u.notified != nil {
		t.Fatal("toasts left on quit")
	}
	cancel()
	u.sendToast(n, "", true, 1)
	if len(r.shown) != 1 {
		t.Fatal("toast after shutdown")
	}
}

// Without native toasts nothing changes for GNotification.
func TestNoToaster(t *testing.T) {
	u := &ui{}
	u.installToastActions()
	if u.toastSession != "" {
		t.Fatal("a session without toasts")
	}
}

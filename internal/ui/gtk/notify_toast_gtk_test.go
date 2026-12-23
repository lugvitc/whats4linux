// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"bytes"
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/notify"
)

// toastBackend records replies and what is marked read.
type toastBackend struct {
	*extBackend
	tmu   sync.Mutex
	sent  []string // "chat text"
	read  []string // "chat id,id"
	reply func(chatID, text string) (model.Message, error)
	info  model.GroupInfo
}

func (b *toastBackend) SendText(_ context.Context, chatID, text string) (model.Message, error) {
	b.tmu.Lock()
	defer b.tmu.Unlock()
	b.sent = append(b.sent, chatID+" "+text)
	return b.reply(chatID, text)
}

func (b *toastBackend) MarkRead(_ context.Context, chatID string, ids []string) error {
	b.tmu.Lock()
	defer b.tmu.Unlock()
	b.read = append(b.read, chatID+" "+strings.Join(ids, ","))
	return errors.New("offline " + chatID) // must not reach the log
}

func (b *toastBackend) GroupDetails(context.Context, string) (model.GroupInfo, error) {
	b.tmu.Lock()
	defer b.tmu.Unlock()
	return b.info, nil
}

func (b *toastBackend) LeaveGroup(context.Context, string) error { return nil }

func (b *toastBackend) calls() (sent, read []string) {
	b.tmu.Lock()
	defer b.tmu.Unlock()
	return slices.Clone(b.sent), slices.Clone(b.read)
}

func (r *toastRecorder) list() (shown []notify.Options, withdrawn []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.shown), slices.Clone(r.withdrawn)
}

// installToastRecorder gives the next UI native toasts.
func installToastRecorder(t *testing.T) *toastRecorder {
	t.Helper()
	r := &toastRecorder{}
	prev := newToaster
	t.Cleanup(func() { newToaster = prev })
	newToaster = func() notify.Toaster { return r }
	return r
}

func toastNote(chat, id string) model.Event {
	return model.Event{Type: model.EventNotify, ChatID: chat, Notification: &model.Notification{ChatID: chat, MessageID: id, Title: "T", Body: "B"}}
}

func TestToastReplies(t *testing.T) {
	const alice, bob, group = "alice@s.whatsapp.net", "bob@s.whatsapp.net", "grp@g.us"
	isolateExtensions(t)
	s := callTestInstall(t) // the window-active seam
	r := installToastRecorder(t)
	gnotes := prefTestSent(t)
	var logged bytes.Buffer
	prevLog := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(prevLog) })

	stored := func(st model.MessageStatus) func(string, string) (model.Message, error) {
		return func(chat, text string) (model.Message, error) {
			m := model.Message{ID: "own", ChatID: chat, FromMe: true, Text: text, Status: st}
			if st == model.StatusSent {
				return m, nil
			}
			return m, errors.New("send to " + chat + ": " + text)
		}
	}
	refused := func(string, string) (model.Message, error) { return model.Message{}, model.ErrNotAllowed }
	b := &toastBackend{extBackend: newExtBackend(), reply: stored(model.StatusSent)}
	setReply := func(f func(string, string) (model.Message, error)) {
		b.tmu.Lock()
		defer b.tmu.Unlock()
		b.reply = f
	}
	var session string
	reply := func(chat, id, text string) {
		go r.handler(notify.Action{Kind: notify.Reply, Session: session, ChatID: chat, MessageID: id, Text: text})
	}
	inApp := func(u *ui, want string) bool {
		return u.toastBox.RevealChild() && u.toastLabel.Text() == want
	}
	clearInApp := func(u *ui) { u.toastBox.SetRevealChild(false) }

	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"notify", func(u *ui) bool { b.events <- toastNote(alice, "m1"); return true }},
		uiStep{"toast instead of GNotification", func(u *ui) bool {
			shown, _ := r.list()
			if len(shown) == 0 {
				return false
			}
			session = u.toastSession
			want := notify.Options{ID: "chat:" + alice, Session: session, Title: "T", Body: "B", ChatID: alice, MessageID: "m1", Reply: true}
			if !slices.Equal(shown, []notify.Options{want}) || session == "" || len(*gnotes) != 0 {
				failf("shown %+v, GNotifications %v", shown, *gnotes)
			}
			reply(alice, "m1", "on my way")
			return true
		}},
		uiStep{"sent and marked read, nothing opened", func(u *ui) bool {
			sent, read := b.calls()
			if len(read) == 0 {
				return false
			}
			if !slices.Equal(sent, []string{alice + " on my way"}) || !slices.Equal(read, []string{alice + " m1"}) || u.chatView.ChatID() != "" {
				failf("sent %q read %q open %q", sent, read, u.chatView.ChatID())
			}
			setReply(stored(model.StatusFailed))
			reply(bob, "m2", "stored")
			return true
		}},
		uiStep{"a failed message in the background is announced", func(u *ui) bool {
			shown, _ := r.list()
			if len(shown) != 2 {
				return false
			}
			want := notify.Options{ID: "chat:" + bob, Session: session, Title: "Message not sent", Body: "Bob", ChatID: bob, MessageID: "own"}
			if _, read := b.calls(); shown[1] != want || u.notified[bob] != "own" || len(read) != 1 {
				failf("shown %+v read %q", shown[1], read)
			}
			setReply(stored(model.StatusUnconfirmed))
			reply(bob, "m2", "unsure")
			return true
		}},
		uiStep{"unconfirmed", func(u *ui) bool {
			shown, _ := r.list()
			if len(shown) != 3 {
				return false
			}
			if shown[2].Title != "Delivery unconfirmed" {
				failf("shown %+v", shown[2])
			}
			s.active = true
			setReply(stored(model.StatusFailed))
			reply(bob, "m2", "seen")
			return true
		}},
		uiStep{"in the window when that is in front", func(u *ui) bool {
			if !inApp(u, "Message not sent") {
				return false
			}
			if shown, _ := r.list(); len(shown) != 3 {
				failf("also shown %+v", shown[3:])
			}
			clearInApp(u)
			s.active = false
			setReply(refused)
			u.window.SetVisible(false)
			reply(bob, "m2", "refused text")
			return true
		}},
		uiStep{"a refused reply opens its chat with the text", func(u *ui) bool {
			if !inApp(u, "Message not sent") {
				return false
			}
			if !u.window.Visible() || u.chatView.ChatID() != bob || u.chatView.input.text() != "refused text" {
				failf("visible %v open %q composer %q", u.window.Visible(), u.chatView.ChatID(), u.chatView.input.text())
			}
			if _, withdrawn := r.list(); !slices.Contains(withdrawn, "chat:"+bob) {
				failf("opening the chat withdrew %q", withdrawn)
			}
			clearInApp(u)
			b.tmu.Lock()
			b.sent, b.info = nil, model.GroupInfo{SelfIsMember: true, Announce: true}
			b.tmu.Unlock()
			b.events <- toastNote(group, "g1")
			return true
		}},
		uiStep{"no reply where only admins send", func(u *ui) bool {
			shown, _ := r.list()
			if len(shown) != 4 {
				return false
			}
			if shown[3].Reply || shown[3].ChatID != group {
				failf("shown %+v", shown[3])
			}
			reply(group, "g1", "shown before the group was locked")
			return true
		}},
		uiStep{"nor is one sent there", func(u *ui) bool {
			if !inApp(u, "Message not sent") {
				return false
			}
			if sent, _ := b.calls(); len(sent) != 0 || u.chatView.ChatID() != group {
				failf("sent %q open %q", sent, u.chatView.ChatID())
			}
			clearInApp(u)
			session = "an earlier run"
			reply(alice, "m1", "late")
			return true
		}},
		uiStep{"a toast of another session does not send", func(u *ui) bool {
			if !inApp(u, "Message not sent") {
				return false
			}
			if sent, _ := b.calls(); len(sent) != 0 || u.chatView.ChatID() != alice || u.chatView.input.text() != "late" {
				failf("sent %q open %q composer %q", sent, u.chatView.ChatID(), u.chatView.input.text())
			}
			clearInApp(u)
			go r.handler(notify.Action{Kind: notify.Open, ChatID: bob})
			return true
		}},
		uiStep{"open", func(u *ui) bool { return u.chatView.ChatID() == bob }},
		uiStep{"logout", func(u *ui) bool {
			session = u.toastSession
			b.events <- toastNote(alice, "m3")
			return true
		}},
		uiStep{"logged out", func(u *ui) bool {
			if u.notified[alice] != "m3" {
				return false
			}
			b.events <- model.Event{Type: model.EventLoggedOut}
			return true
		}},
		uiStep{"nothing of the old account is left or answerable", func(u *ui) bool {
			if u.logouts == 0 {
				return false
			}
			_, withdrawn := r.list()
			if !slices.Contains(withdrawn, "chat:"+alice) || len(u.notified) != 0 || u.toastSession == session {
				failf("withdrawn %q notified %v", withdrawn, u.notified)
			}
			// The outcome of a send the logout overtook.
			u.toastReplyFailed(notify.Action{Session: session, ChatID: alice, Text: "x"}, model.Message{})
			if u.toastBox.RevealChild() {
				failf("failure of the old account shown")
			}
			return true
		}},
	)...)
	if !r.closed {
		t.Error("the toaster was not closed on quit")
	}
	if len(*gnotes) != 0 {
		t.Errorf("GNotifications sent: %v", *gnotes)
	}
	for _, private := range []string{alice, bob, group, "on my way", "stored", "refused text"} {
		if strings.Contains(logged.String(), private) {
			t.Errorf("the log holds %q:\n%s", private, logged.String())
		}
	}
}

func TestToastCalls(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	r := installToastRecorder(t)
	b := newCallTestBackend()
	press := func(u *ui, k notify.Kind, id string) {
		r.handler(notify.Action{Kind: k, Session: u.toastSession, ChatID: callTestAlice, CallID: id})
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"ring", func(u *ui) bool { b.emit(callTestRinging("c1", callTestAlice)); return true }},
		uiStep{"toast", func(u *ui) bool {
			shown, _ := r.list()
			if len(shown) == 0 {
				return false
			}
			want := notify.Options{ID: "call:c1", Session: u.toastSession, Title: "Incoming voice call", Body: "Alice", ChatID: callTestAlice, CallID: "c1"}
			if !slices.Equal(shown, []notify.Options{want}) || len(s.notes) != 0 {
				failf("shown %+v, GNotifications %+v", shown, s.notes)
			}
			press(u, notify.AcceptCall, "c0") // an older call's toast
			press(u, notify.DeclineCall, "c1")
			return true
		}},
		uiStep{"declined", func(u *ui) bool {
			if b.count("reject") != 1 {
				return false
			}
			if _, withdrawn := r.list(); b.count("answer") != 0 || !slices.Equal(withdrawn, []string{"call:c1"}) {
				failf("ops %v withdrawn %q", b.opList(), withdrawn)
			}
			b.emit(callTestWith(callTestRinging("c1", callTestAlice), model.CallStateEnded))
			return true
		}},
		uiStep{"next", func(u *ui) bool {
			if ctl := callCtlOf(u.c.host()); ctl.busy || ctl.call.State != model.CallStateEnded {
				return false
			}
			b.emit(callTestRinging("c2", callTestAlice))
			return true
		}},
		uiStep{"answer", func(u *ui) bool {
			if shown, _ := r.list(); len(shown) != 2 {
				return false
			}
			u.window.SetVisible(false)
			press(u, notify.AcceptCall, "c2")
			return true
		}},
		uiStep{"answered in the window", func(u *ui) bool { return b.count("answer") == 1 && u.window.Visible() }},
	)...)
	if len(s.withdrawn) != 0 {
		t.Errorf("GNotifications withdrawn: %q", s.withdrawn)
	}
}

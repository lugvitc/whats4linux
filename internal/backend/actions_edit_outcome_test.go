package backend

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/socket"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// editUpdates are the EventMessageUpdate texts among evs.
func editUpdates(evs []model.Event) []string {
	var out []string
	for _, ev := range evs {
		if ev.Type == model.EventMessageUpdate && ev.Message != nil {
			out = append(out, ev.Message.Text)
		}
	}
	return out
}

// A send that may have reached the server (timed out or interrupted after
// the stanza was written) keeps the new text: everyone else may see it.
func TestEditMessageUnconfirmedKeepsEdit(t *testing.T) {
	cases := map[string]error{
		"message timeout":    whatsmeow.ErrMessageTimedOut,
		"deadline":           fmt.Errorf("wrapped: %w", context.DeadlineExceeded),
		"cancelled":          context.Canceled,
		"disconnected":       &whatsmeow.DisconnectedError{Action: "message send"},
		"wrapped disconnect": fmt.Errorf("x: %w", &whatsmeow.DisconnectedError{Action: "message send"}),
		// First write or the re-send after a reconnect: indistinguishable.
		"not connected": whatsmeow.ErrNotConnected,
		"socket closed": socket.ErrSocketClosed,
		"write error":   fmt.Errorf("failed to send message node: %w", errors.New("failed to write msg: broken")),
	}
	for name, sendErr := range cases {
		t.Run(name, func(t *testing.T) {
			b, _, _, sends := newActionFake(t)
			seedRow(t, b, ownRow(actDM, "m1", t0.Add(-time.Minute), "old"))
			drain(b)
			sends.fail(sendErr)
			got, err := b.EditMessage(context.Background(), actDM, "m1", "new")
			if !errors.Is(err, model.ErrUnconfirmed) || !errors.Is(err, sendErr) {
				t.Fatalf("err %v", err)
			}
			if got.Text != "new" || !got.Edited {
				t.Fatalf("result %+v", got)
			}
			if m, _ := b.st().Message(actDM, "m1"); m.Text != "new" || !m.Edited {
				t.Fatalf("stored %+v", m)
			}
			if ups := editUpdates(drain(b)); len(ups) != 1 || ups[0] != "new" {
				t.Fatalf("updates %q", ups)
			}
		})
	}
}

// Failures before the stanza is written (or a server rejection) put the
// old text back.
func TestEditMessageNeverSentRestores(t *testing.T) {
	cases := map[string]error{
		"not logged in":   whatsmeow.ErrNotLoggedIn,
		"iq error":        fmt.Errorf("failed to get group members: %w", &whatsmeow.IQError{Code: 404}),
		"not on whatsapp": whatsmeow.ErrRecipientNotOnWhatsApp,
		"iq timeout":      fmt.Errorf("get devices: %w", whatsmeow.ErrIQTimedOut),
		"server rejected": fmt.Errorf("%w 479", whatsmeow.ErrServerReturnedError),
		"encryption":      errors.New("failed to encrypt"),
		"not ready":       ErrNotReady,
	}
	for name, sendErr := range cases {
		t.Run(name, func(t *testing.T) {
			b, _, _, sends := newActionFake(t)
			seedRow(t, b, ownRow(actDM, "m1", t0.Add(-time.Minute), "old"))
			drain(b)
			sends.fail(sendErr)
			got, err := b.EditMessage(context.Background(), actDM, "m1", "new")
			if err == nil || errors.Is(err, model.ErrUnconfirmed) || !errors.Is(err, sendErr) {
				t.Fatalf("err %v", err)
			}
			if got.Text != "old" || got.Edited {
				t.Fatalf("result %+v", got)
			}
			if m, _ := b.st().Message(actDM, "m1"); m.Text != "old" || m.Edited {
				t.Fatalf("stored %+v", m)
			}
			if ups := editUpdates(drain(b)); len(ups) != 2 || ups[0] != "new" || ups[1] != "old" {
				t.Fatalf("updates %q", ups)
			}
		})
	}
}

func TestSendNeverLeft(t *testing.T) {
	for _, err := range []error{nil, whatsmeow.ErrMessageTimedOut, markOffline(whatsmeow.ErrMessageTimedOut),
		context.DeadlineExceeded, context.Canceled, &whatsmeow.DisconnectedError{},
		whatsmeow.ErrNotConnected, markOffline(whatsmeow.ErrNotConnected), fmt.Errorf("failed to send message node: %w", whatsmeow.ErrNotConnected),
		socket.ErrSocketClosed, net.ErrClosed, io.EOF, io.ErrUnexpectedEOF, io.ErrClosedPipe,
		fmt.Errorf("write: %w", syscall.EPIPE), syscall.ECONNRESET,
		&net.OpError{Op: "write", Err: errors.New("broken pipe")},
		fmt.Errorf("failed to send message node: %w", errors.New("odd"))} {
		if sendNeverLeft(err) {
			t.Errorf("%v: never left", err)
		}
	}
	for _, err := range []error{errors.New("x"), ErrNotReady, whatsmeow.ErrNotLoggedIn, markOffline(whatsmeow.ErrNotLoggedIn),
		fmt.Errorf("get devices: %w", whatsmeow.ErrIQTimedOut), &whatsmeow.IQError{Code: 500},
		fmt.Errorf("%w 479", whatsmeow.ErrServerReturnedError), whatsmeow.ErrNoPermissionInGroup,
		whatsmeow.ErrRecipientNotOnWhatsApp, errors.New("failed to encrypt")} {
		if !sendNeverLeft(err) {
			t.Errorf("%v: may have left", err)
		}
	}
}

// An edit made on the phone while our send was failing wins: the revert
// does not overwrite it, and the result is the stored message.
func TestEditMessageRevertKeepsNewerEdit(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	seedRow(t, b, ownRow(actDM, "m1", t0.Add(-time.Minute), "old"))
	drain(b)
	g.fakeWA.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, _ whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		ev := msgEvent(actDM, actOwn, "e1", true, t0, editMessage(types.NewJID("555", types.DefaultUserServer), "m1", text("phone"), t0))
		b.handleEvent(&events.Message{Info: ev.Info, Message: ev.Message})
		return whatsmeow.SendResponse{}, errors.New("boom")
	}
	got, err := b.EditMessage(context.Background(), actDM, "m1", "ours")
	if err == nil || errors.Is(err, model.ErrUnconfirmed) {
		t.Fatalf("err %v", err)
	}
	if m, _ := b.st().Message(actDM, "m1"); m.Text != "phone" || !m.Edited {
		t.Fatalf("phone edit overwritten: %+v", m)
	}
	if got.Text != "phone" || !got.Edited {
		t.Fatalf("result %+v", got)
	}
}

// A store that fails while reverting leaves the result at the old message.
func TestEditMessageRevertStoreFailure(t *testing.T) {
	b, g, _, _ := newActionFake(t)
	seedRow(t, b, ownRow(actDM, "m1", t0.Add(-time.Minute), "old"))
	drain(b)
	g.fakeWA.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		breakStore(t, b)
		return whatsmeow.SendResponse{}, errors.New("boom")
	}
	got, err := b.EditMessage(context.Background(), actDM, "m1", "new")
	if err == nil || errors.Is(err, model.ErrUnconfirmed) || got.Text != "old" || got.ID != "m1" {
		t.Fatalf("got %+v err %v", got, err)
	}
}

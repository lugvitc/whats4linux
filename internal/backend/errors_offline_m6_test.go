package backend

import (
	"context"
	"errors"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// m6fixSendFails makes every SendMessage fail with err.
func m6fixSendFails(fk *fakeWA, err error) {
	fk.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{}, err
	}
}

func m6fixOffline(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, model.ErrOffline) {
		t.Errorf("%s: %v does not match model.ErrOffline", what, err)
	}
}

func TestM6OfflineBeforeLogin(t *testing.T) {
	ctx := context.Background()
	b, _ := newFakeBackend(t, newFakeWA()) // unpaired
	_, err := b.SendPoll(ctx, group, model.NewPoll{Question: "q", Options: []string{"a", "b"}})
	m6fixOffline(t, "SendPoll", err)
	m6fixOffline(t, "SendPollVote", b.SendPollVote(ctx, group, "P1", []string{"a"}))
	_, err = b.SendContactCard(ctx, dm, model.Contact{JID: "15550100@s.whatsapp.net"})
	m6fixOffline(t, "SendContactCard", err)
	_, err = b.ShareableContacts(ctx)
	m6fixOffline(t, "ShareableContacts", err)
	m6fixOffline(t, "PlaceCall", b.PlaceCall(ctx, dm))
	m6fixOffline(t, "Reconnect", b.Reconnect(ctx))
	_, err = b.fetchPrivacy(ctx, privacyState{})
	m6fixOffline(t, "fetchPrivacy", err)
	m6fixOffline(t, "applyPrivacy", b.applyPrivacy(ctx, privacyState{}, privacyState{ReadReceipts: true}))
}

func TestM6OfflineSendErrors(t *testing.T) {
	ctx := context.Background()
	for _, cause := range []error{whatsmeow.ErrNotConnected, whatsmeow.ErrIQTimedOut, context.DeadlineExceeded} {
		b, fk := newPairedFake(t)
		m6fixSendFails(fk, cause)
		_, err := b.SendPoll(ctx, group, model.NewPoll{Question: "q", Options: []string{"a", "b"}})
		m6fixOffline(t, "SendPoll "+cause.Error(), err)
		if !errors.Is(err, cause) {
			t.Errorf("SendPoll lost the cause: %v", err)
		}
		_, err = b.SendContactCard(ctx, dm, model.Contact{JID: "15550100@s.whatsapp.net", FullName: "Bob"})
		m6fixOffline(t, "SendContactCard "+cause.Error(), err)
	}
	// Other send errors are not offline.
	b, fk := newPairedFake(t)
	m6fixSendFails(fk, errors.New("server said no"))
	if _, err := b.SendPoll(ctx, group, model.NewPoll{Question: "q", Options: []string{"a", "b"}}); err == nil || errors.Is(err, model.ErrOffline) {
		t.Fatalf("plain send error: %v", err)
	}
}

func TestM6OfflinePollVote(t *testing.T) {
	ctx := context.Background()
	b, fk := newPairedFake(t)
	poll := &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{Name: proto.String("Q"),
		Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("a")}, {OptionName: proto.String("b")}}}}
	b.handleEvent(msgEvent(group, dm, "P1", false, t0, poll))
	drain(b)
	if err := fk.dev.MsgSecrets.(*fakeSecrets).PutMessageSecret(ctx, jid(group), jid(dm), "P1", make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	m6fixSendFails(fk, whatsmeow.ErrNotConnected)
	err := b.SendPollVote(ctx, group, "P1", []string{"a"})
	m6fixOffline(t, "SendPollVote", err)
	if !errors.Is(err, whatsmeow.ErrNotConnected) || err.Error() != "backend: send poll vote: "+whatsmeow.ErrNotConnected.Error() {
		t.Fatalf("vote error %q", err)
	}
	m6fixSendFails(fk, errors.New("nope"))
	if err := b.SendPollVote(ctx, group, "P1", []string{"a"}); errors.Is(err, model.ErrOffline) {
		t.Fatalf("plain vote error marked offline: %v", err)
	}
}

func TestM6OfflinePrivacy(t *testing.T) {
	ctx := context.Background()
	// Paired but disconnected.
	b, fk := newPairedFake(t)
	fk.setConnected(false)
	_, err := b.fetchPrivacy(ctx, privacyState{})
	m6fixOffline(t, "fetchPrivacy disconnected", err)
	m6fixOffline(t, "applyPrivacy disconnected", b.applyPrivacy(ctx, privacyState{}, privacyState{ReadReceipts: true}))
	m6fixOffline(t, "SaveSettings privacy disconnected", b.SaveSettings(ctx, func() model.Settings {
		s := model.DefaultSettings()
		s.ReadReceipts = !b.localSettings().ReadReceipts
		return s
	}()))
}

func TestM6OfflineCalls(t *testing.T) {
	ctx := context.Background()
	// Real client, not paired: every call action is offline.
	b, _ := newTestBackend(t)
	m6fixOffline(t, "PlaceCall unpaired", b.PlaceCall(ctx, dm))
	m6fixOffline(t, "AnswerCall unpaired", b.AnswerCall())
	m6fixOffline(t, "RejectCall unpaired", b.RejectCall())

	// Paired but disconnected.
	p, fk := newPairedFake(t)
	p.cur().voip = &voip.Manager{}
	fk.setConnected(false)
	for name, err := range map[string]error{"PlaceCall": p.PlaceCall(ctx, dm), "AnswerCall": p.AnswerCall(), "RejectCall": p.RejectCall()} {
		m6fixOffline(t, name+" disconnected", err)
	}
	// Connected: the voip error itself (no call ringing) is not offline.
	fk.setConnected(true)
	if err := p.AnswerCall(); err == nil || errors.Is(err, model.ErrOffline) {
		t.Fatalf("answer without a call: %v", err)
	}
	if err := p.RejectCall(); err == nil || errors.Is(err, model.ErrOffline) {
		t.Fatalf("reject without a call: %v", err)
	}
	if err := p.PlaceCall(ctx, dm); err == nil || errors.Is(err, model.ErrOffline) {
		t.Fatalf("place without a voip client: %v", err)
	}
	// Closing wins over offline.
	markClosing(p)
	if err := p.AnswerCall(); !errors.Is(err, ErrClosed) {
		t.Fatalf("closing: %v", err)
	}
}

// m6fixAuthWA is a privacy client that reports whatsmeow's IsLoggedIn:
// the socket can be up before the account authenticated.
type m6fixAuthWA struct {
	*privacyWA
	auth bool
}

func (w *m6fixAuthWA) IsLoggedIn() bool { return w.auth }

func TestM6PrivacyNeedsLogin(t *testing.T) {
	ctx := context.Background()
	b, pw := m6sTestPrivacy(t)
	aw := &m6fixAuthWA{privacyWA: pw}
	setClient(b, aw)
	// Connected socket, not authenticated: no IQ at all.
	_, err := b.fetchPrivacy(ctx, privacyState{})
	m6fixOffline(t, "fetchPrivacy unauthenticated", err)
	m6fixOffline(t, "applyPrivacy unauthenticated", b.applyPrivacy(ctx, privacyState{}, privacyState{ReadReceipts: true}))
	if _, ok := b.snapshotClientPrivacy(); ok {
		t.Fatal("snapshot before login")
	}
	pw.pmu.Lock()
	fetches, tries := len(pw.fetches), pw.tries
	pw.pmu.Unlock()
	if fetches != 0 || tries != 0 {
		t.Fatalf("IQs before login: %d fetches, %d sets", fetches, tries)
	}
	// Authenticated: it works.
	aw.auth = true
	if _, err := b.fetchPrivacy(ctx, privacyState{}); err != nil {
		t.Fatal(err)
	}
	if err := b.applyPrivacy(ctx, privacyState{ReadReceipts: true}, privacyState{}); err != nil {
		t.Fatal(err)
	}
}

func TestM6PrivacyTransportErrorsOffline(t *testing.T) {
	ctx := context.Background()
	b, pw := m6sTestPrivacy(t)
	pw.fetchErr = whatsmeow.ErrIQTimedOut
	_, err := b.fetchPrivacy(ctx, privacyState{})
	m6fixOffline(t, "fetch timeout", err)
	if !errors.Is(err, whatsmeow.ErrIQTimedOut) {
		t.Fatalf("cause lost: %v", err)
	}
	// The fresh fetch before a BlockUnknown change.
	m6fixOffline(t, "apply fetch timeout", b.applyPrivacy(ctx, privacyState{}, privacyState{BlockUnknown: true}))
	pw.fetchErr = nil
	pw.setErr = func(types.PrivacySettingType, types.PrivacySetting, int) error { return whatsmeow.ErrNotConnected }
	m6fixOffline(t, "set not connected", b.applyPrivacy(ctx, privacyState{}, privacyState{ReadReceipts: true}))
	// SaveSettings passes it through.
	s := b.localSettings()
	s.ReadReceipts = !s.ReadReceipts
	m6fixOffline(t, "SaveSettings", b.SaveSettings(ctx, s))
	// A server refusal is not offline.
	pw.setErr = func(types.PrivacySettingType, types.PrivacySetting, int) error {
		return whatsmeow.ErrServerReturnedError
	}
	if err := b.applyPrivacy(ctx, privacyState{}, privacyState{ReadReceipts: true}); err == nil || errors.Is(err, model.ErrOffline) {
		t.Fatalf("server error: %v", err)
	}
}

// The real client reports IsLoggedIn, so privacyClientOf checks it.
var _ privacyAuthChecker = waAdapter{}

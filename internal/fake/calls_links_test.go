package fake

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func waitingIDs(c model.Call) (ids []string) {
	for _, p := range c.Waiting {
		ids = append(ids, p.ID)
	}
	return ids
}

func TestDemoCallLinks(t *testing.T) {
	b := newMB(t, "m6-call-links")
	for url, want := range map[string]model.CallLinkInfo{
		CallLinkVoice:    {URL: CallLinkVoice, Creator: "Nora Lind"},
		CallLinkVideo:    {URL: CallLinkVideo, Video: true, Creator: "Alice Johnson"},
		CallLinkApproval: {URL: CallLinkApproval, Video: true, Creator: "Nora Lind", Approval: true},
		CallLinkFull:     {URL: CallLinkFull, Creator: "Nora Lind"},
	} {
		if got, err := b.CallLinkInfo(t.Context(), url); err != nil || got != want {
			t.Errorf("%s: %+v, %v", url, got, err)
		}
	}
	// Every link in the chat is one, also those that lead nowhere.
	links := 0
	for _, m := range b.msgs[CallLinksChatID] {
		for _, e := range m.Entities {
			if e.Type == textfmt.URL {
				if _, err := model.ParseCallLink(e.Data); err != nil {
					t.Errorf("%q: %v", e.Data, err)
				}
				links++
			}
		}
	}
	if links != 7 {
		t.Fatalf("%d links", links)
	}
	for url, want := range map[string]error{CallLinkExpired: model.ErrCallLinkInvalid, CallLinkFull: model.ErrCallFull, "https://example.com": model.ErrCallLinkInvalid} {
		if err := b.JoinCallLink(t.Context(), url); !errors.Is(err, want) {
			t.Errorf("%s: %v", url, err)
		}
	}
	if _, err := b.CallLinkInfo(t.Context(), CallLinkExpired); !errors.Is(err, model.ErrCallLinkInvalid) {
		t.Fatal(err)
	}
	if c := b.CurrentCall(); c.ID != "" {
		t.Fatalf("a call began: %+v", c)
	}
}

func TestDemoCallLinkOfOurs(t *testing.T) {
	b := newMB(t, "m6")
	voice, err := b.CreateCallLink(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	video, err := b.CreateCallLink(t.Context(), true)
	if err != nil || voice == video {
		t.Fatalf("%q %q %v", voice, video, err)
	}
	for url, want := range map[string]bool{voice: false, video: true} {
		if got, err := b.CallLinkInfo(t.Context(), url); err != nil || got != (model.CallLinkInfo{URL: url, Video: want}) {
			t.Fatalf("%+v, %v", got, err)
		}
	}
	if err := b.JoinCallLink(t.Context(), video); err != nil {
		t.Fatal(err)
	}
	c := callUntil(t, b, inState(model.CallStateConnecting))
	if len(c.Group.People) != 0 {
		t.Fatalf("known before WhatsApp says it: %+v", c.Group)
	}
	c = callUntil(t, b, inState(model.CallStateActive))
	if c.Name != "" || c.ChatJID != "" || c.PeerJID != "" || !c.Group.Link || !c.Video || c.CameraOn || c.Group.Joined() != 3 {
		t.Fatalf("%+v %+v", c, c.Group)
	}
	if err := b.JoinCallLink(t.Context(), voice); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatal(err)
	}
}

func TestDemoWaitingRoom(t *testing.T) {
	b := newMB(t, "m6-call-links")
	if err := b.JoinCallLink(t.Context(), CallLinkApproval); err != nil {
		t.Fatal(err)
	}
	c := callUntil(t, b, inState(model.CallStateWaitingRoom))
	if c.Name != "Nora Lind" || len(c.Group.People) != 0 || c.Direction != model.CallOutgoing {
		t.Fatalf("%+v %+v", c, c.Group)
	}
	callUntil(t, b, inState(model.CallStateActive))
	c = callUntil(t, b, func(c model.Call) bool { return len(c.Waiting) > 0 }) // the scenario's guests
	if !slices.Equal(waitingIDs(c), callLinkGuests) || c.Waiting[0].Name == "" || c.Waiting[0].Guest ||
		c.Waiting[1] != (model.CallPerson{ID: CallLinkGuest, Name: "Elin", Guest: true}) {
		t.Fatalf("%+v", c.Waiting)
	}
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateIdle))

	if err := b.JoinCallLink(t.Context(), CallLinkDeclined); err != nil {
		t.Fatal(err)
	}
	if c := callUntil(t, b, inState(model.CallStateEnded)); c.EndReason != model.CallEndNotLetIn || len(c.Waiting) != 0 {
		t.Fatalf("%+v", c)
	}
	callUntil(t, b, inState(model.CallStateIdle))

	if err := b.JoinCallLink(t.Context(), CallLinkIgnored); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * b.opts.StatusStep)
	if c := b.CurrentCall(); c.State != model.CallStateWaitingRoom {
		t.Fatalf("%+v", c)
	}
	b.SimulateWaiting(direct(1)) // we are not in the call ourselves
	if c := b.CurrentCall(); len(c.Waiting) != 0 {
		t.Fatalf("%+v", c)
	}
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	if c := callUntil(t, b, inState(model.CallStateIdle)); c.EndReason != "" {
		t.Fatalf("%+v", c)
	}
}

func TestDemoAdmission(t *testing.T) {
	b := newMB(t, "m6")
	if err := b.AdmitToCall(t.Context(), "", direct(5), true); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatal(err)
	}
	if err := b.JoinCallLink(t.Context(), CallLinkVoice); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateActive))
	b.SimulateWaiting(direct(5), direct(6), "919999999999@s.whatsapp.net")
	c := callUntil(t, b, func(c model.Call) bool { return len(c.Waiting) == 3 })
	if c.Waiting[2].Name == "" {
		t.Fatal("somebody without a name or number")
	}
	b.SimulateSilence()
	if err := b.AdmitToCall(t.Context(), "", direct(5), true); !errors.Is(err, model.ErrCallUnclear) {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(t.Context(), b.opts.StatusStep/10)
	defer cancel()
	if err := b.AdmitToCall(short, "", direct(5), true); !errors.Is(err, model.ErrCallUnclear) {
		t.Fatal(err)
	}
	if c := b.CurrentCall(); len(c.Waiting) != 3 {
		t.Fatalf("%+v", c.Waiting)
	}
	if err := b.AdmitToCall(t.Context(), "", direct(5), true); err != nil {
		t.Fatal(err)
	}
	c = callUntil(t, b, func(c model.Call) bool { return len(c.Waiting) == 2 })
	if last := c.Group.People[len(c.Group.People)-1]; last.ID != direct(5) || last.State != model.CallPersonJoined {
		t.Fatalf("%+v", c.Group)
	}
	if err := b.AdmitToCall(t.Context(), "", direct(6), false); err != nil {
		t.Fatal(err)
	}
	c = callUntil(t, b, func(c model.Call) bool { return len(c.Waiting) == 1 })
	if c.Group.Joined() != 4 {
		t.Fatalf("%+v", c.Group)
	}
	if err := b.AdmitToCall(t.Context(), "", direct(6), true); !errors.Is(err, model.ErrNotFound) {
		t.Fatal(err)
	}
	b.SimulateWaiting()
	callUntil(t, b, func(c model.Call) bool { return len(c.Waiting) == 0 })
}

func TestDemoAdmissionIsCutShort(t *testing.T) {
	for name, c := range map[string]struct {
		do   func(*Backend)
		want error
	}{
		"hung up": {func(b *Backend) { _ = b.HangUp("") }, model.ErrNotAllowed},
		"closed":  {func(b *Backend) { _ = b.Close() }, ErrClosed},
	} {
		t.Run(name, func(t *testing.T) {
			b := newTB(t, Options{Scenario: "m6", Seed: 1, MediaDir: t.TempDir(), StatusStep: 100 * time.Millisecond})
			if err := b.JoinCallLink(t.Context(), CallLinkVoice); err != nil {
				t.Fatal(err)
			}
			callUntil(t, b, inState(model.CallStateActive))
			b.SimulateWaiting(CallLinkGuest)
			done := make(chan error)
			go func() { done <- b.AdmitToCall(t.Context(), "", CallLinkGuest, true) }()
			time.Sleep(10 * time.Millisecond)
			c.do(b)
			if err := <-done; !errors.Is(err, c.want) {
				t.Fatal(err)
			}
		})
	}
}

func TestDemoCallLinksRefuse(t *testing.T) {
	all := func(b *Backend, ctxErr bool) []error {
		ctx := t.Context()
		if ctxErr {
			ctx = cancelled()
		}
		_, create := b.CreateCallLink(ctx, false)
		_, look := b.CallLinkInfo(ctx, CallLinkVoice)
		return []error{create, look, b.JoinCallLink(ctx, CallLinkVoice), b.AdmitToCall(ctx, "", direct(1), true)}
	}
	for _, err := range all(newMB(t, "m6"), true) {
		if err == nil || errors.Is(err, model.ErrOffline) {
			t.Errorf("cancelled: %v", err)
		}
	}
	for _, err := range all(newMB(t, "offline"), false) {
		if !errors.Is(err, model.ErrOffline) {
			t.Errorf("offline: %v", err)
		}
	}
	b := newMB(t, "m6")
	if err := b.JoinCallLink(t.Context(), CallLinkApproval); err != nil {
		t.Fatal(err)
	}
	_ = b.Close()
	for _, err := range all(b, false) {
		if !errors.Is(err, ErrClosed) {
			t.Errorf("closed: %v", err)
		}
	}
}

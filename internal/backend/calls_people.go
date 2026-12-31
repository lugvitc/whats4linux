package backend

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
	"go.mau.fi/whatsmeow/types"
)

var _ model.CallGestureService = (*Backend)(nil)

// The people in the current call: model.CallPeopleService and
// model.CallGestureService.

// Variables for the tests.
var (
	addToCall     = (*voip.Manager).AddPeople
	ringAgain     = (*voip.Manager).RingAgain
	sendReaction  = (*voip.Manager).SendReaction
	raiseCallHand = (*voip.Manager).RaiseHand
	callInfo      = (*voip.Manager).Info
)

// AddToCall rings people and takes them into the call callID. See
// model.CallPeopleService. Performs network I/O; never call it on the GTK main
// thread.
func (b *Backend) AddToCall(ctx context.Context, callID string, jids []string) error {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	if n := len(jids); n < 1 || n > model.MaxGroupCall {
		return fmt.Errorf("add %d people to the call: %w", n, model.ErrInvalid)
	}
	for _, s := range jids {
		if j, err := types.ParseJID(s); err != nil || !isDirect(j) {
			return fmt.Errorf("add to the call: not a person: %w", model.ErrInvalid)
		}
	}
	v, err := b.callManager()
	if err != nil {
		return err
	}
	return callPeopleError(addToCall(v, ctx, callID, jids))
}

// RingAgain rings a person of the group call who is not in it. See
// model.CallPeopleService; an ID the call does not have matches ErrInvalid.
// Performs network I/O; never call it on the GTK main thread.
func (b *Backend) RingAgain(ctx context.Context, callID, personID string) error {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	v, err := b.callManager()
	if err != nil {
		return err
	}
	return callPeopleError(ringAgain(v, ctx, callID, personID))
}

// SendCallReaction shows an emoji to the others in the call. Performs network
// I/O; never call it on the GTK main thread.
func (b *Backend) SendCallReaction(callID, emoji string) error {
	return b.callGesture(func(v *voip.Manager) error { return sendReaction(v, callID, emoji) })
}

// RaiseCallHand raises or lowers our hand in a group call. Performs network
// I/O; never call it on the GTK main thread.
func (b *Backend) RaiseCallHand(callID string, raised bool) error {
	return b.callGesture(func(v *voip.Manager) error { return raiseCallHand(v, callID, raised) })
}

func (b *Backend) callGesture(do func(*voip.Manager) error) error {
	done, err := b.op0()
	if err != nil {
		return err
	}
	defer done()
	v, err := b.callManager()
	if err != nil {
		return err
	}
	return callPeopleError(do(v))
}

// callManager returns the call manager while we are connected.
func (b *Backend) callManager() (*voip.Manager, error) {
	v := b.vp()
	if v == nil {
		return nil, ErrNotReady
	}
	return v, b.callOnline()
}

func callPeopleError(err error) error {
	switch {
	case errors.Is(err, voip.ErrNoActiveCall):
		return noCallError(err)
	case errors.Is(err, voip.ErrNoPerson):
		return fmt.Errorf("not in the list of the call: %w", model.ErrInvalid)
	case errors.Is(err, voip.ErrNoEmoji):
		return fmt.Errorf("call reaction: %w", model.ErrInvalid)
	}
	return groupCallError(err)
}

// emitCallReaction publishes somebody else's reaction. Ours the UI knows.
func (b *Backend) emitCallReaction(r voip.Reaction) {
	info := callInfo(b.vp())
	if info.ID != r.CallID {
		return // over in the meantime
	}
	out := model.CallReaction{CallID: r.CallID, PersonID: r.Person, Emoji: r.Emoji}
	if r.Person == "" {
		out.Name = b.callFrom(info).Name
	} else {
		phone := ""
		if g := info.Group; g != nil {
			if i := slices.IndexFunc(g.People, func(p voip.Person) bool { return p.JID == r.Person }); i >= 0 {
				phone = g.People[i].Phone
			}
		}
		_, out.Name = b.callPerson(r.Person, phone)
	}
	b.publish(model.Event{Type: model.EventCallReaction, CallReaction: &out})
}

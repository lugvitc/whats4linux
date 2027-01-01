package backend

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
)

var _ model.VoiceChatJoinService = (*Backend)(nil)

// voiceChatRosterMaxAge is how old the list of a large group may be when its
// voice chat starts: one member too many or too few and WhatsApp refuses.
const voiceChatRosterMaxAge = time.Minute

// JoinVoiceChat joins the voice chat callID that somebody started in a group.
// See model.VoiceChatJoinService. Performs network and audio I/O; never call it
// on the GTK main thread.
func (b *Backend) JoinVoiceChat(ctx context.Context, group, callID string) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	g, err := parseGroupJID(group)
	if err != nil {
		return err
	}
	if callID == "" {
		return fmt.Errorf("voice chat without an ID: %w", model.ErrInvalid)
	}
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	if err := b.callOnline(); err != nil {
		return err
	}
	err = joinVoiceChat(v, ctx, g.String(), callID)
	switch {
	case errors.Is(err, voip.ErrVoiceChatOver):
		return fmt.Errorf("%w: %w", model.ErrVoiceChatOver, err)
	case errors.Is(err, voip.ErrVoiceChatRefused):
		return fmt.Errorf("%w: %w", model.ErrVoiceChatRefused, err)
	}
	return groupCallError(err)
}

// joinVoiceChat is a variable for the tests.
var joinVoiceChat = (*voip.Manager).JoinVoiceChat

// wholeGroup lists everybody else in a large group, by LID where we know it:
// that is what the start of its voice chat has to match.
func (b *Backend) wholeGroup(ctx context.Context, group string) ([]string, error) {
	r, err := b.roster(ctx, group, voiceChatRosterMaxAge)
	if err != nil {
		return nil, err
	}
	who := others(r.Members, b.selfJIDs())
	for i, jid := range who {
		if lid := r.pnLID[jid]; lid != "" {
			who[i] = lid
		}
	}
	return who, nil
}

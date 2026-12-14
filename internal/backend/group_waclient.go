package backend

import (
	"context"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
)

// waGroupClient is the part of *whatsmeow.Client the M5 group and contact
// services use beyond waClient. It is asserted on the session's waClient
// (groupClient) so client.go stays untouched: the production waAdapter
// embeds *whatsmeow.Client and therefore satisfies it; test fakes wrap
// *fakeWA to add it.
type waGroupClient interface {
	LeaveGroup(ctx context.Context, jid types.JID) error
	GetUserInfo(ctx context.Context, jids []types.JID) (map[types.JID]types.UserInfo, error)
	SetDisappearingTimer(ctx context.Context, chat types.JID, timer time.Duration, settingTS time.Time) error
}

var _ waGroupClient = waAdapter{}

// groupClient returns c as a waGroupClient, or an error wrapping
// model.ErrUnsupported when c lacks those methods (or is nil).
func groupClient(c waClient) (waGroupClient, error) {
	if gc, ok := c.(waGroupClient); ok {
		return gc, nil
	}
	return nil, fmt.Errorf("%w: client cannot manage groups", model.ErrUnsupported)
}

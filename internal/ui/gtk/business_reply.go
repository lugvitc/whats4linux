package gtkui

import "github.com/lugvitc/whats4linux/internal/model"

// Business card state and replies. Cards are display-only for now: reply
// buttons stay insensitive until sending replies is wired up.

const businessExtKey = "biz.cards"

// businessState is the per-account card UI state (Host.Ext): the bound
// cards and the last status line per card. Main thread only.
type businessState struct {
	inflight map[string]bool           // businessKey → a reply is being sent
	status   map[string]businessStatus // businessKey → status line
	parts    map[*businessCardPart]bool
}

// businessStatus is a card's status line.
type businessStatus struct {
	text string
	err  bool
}

func businessStateOf(h *Host) *businessState {
	return hostExt(h, businessExtKey, func() *businessState {
		return &businessState{inflight: map[string]bool{}, status: map[string]businessStatus{}, parts: map[*businessCardPart]bool{}}
	})
}

func businessKey(chatID, msgID string) string { return chatID + "\x00" + msgID }

// registerBusinessReplyExtensions registers nothing yet.
func registerBusinessReplyExtensions() {}

// replyEnabled: replies are not sent yet.
func (p *businessCardPart) replyEnabled(model.CardAction) bool { return false }

// reply does nothing yet.
func (p *businessCardPart) reply(*businessCardRow) {}

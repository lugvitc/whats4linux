package gtkui

// Chat back (C3 addendum, M5 integration). Opening a chat from a tab other
// than Chats (a group from a community home, a channel from the Channels
// tab) switches the sidebar to the Chats tab, which shows the opened chat.
// The opener records where the chat came from with Host.RegisterChatBack;
// Escape, when nothing else takes it (a full page, the side panel, then
// the registered Escape shortcuts such as cancelling a reply), goes back
// there (React ChatScreen: Escape/back from a community's group returns to
// the community home). The record holds for that one opening of the chat:
// opening any other chat, closing it, a logout or one use forgets it.

// chatBackKey is the Host.Ext key of the chat-back record.
const chatBackKey = "c3.chatback"

// chatBack is where Escape leaves the open chat to.
type chatBack struct {
	chatID string
	gen    int // the chat view's open generation when recorded
	back   func(h *Host) bool
}

// chatBackState holds a Host's record (nil = none).
type chatBackState struct{ cur *chatBack }

// ShowTab selects the sidebar tab id (as if its pill was clicked; the tab's
// Shown runs). Unknown IDs, and a UI without a sidebar, do nothing.
func (h *Host) ShowTab(id string) {
	if h == nil || h.sidebar == nil {
		return
	}
	h.sidebar.ShowTab(id)
}

// RegisterChatBack records that Escape leaves chatID, which must be the
// open chat (call it right after SelectChat/SelectChatWith), through back
// (back reports whether it went anywhere). It replaces an earlier record
// and reports false, recording nothing, when chatID is not open or back is
// nil.
func (h *Host) RegisterChatBack(chatID string, back func(h *Host) bool) bool {
	if back == nil {
		return false
	}
	gen, ok := h.openGen(chatID)
	if !ok {
		return false
	}
	hostExt(h, chatBackKey, func() *chatBackState { return &chatBackState{} }).cur = &chatBack{chatID: chatID, gen: gen, back: back}
	return true
}

// runChatBack runs the record when its chat is still the one opened then
// and the Chats tab is shown (the chat is on screen); it is used up either
// way unless the chat is merely covered by another tab. It reports whether
// Escape was handled.
func (h *Host) runChatBack() bool {
	if h == nil {
		return false
	}
	st := hostExt(h, chatBackKey, func() *chatBackState { return &chatBackState{} })
	cb := st.cur
	if cb == nil {
		return false
	}
	if gen, ok := h.openGen(cb.chatID); !ok || gen != cb.gen {
		st.cur = nil // another chat opened since: stale
		return false
	}
	if h.sidebar != nil && h.sidebar.CurrentTab() != tabChats {
		return false // another tab covers the chat; keep it for when it shows again
	}
	st.cur = nil
	handled := false
	safeCall("chat back", func() { handled = cb.back(h) })
	return handled
}

// openGen is the chat view's open generation when chatID is the open chat.
func (h *Host) openGen(chatID string) (int, bool) {
	if h == nil || chatID == "" || h.chat == nil || h.chat.ctl == nil || !h.chat.ctl.isOpen || h.chat.ctl.chat.ID != chatID {
		return 0, false
	}
	return h.chat.ctl.gen, true
}

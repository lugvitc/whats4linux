package store

// SetMarkedUnread sets or clears a chat's marked-unread flag (a chat marked
// unread on the phone or another device; the UI shows a dot while its
// unread count is 0), creating the row if needed. The unread count is left
// alone.
func (s *Store) SetMarkedUnread(chatJID string, marked bool) error {
	return s.UpsertChat(ChatPatch{JID: chatJID, MarkedUnread: &marked})
}

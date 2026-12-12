package view

// SeenChat is the chat whose incoming messages are seen as they arrive:
// the open chat while the window has focus, "" otherwise. It is the one
// definition of "seen" shared with the backend: a message in any other
// chat (or in the open chat of an unfocused window) counts as unread and
// may notify; pass the result as ApplyNewMessage's openChatID. The open
// chat's count is cleared once its messages are acknowledged (MarkRead).
func SeenChat(openChatID string, focused bool) string {
	if !focused {
		return ""
	}
	return openChatID
}

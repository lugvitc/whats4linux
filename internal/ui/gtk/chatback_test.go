package gtkui

import "testing"

// Without a UI, a sidebar or an open chat, chat back records nothing and
// handles nothing.
func TestChatBackWithoutChat(t *testing.T) {
	var nilHost *Host
	nilHost.ShowTab(tabChats)
	if nilHost.RegisterChatBack("a@g.us", func(*Host) bool { return true }) || nilHost.runChatBack() {
		t.Fatal("nil host")
	}
	h := &Host{}
	h.ShowTab(tabChats) // no sidebar: nothing
	if h.RegisterChatBack("a@g.us", nil) {
		t.Fatal("nil back recorded")
	}
	if h.RegisterChatBack("a@g.us", func(*Host) bool { return true }) {
		t.Fatal("recorded without an open chat")
	}
	if h.RegisterChatBack("", func(*Host) bool { return true }) {
		t.Fatal("recorded for an empty ID")
	}
	if h.runChatBack() {
		t.Fatal("ran without a record")
	}
	// A record whose chat is gone is dropped.
	hostExt(h, chatBackKey, func() *chatBackState { return &chatBackState{} }).cur = &chatBack{chatID: "a@g.us", back: func(*Host) bool { return true }}
	if h.runChatBack() || hostExt(h, chatBackKey, func() *chatBackState { return nil }).cur != nil {
		t.Fatal("stale record kept or run")
	}
}

// The side panel's close mark is not the sub-page back arrow (two
// identical arrows stacked in the chat info panel did different things).
func TestSidePanelCloseIsNotBackArrow(t *testing.T) {
	if iconSidePanelClose == iconGoBack {
		t.Fatal("side panel close drawn as a back arrow")
	}
	if _, err := parseSVGPath(iconSidePanelClose.d); err != nil {
		t.Fatal(err)
	}
}

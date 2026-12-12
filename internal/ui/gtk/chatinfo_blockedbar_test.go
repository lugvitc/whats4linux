package gtkui

import "testing"

// The send lock leaves the blocked case to M5's bar only when the bar is
// registered (alone, as in M3's own tests, it keeps its line).
func TestBlockedBarOwned(t *testing.T) {
	isolateExtensions(t)
	registerSendLock()
	if blockedBarOwned() {
		t.Fatal("owned without the bar")
	}
	isolateExtensions(t)
	isolateInfoSections(t)
	registerChatInfo()
	registerSendLock()
	if !blockedBarOwned() {
		t.Fatal("bar registered but not owning the blocked case")
	}
	var h *Host
	h.setComposerRowShown(false) // no UI: nothing
	(&Host{}).setComposerRowShown(true)
}

// GTK display tests of the first page (see sidebar_gtk_test.go for why they
// skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// startBackend answers Login when the test lets it.
type startBackend struct {
	*extBackend
	login chan error // nil logs in, an error is returned without an event
}

func newStartBackend(linked bool) startBackend {
	b := startBackend{newExtBackend(), make(chan error, 1)}
	b.unlinked = !linked
	return b
}

func (b startBackend) Login(ctx context.Context) error {
	select {
	case err := <-b.login:
		if err != nil {
			return err
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	return b.extBackend.Login(ctx)
}

// The window opens on the page it stays on: no login page before the chats
// of a linked device, and no chats before the login page.
func TestStartPage(t *testing.T) {
	for _, c := range []struct {
		name                string
		linked              bool
		forced, first, then string
	}{
		{"linked", true, "", PageMain, PageMain},
		{"not linked", false, "", PageLogin, PageMain},
		{"login page asked for", true, PageLogin, PageLogin, PageLogin},
		{"main page asked for", false, PageMain, PageMain, PageMain},
	} {
		t.Run(c.name, func(t *testing.T) {
			isolateExtensions(t)
			b := newStartBackend(c.linked)
			changes := 0
			runUISteps(t, b, Options{Page: c.forced}, steps(
				uiStep{"open", func(u *ui) bool {
					if !u.window.Mapped() {
						return false
					}
					if got := u.pages.VisibleChildName(); got != c.first || u.pages.TransitionRunning() {
						failf("opened on %q (moving: %v), want %q", got, u.pages.TransitionRunning(), c.first)
					}
					if text := u.sidebar.empty.Text(); text != "" {
						failf("the chat list says %q before it is loaded", text)
					}
					u.pages.NotifyProperty("visible-child", func() { changes++ })
					b.login <- nil
					return true
				}},
				uiStep{"chats", func(u *ui) bool {
					if !u.chatsLoaded || u.sidebar.ids.NItems() != 3 {
						return false
					}
					if got := u.pages.VisibleChildName(); got != c.then {
						failf("logged in on %q, want %q", got, c.then)
					}
					if want := map[bool]int{true: 1}[c.first != c.then]; changes != want {
						failf("the page changed %d times, want %d", changes, want)
					}
					return true
				}},
			)...)
		})
	}
}

// A linked device whose session cannot start gets the login page with its
// retry, not an empty window.
func TestStartFailureOffersRetry(t *testing.T) {
	isolateExtensions(t)
	b := newStartBackend(true)
	runUISteps(t, b, Options{}, steps(
		uiStep{"fail", func(u *ui) bool {
			if u.pages.VisibleChildName() != PageMain {
				failf("opened on %q", u.pages.VisibleChildName())
			}
			b.login <- errors.New("no session")
			return true
		}},
		uiStep{"retry", func(u *ui) bool {
			if u.pages.VisibleChildName() != PageLogin || u.login.stack.VisibleChildName() != qrPageRetry {
				return false
			}
			b.login <- nil
			u.login.retry.Activate()
			return true
		}},
		uiStep{"chats", func(u *ui) bool {
			return u.pages.VisibleChildName() == PageMain && u.sidebar.ids.NItems() == 3
		}},
	)...)
}

// flakyChats cannot read the chat list while fail is set.
type flakyChats struct {
	startBackend
	fail *atomic.Bool
}

func (b flakyChats) ListChats(ctx context.Context) ([]model.Chat, error) {
	if b.fail.Load() {
		return nil, errors.New("unreadable")
	}
	return b.startBackend.ListChats(ctx)
}

// A list that cannot be read says so instead of claiming there are no chats.
// Chats that were read stay when a later read fails.
func TestUnreadableChatList(t *testing.T) {
	isolateExtensions(t)
	b := flakyChats{newStartBackend(true), new(atomic.Bool)}
	b.fail.Store(true)
	b.login <- nil
	reload := func(u *ui, fail bool) {
		b.fail.Store(fail)
		u.chatsLoaded = false
		b.events <- model.Event{Type: model.EventChatListRefresh}
	}
	runUISteps(t, b, Options{},
		uiStep{"failed", func(u *ui) bool {
			if !u.chatsLoaded {
				return false
			}
			if text := u.sidebar.empty.Text(); text != emptyUnreadable {
				failf("the chat list says %q", text)
			}
			reload(u, false)
			return true
		}},
		uiStep{"read again", func(u *ui) bool {
			if !u.chatsLoaded || u.sidebar.ids.NItems() != 3 {
				return false
			}
			reload(u, true)
			return true
		}},
		uiStep{"chats kept", func(u *ui) bool {
			if !u.chatsLoaded {
				return false
			}
			if n := u.sidebar.ids.NItems(); n != 3 || u.sidebar.list.unreadable {
				failf("%d chats, unreadable: %v", n, u.sidebar.list.unreadable)
			}
			u.sidebar.Reset()
			if text := u.sidebar.empty.Text(); text != "" {
				failf("after a logout: %q", text)
			}
			return true
		}},
	)
}

// The chat list that waits for its chats already looks like the one that has
// them: as wide, and with a marked filter. TestChatListSplitInEveryFrame
// covers the width itself.
func TestWaitingChatListLayout(t *testing.T) {
	isolateExtensions(t)
	b := newStartBackend(true)
	waiting := 0
	runUISteps(t, b, Options{}, steps(
		uiStep{"waiting", func(u *ui) bool {
			if waiting = gtk.BaseWidget(u.sidebar.Root).Width(); waiting == 0 {
				return false
			}
			if chip := u.sidebar.filters.chips[0]; !chip.button.HasCSSClass("active") {
				failf("no filter is marked")
			}
			b.login <- nil
			return true
		}},
		uiStep{"chats", func(u *ui) bool {
			if u.sidebar.ids.NItems() != 3 {
				return false
			}
			if got := gtk.BaseWidget(u.sidebar.Root).Width(); got != waiting {
				failf("the chat list went from %d to %d px", waiting, got)
			}
			return true
		}},
	)...)
}

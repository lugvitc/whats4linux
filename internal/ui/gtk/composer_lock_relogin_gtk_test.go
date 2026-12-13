// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// TestSendLockSurvivesRelogin pins M3: the send lock lives in the
// composer, not only in Host.Ext (dropped at logout), so after a logout
// and a new login a blocked chat still locks the composer and block
// changes still update it.
func TestSendLockSurvivesRelogin(t *testing.T) {
	fb, err := fake.New(fake.Options{Scenario: "default", Seed: 1, AvatarDir: t.TempDir(), LoginDelay: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()
	ctx := context.Background()
	const alice = fake.AliceChatID
	locked := func(want bool) uiStep {
		return uiStep{"alice locked " + map[bool]string{true: "yes", false: "no"}[want], func(u *ui) bool {
			return sendLocked(u.c.host(), alice) == want && u.chatView.input.locked == want
		}}
	}
	var logouts int
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepOpen(alice),
		locked(false),
		uiStep{"log out", func(u *ui) bool {
			logouts = u.logouts
			if err := fb.Logout(ctx); err != nil {
				failf("logout: %v", err)
			}
			return true
		}},
		uiStep{"logged out", func(u *ui) bool { return u.logouts > logouts && len(u.sidebar.list.chats) == 0 }},
		uiStep{"block alice", func(u *ui) bool {
			if err := fb.SetBlocked(ctx, alice, true); err != nil {
				failf("block: %v", err)
			}
			return true
		}},
		patient(stepLoaded, 3),
		stepOpen(alice),
		patient(locked(true), 3),
		uiStep{"lock reachable", func(u *ui) bool {
			if sendLockOf(u.c.host()) == nil {
				failf("send lock lost after re-login")
			}
			return true
		}},
		uiStep{"unblock alice", func(u *ui) bool {
			if err := fb.SetBlocked(ctx, alice, false); err != nil {
				failf("unblock: %v", err)
			}
			return true
		}},
		patient(locked(false), 3),
		uiStep{"block again", func(u *ui) bool {
			if err := fb.SetBlocked(ctx, alice, true); err != nil {
				failf("block: %v", err)
			}
			return true
		}},
		patient(locked(true), 3),
	)...)
}

// The lock found through the composer is the one Ext held, and a lone
// lock (no chat view, as in component tests) is still found through Ext.
func TestSendLockOfLookup(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerSendLock()
	if sendLockOf(nil) != nil {
		t.Fatal("nil host has a lock")
	}
	h := testRowContext().host()
	l := newSendLock(h).(*sendLock)
	if sendLockOf(h) != l {
		t.Fatal("lone lock not found")
	}
	// Applying a lock runs the registered listeners; one that panics is
	// contained and the others still run.
	var ran []string
	registerSendLockListener("test.boom", func(*Host) { ran = append(ran, "boom"); panic("boom") })
	registerSendLockListener("test.ok", func(got *Host) {
		if got == h {
			ran = append(ran, "ok")
		}
	})
	l.apply(lockLeft)
	if !slices.Equal(ran, []string{"boom", "ok"}) || l.shown != lockLeft {
		t.Fatalf("listeners ran %v, shown %v", ran, l.shown)
	}
	h.resetExt()
	if sendLockOf(h) != nil {
		t.Fatal("lone lock outlived the logout")
	}
}

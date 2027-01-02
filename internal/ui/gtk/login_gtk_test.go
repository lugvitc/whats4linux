// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestLoginViewStates(t *testing.T) {
	testUI(t)
	l := NewLoginView(&Context{})
	if !hasLabel(l.Root, "Link Whats4Linux") || !hasLabel(l.Root, "Open WhatsApp on your phone") {
		t.Fatal("pairing must distinguish the desktop client from the phone app")
	}
	retries := 0
	l.OnRetry = func() { retries++ }

	qrArea := func() bool { return l.caption.IsVisible() && !l.qrBox.HasCSSClass("retry") }
	// Waiting for the first code: the spinner runs.
	if !qrArea() {
		t.Fatal("QR panel hidden while waiting")
	}
	if l.stack.VisibleChildName() != qrPageSpinner || !l.spinner.Spinning() {
		t.Fatal("initial state is not waiting")
	}
	l.SetQR("2@code")
	if l.stack.VisibleChildName() != qrPagePicture || l.spinner.Spinning() || l.status.Text() != loginWaitingScan {
		t.Fatalf("QR shown: page %q spinning %v status %q", l.stack.VisibleChildName(), l.spinner.Spinning(), l.status.Text())
	}

	// Terminal states: message, Try again, no spinner burning CPU.
	for _, c := range []struct {
		s   model.LoginStatus
		msg string
	}{{model.LoginTimeout, loginExpired}, {model.LoginError, loginFailed}} {
		l.SetStatus(c.s)
		if l.stack.VisibleChildName() != qrPageRetry || l.spinner.Spinning() || l.status.Text() != c.msg ||
			!l.status.HasCSSClass("failed") || l.retry.Label() != loginRetryLabel || qrArea() {
			t.Fatalf("%s: page %q spinning %v status %q", c.s, l.stack.VisibleChildName(), l.spinner.Spinning(), l.status.Text())
		}
		// Connection states never touch the login view.
		l.SetStatus(model.LoginConnecting)
		l.SetStatus(model.LoginDisconnected)
		if l.status.Text() != c.msg {
			t.Fatalf("connection state changed the login view: %q", l.status.Text())
		}
		// Try again: back to waiting, and a new Login is asked for.
		before := retries
		l.retry.Emit("clicked")
		if retries != before+1 || l.stack.VisibleChildName() != qrPageSpinner || !l.spinner.Spinning() || l.status.Text() != "" ||
			l.status.HasCSSClass("failed") || !qrArea() {
			t.Fatalf("%s retry: retries %d page %q spinning %v", c.s, retries, l.stack.VisibleChildName(), l.spinner.Spinning())
		}
		l.SetStatus(model.LoginQR)
		if l.status.Text() != loginWaitingScan {
			t.Fatalf("qr status %q", l.status.Text())
		}
	}

	// A specific reason (ban, outdated, restart needed) is shown and a
	// generic error after it does not replace it.
	l.SetError("banned for a while.")
	l.SetStatus(model.LoginError)
	if l.status.Text() != "banned for a while." || l.stack.VisibleChildName() != qrPageRetry || qrArea() {
		t.Fatalf("specific error %q page %q", l.status.Text(), l.stack.VisibleChildName())
	}
	l.SetQR("2@after-error")
	if !qrArea() || l.status.Text() != loginWaitingScan {
		t.Fatal("QR panel not back with a new code")
	}
	// Retry text that is no specific reason (an expired code) gives way
	// to a later generic error.
	l.SetStatus(model.LoginTimeout)
	l.SetStatus(model.LoginError)
	if l.status.Text() != loginFailed {
		t.Fatalf("generic error after a timeout shows %q", l.status.Text())
	}
	// A reason lasts only for its own failure: not past a retry, nor past
	// a new code.
	for _, clear := range []func(){
		func() { l.retry.Emit("clicked") },
		func() { l.SetQR("2@between") },
	} {
		l.SetError("banned for a while.")
		clear()
		l.SetStatus(model.LoginError)
		if l.status.Text() != loginFailed {
			t.Fatalf("stale reason kept: %q", l.status.Text())
		}
	}
	// An empty reason is no reason.
	l.SetError("")
	l.SetStatus(model.LoginError)
	if l.status.Text() != loginFailed {
		t.Fatalf("empty reason kept: %q", l.status.Text())
	}
	l.SetQR("2@after-generic")

	// Logged in: the spinner stops; a late QR status keeps "Logged in".
	l.SetStatus(model.LoginLoggedIn)
	l.SetStatus(model.LoginQR)
	if l.spinner.Spinning() || l.status.Text() != "Logged in" {
		t.Fatalf("logged in: spinning %v status %q", l.spinner.Spinning(), l.status.Text())
	}
	l.SetQR("2@late")
	if l.status.Text() != "Logged in" {
		t.Fatal("a late code replaced the logged-in status")
	}
	// Logged out: waiting for the fresh flow's first code.
	l.SetStatus(model.LoginLoggedOut)
	if l.stack.VisibleChildName() != qrPageSpinner || !l.spinner.Spinning() || l.shown {
		t.Fatal("logged out does not wait for a new code")
	}

	// A code that cannot be rendered before any other: retry page.
	l.SetQR("")
	if l.stack.VisibleChildName() != qrPageRetry || l.status.Text() != loginQRFailed {
		t.Fatalf("unrenderable first code: page %q status %q", l.stack.VisibleChildName(), l.status.Text())
	}
	// Without a retry hook the button still resets the view.
	l.OnRetry = nil
	l.retry.Emit("clicked")
	if l.stack.VisibleChildName() != qrPageSpinner {
		t.Fatal("retry without hook")
	}
}

func TestConnBanner(t *testing.T) {
	testUI(t)
	b := NewConnBanner()
	if b.Visible() {
		t.Fatal("banner visible at start")
	}
	b.SetStatus(model.LoginConnecting)
	if !b.Visible() || b.Text() != bannerConnecting {
		t.Fatalf("connecting: %v %q", b.Visible(), b.Text())
	}
	b.SetStatus(model.LoginDisconnected)
	if !b.Visible() || b.Text() != bannerDisconnected {
		t.Fatalf("disconnected: %v %q", b.Visible(), b.Text())
	}
	b.SetStatus(model.LoginConnected)
	if b.Visible() {
		t.Fatal("banner kept once connected")
	}
	b.Show(bannerLoggingOut)
	if !b.Visible() || b.Text() != bannerLoggingOut {
		t.Fatal("logging out not shown")
	}
	b.Show("")
	if b.Visible() {
		t.Fatal("banner kept after Show(\"\")")
	}
}

// The logo is the app icon.
func TestLoginLogo(t *testing.T) {
	testUI(t)
	l := NewLoginView(&Context{})
	logo, ok := findClass(l.Root, "login-logo").(*gtk.Image)
	if !ok {
		t.Fatal("no logo")
	}
	if p := logo.Paintable(); p == nil {
		t.Fatalf("the logo is not a picture of ours but the icon %q", logo.IconName())
	} else if w, h := p.IntrinsicWidth(), p.IntrinsicHeight(); w != 512 || h != 512 {
		t.Fatalf("the logo is %dx%d, not the app icon", w, h)
	}
	if n := logo.PixelSize(); n != -1 {
		t.Errorf("a fixed size of %d does not follow the font size", n)
	}
}

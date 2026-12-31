// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// csTestFake is the m6 fake with scripted contact loading and sending.
type csTestFake struct {
	*fake.Backend
	mu      sync.Mutex
	loadErr error
	gate    chan struct{} // ShareableContacts waits for it when set
	sendErr error
	sent    []model.Contact
	chats   []string
}

func (b *csTestFake) ShareableContacts(ctx context.Context) ([]model.Contact, error) {
	b.mu.Lock()
	gate, err := b.gate, b.loadErr
	b.mu.Unlock()
	if gate != nil {
		<-gate
	}
	if err != nil {
		return nil, err
	}
	return b.Backend.ShareableContacts(ctx)
}

func (b *csTestFake) SendContactCard(ctx context.Context, chatID string, c model.Contact) (model.Message, error) {
	b.mu.Lock()
	b.sent = append(b.sent, c)
	b.chats = append(b.chats, chatID)
	err := b.sendErr
	b.mu.Unlock()
	if err != nil {
		return model.Message{}, err
	}
	return b.Backend.SendContactCard(ctx, chatID, c)
}

func (b *csTestFake) nsent() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.sent)
}

func newCSTestFake(t *testing.T) *csTestFake {
	t.Helper()
	fb, err := fake.New(fake.Options{Scenario: "m6", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fb.Close() })
	return &csTestFake{Backend: fb}
}

func TestContactShareDialogLoad(t *testing.T) {
	isolateExtensions(t)
	registerContactShareExtensions()
	b := newCSTestFake(t)
	b.gate = make(chan struct{})
	var d *contactShareDialog
	group := model.Chat{ID: fake.M6GroupID, Kind: model.ChatGroup}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open", func(u *ui) bool {
			d = contactShareOpen(u.c.host(), group, nil)
			if d == nil || contactShareOpen(u.c.host(), group, nil) != nil {
				failf("one dialog at a time")
				return true
			}
			if d.stack.VisibleChildName() != "loading" || !pollTestFocused(u, d.search) {
				failf("not loading / search not focused")
			}
			close(b.gate)
			return true
		}},
		uiStep{"rows", func(u *ui) bool { return d.stack.VisibleChildName() == "list" }},
		uiStep{"check", func(u *ui) bool {
			if len(d.shown) != fake.M6ShareableCount || d.keys.NItems() != uint(fake.M6ShareableCount) {
				failf("%d rows", len(d.shown))
			}
			if d.spinner.Spinning() {
				failf("spinner still spinning")
			}
			d.close()
			if contactShareStateOf(u.c.host()).dialog != nil {
				failf("state kept")
			}
			// Error path.
			b.mu.Lock()
			b.gate, b.loadErr = nil, errors.New("disk on fire")
			b.mu.Unlock()
			d = contactShareOpen(u.c.host(), group, nil)
			return true
		}},
		uiStep{"error", func(u *ui) bool { return d.loaded }},
		uiStep{"error text", func(u *ui) bool {
			if d.stack.VisibleChildName() != "empty" || d.empty.Text() != "Failed to load contacts" {
				failf("error state %q", d.empty.Text())
			}
			d.search.SetText("x") // filtering a failed load keeps the error
			if d.empty.Text() != "Failed to load contacts" {
				failf("filter replaced the error")
			}
			contactShareReset(u.c.host(), model.Event{Type: model.EventLoggedOut})
			return d.closed
		}},
	)...)
}

func TestContactShareSearch(t *testing.T) {
	isolateExtensions(t)
	registerContactShareExtensions()
	b := newCSTestFake(t)
	var d *contactShareDialog
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open", func(u *ui) bool {
			d = contactShareOpen(u.c.host(), model.Chat{ID: fake.M6GroupID}, nil)
			return true
		}},
		uiStep{"loaded", func(u *ui) bool { return d.stack.VisibleChildName() == "list" }},
		uiStep{"search", func(u *ui) bool {
			d.search.SetText("CAFÉ")
			return true
		}},
		uiStep{"café", func(u *ui) bool {
			if len(d.shown) != 1 || d.shown[0].FullName != "Café Aroma ☕" || d.keys.NItems() != 1 {
				return false
			}
			d.search.SetText("98000 60203")
			return true
		}},
		uiStep{"digits", func(u *ui) bool {
			if len(d.shown) != 1 || d.shown[0].FullName != "Dad \U0001F468" {
				return false
			}
			d.search.SetText("no such person")
			return true
		}},
		uiStep{"no match", func(u *ui) bool {
			if d.stack.VisibleChildName() != "empty" || d.empty.Text() != "No contacts found" {
				return false
			}
			d.search.SetText("")
			return true
		}},
		uiStep{"cleared", func(u *ui) bool {
			if len(d.shown) != fake.M6ShareableCount {
				return false
			}
			d.close()
			return true
		}},
	)...)
}

func TestContactShareSend(t *testing.T) {
	isolateExtensions(t)
	registerContactShareExtensions()
	b := newCSTestFake(t)
	b.sendErr = fmt.Errorf("backend: not ready: %w", model.ErrOffline)
	var d *contactShareDialog
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M6GroupID),
		uiStep{"open", func(u *ui) bool {
			d = contactShareOpen(u.c.host(), model.Chat{ID: fake.M6GroupID}, nil)
			return true
		}},
		uiStep{"loaded", func(u *ui) bool { return d.stack.VisibleChildName() == "list" }},
		uiStep{"filter aarohi", func(u *ui) bool {
			d.search.SetText("aarohi")
			return true
		}},
		uiStep{"send fails", func(u *ui) bool {
			if len(d.shown) != 1 || d.shown[0].FullName != "Aarohi Desai" {
				return false
			}
			d.list.Emit("activate", uint(0))
			d.share(0) // double click: ignored while sending
			if !d.sending || d.list.Sensitive() {
				failf("not sending")
			}
			return true
		}},
		uiStep{"error shown", func(u *ui) bool { return d.errLabel.Visible() }},
		uiStep{"error keeps it open", func(u *ui) bool {
			if d.closed || d.errLabel.Text() != "You're offline" || !d.list.Sensitive() || b.nsent() != 1 {
				failf("error state %q sent %d", d.errLabel.Text(), b.nsent())
			}
			if b.sent[0].FullName != "Aarohi Desai" || b.chats[0] != fake.M6GroupID {
				failf("args %+v %v", b.sent[0], b.chats)
			}
			b.mu.Lock()
			b.sendErr = nil
			b.mu.Unlock()
			d.search.Emit("activate") // Enter shares the first match
			return true
		}},
		uiStep{"closes on success", func(u *ui) bool { return d.closed && b.nsent() == 2 }},

		uiStep{"card in the timeline", func(u *ui) bool {
			for _, m := range u.chatView.ctl.msgs {
				if m.Kind == model.KindContact && m.Contact != nil && m.Contact.Contacts[0].Name == "Aarohi Desai" {
					return true
				}
			}
			return false
		}},
		uiStep{"invalid contact", func(u *ui) bool {
			// A contact without a usable number: the fake rejects it.
			d = contactShareOpen(u.c.host(), model.Chat{ID: fake.M6GroupID}, nil)
			return true
		}},
		uiStep{"loaded again", func(u *ui) bool { return d.stack.VisibleChildName() == "list" }},
		uiStep{"send invalid", func(u *ui) bool {
			d.shown = []model.Contact{{JID: "x@lid", FullName: "Nobody"}}
			d.share(0)
			d.share(5) // out of range
			return true
		}},
		uiStep{"invalid error", func(u *ui) bool { return d.errLabel.Text() == "This contact has no phone number" }},
		uiStep{"escape closes only the dialog", func(u *ui) bool {
			if d.modal.winKeys.PropagationPhase() != gtk.PhaseCapture {
				failf("escape phase")
			}
			pollTestEscape(d.modal)
			return d.closed && u.chatView.ChatID() == fake.M6GroupID
		}},
	)...)
}

func TestContactShareAttachAndShot(t *testing.T) {
	isolateExtensions(t)
	registerContactShareExtensions()
	b := newCSTestFake(t)
	var shotErr error
	shotDone := false
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M6GroupID),
		uiStep{"attach item", func(u *ui) bool {
			k := u.chatView.input
			if len(k.attachItems) != 1 || !gtk.BaseWidget(k.attachItems[0].button).Visible() {
				failf("attach item hidden")
				return true
			}
			k.attachItems[0].button.Emit("clicked")
			d := contactShareStateOf(u.c.host()).dialog
			if d == nil {
				failf("attach item did not open the dialog")
				return true
			}
			d.close()
			contactShareShot(u.c.host(), func(err error) { shotErr, shotDone = err, true })
			return true
		}},
		uiStep{"shot done", func(u *ui) bool { return shotDone }},
		uiStep{"shot state", func(u *ui) bool {
			d := contactShareStateOf(u.c.host()).dialog
			if shotErr != nil || d == nil || d.search.Text() != "a" || len(d.shown) == 0 || len(d.shown) == fake.M6ShareableCount {
				failf("shot: %v", shotErr)
				return true
			}
			contactShareShot(u.c.host(), func(err error) { shotErr = err }) // one at a time
			if shotErr == nil {
				failf("second dialog opened")
			}
			d.close()
			return true
		}},
	)...)
}

func TestContactShareNoCapability(t *testing.T) {
	isolateExtensions(t)
	registerContactShareExtensions()
	b := newExtBackend()
	var d *contactShareDialog
	errText := ""
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open", func(u *ui) bool {
			d = contactShareOpen(u.c.host(), model.Chat{ID: "alice@s.whatsapp.net"}, func(d *contactShareDialog) {
				errText = d.empty.Text()
			})
			if d == nil || errText != "Failed to load contacts" {
				failf("no capability: %q", errText)
			}
			d.share(0)
			contactShareShot(u.c.host(), func(err error) {
				if err == nil {
					failf("shot without contacts succeeded")
				}
			})
			d.close()
			contactShareShot(u.c.host(), func(err error) {
				if err == nil || !strings.Contains(err.Error(), "did not load") {
					failf("shot without capability: %v", err)
				}
			})
			if d := contactShareStateOf(u.c.host()).dialog; d != nil {
				d.close()
			}
			return true
		}},
	)...)
}

func TestContactCardBind(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerContactShareExtensions()
	toasts := []string{}
	c := testRowContext()
	c.Toast = func(s string) { toasts = append(toasts, s) }
	w := newTimelineRow(c)
	part := func() *contactCardPart {
		p, _ := w.parts.slots[SlotContent].parts["contact-card"].(*contactCardPart)
		return p
	}
	one := model.Message{ID: "c1", ChatID: "g@g.us", Kind: model.KindContact, Text: "Ravi (Driver)\n+919845012345",
		Contact: &model.ContactCard{DisplayName: "Ravi (Driver)", Contacts: []model.SharedContact{
			{Name: "Ravi (Driver)", Phone: "+91 98450 12345", JID: "919845012345@s.whatsapp.net"}}}}
	w.bind(msgRow(one), true)
	p := part()
	if p == nil || !gtk.BaseWidget(p.Root()).Visible() || w.text.Visible() {
		t.Fatal("card not shown")
	}
	if p.title.Visible() || !p.rows[0].box.Visible() || p.rows[1].box.Visible() || p.more.Visible() {
		t.Fatal("one-card layout")
	}
	if p.rows[0].name.Text() != "Ravi (Driver)" || p.rows[0].phone.Text() != "+91 98450 12345" || p.rows[0].number != "+919845012345" {
		t.Fatalf("row %q %q %q", p.rows[0].name.Text(), p.rows[0].phone.Text(), p.rows[0].number)
	}
	p.rows[0].copy.Emit("clicked")
	if len(toasts) != 1 || toasts[0] != "Number copied" {
		t.Fatalf("toasts %v", toasts)
	}
	// Five contacts: three rows, a title and "+2 more"; a nameless one
	// shows its number.
	five := one
	five.ID = "c5"
	five.Contact = &model.ContactCard{DisplayName: "5 contacts", Contacts: []model.SharedContact{
		{Name: "Dr. Meera Nair", Phone: "+91 98201 11111"}, {Phone: "+91 22 5555 0199"}, {Name: "K", JID: "819012345678@s.whatsapp.net"},
		{Name: "d"}, {Name: "e"}}}
	w.bind(msgRow(five), true)
	if !p.title.Visible() || p.title.Text() != "Dr. Meera Nair and 4 other contacts" || !p.rows[2].box.Visible() {
		t.Fatalf("title %q", p.title.Text())
	}
	if p.more.Text() != "+2 more" || !p.more.Visible() || p.rows[1].name.Text() != "+91 22 5555 0199" {
		t.Fatalf("more %q name %q", p.more.Text(), p.rows[1].name.Text())
	}
	if p.rows[2].phone.Text() != "+819012345678" || !p.rows[2].copy.Visible() {
		t.Fatalf("jid number %q", p.rows[2].phone.Text())
	}
	// Three contacts: no "+N more".
	three := five
	three.Contact = &model.ContactCard{Contacts: five.Contact.Contacts[:3]}
	w.bind(msgRow(three), true)
	if p.more.Visible() || !p.rows[2].box.Visible() {
		t.Fatal("three contacts")
	}
	// A contact without any number: no copy button.
	nonum := one
	nonum.ID = "c0"
	nonum.Contact = &model.ContactCard{Contacts: []model.SharedContact{{Name: "Ghost"}}}
	w.bind(msgRow(nonum), true)
	if p.rows[0].copy.Visible() || p.rows[0].phone.Visible() {
		t.Fatal("copy without a number")
	}
	contactCardCopy(c.Host(), gtk.BaseWidget(p.rows[0].copy), "") // no-op
	if len(toasts) != 1 {
		t.Fatal("empty number copied")
	}
	// nil Contact and an empty card fall back to the text.
	for _, m := range []model.Message{
		{ID: "n1", ChatID: "g@g.us", Kind: model.KindContact, Text: "Somebody"},
		{ID: "n2", ChatID: "g@g.us", Kind: model.KindContact, Text: "Nobody", Contact: &model.ContactCard{}},
	} {
		w.bind(msgRow(m), true)
		if gtk.BaseWidget(p.Root()).Visible() || !w.text.Visible() || p.bound {
			t.Fatalf("%s: card shown without contacts", m.ID)
		}
	}
	// Recycle to plain text and back.
	w.bind(msgRow(model.Message{ID: "t", ChatID: "g@g.us", Text: "hello"}), true)
	if gtk.BaseWidget(p.Root()).Visible() || w.text.Text() != "hello" {
		t.Fatal("text row")
	}
	w.bind(msgRow(one), true)
	if !gtk.BaseWidget(p.Root()).Visible() || part() != p {
		t.Fatal("card not reused")
	}
}

func TestContactShareCSSParses(t *testing.T) {
	testUI(t)
	css, err := embeddedCSS("file:///assets")
	if err != nil {
		t.Fatal(err)
	}
	errs, warns := loadCSSChecked(gtk.NewCSSProvider(), css)
	if len(errs) > 0 || len(warns) > 0 {
		t.Fatalf("css errors %v warnings %v", errs, warns)
	}
	data, err := cssFS.ReadFile("css/contactshare.css")
	if err != nil || !strings.Contains(css, string(data)) {
		t.Fatal("contactshare.css not embedded")
	}
}

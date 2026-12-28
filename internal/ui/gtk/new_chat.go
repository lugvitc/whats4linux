package gtkui

import (
	"context"
	"errors"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// composeDrawer shares the sidebar's width and keeps the open conversation visible.
type composeDrawer struct {
	s            *Sidebar
	h            *Host
	root         *gtk.Stack
	dir          *directory
	search       *gtk.Text
	back         func()
	stop         func()
	groupCreated func(model.Chat)
}

func (s *Sidebar) newChatButton() *gtk.Button {
	return callsButton(railNew, i18n.T("New chat"), "calls-green", s.openCompose)
}

func (s *Sidebar) updateNumberAction() {
	if s.numberAction != nil {
		s.numberAction.SetVisible(s.curTab == tabChats && len(contactShareQueryDigits(s.search.Text())) >= 6)
	}
}

func (s *Sidebar) openCompose() {
	s.closeProfile()
	if s.compose != nil {
		return
	}
	h := s.c.host()
	d := &composeDrawer{s: s, h: h, root: gtk.NewStack(), dir: newDirectory(h, false), search: newSearchText()}
	s.compose = d
	d.root.SetVhomogeneous(false)
	d.root.SetHhomogeneous(false)
	d.root.AddCSSClass(drawerPageClass)
	page, head := drawerBody(i18n.T("New chat"), s.closeCompose)
	d.back = s.closeCompose
	d.search.AddCSSClass("search-text")
	setSearchHint(d.search, i18n.T("Search name or number"))
	d.search.SetMaxLength(256)
	page.Append(dialogSearch(d.search))
	shortcuts := gtk.NewBox(gtk.OrientationVertical, 0)
	page.Append(shortcuts)
	if _, ok := h.Backend().(model.GroupManager); ok {
		shortcuts.Append(communityShortcut(i18n.T("New group"), iconNewGroup, false, d.newGroup))
	}
	if t := communitiesTabOf(h); t != nil {
		if _, ok := h.Backend().(model.CommunityManager); ok {
			shortcuts.Append(communityShortcut(i18n.T("New community"), iconNewCommunity, false, func() {
				s.ShowTab(communitiesTabID)
				t.createForm("")
			}))
		}
	}
	if _, ok := h.Backend().(model.GroupJoinService); ok {
		shortcuts.Append(communityShortcut(i18n.T("Join via link"), iconGalleryLink, false, func() { s.closeCompose(); showGroupJoin(h, model.GroupInvite{}, nil) }))
	}
	_, canLookup := h.Backend().(model.PhoneLookup)
	if canLookup {
		head.Append(callsButton(iconCallPad, i18n.T("Phone number"), "header-button", func() { d.phone(d.search.Text()) }))
	}
	number := communityShortcut(i18n.T("Chat with this number"), iconCallPad, false, func() { d.phone(d.search.Text()) })
	number.SetVisible(false)
	page.Append(number)
	d.search.ConnectChanged(func() {
		q := strings.TrimSpace(d.search.Text())
		shortcuts.SetVisible(q == "")
		number.SetVisible(canLookup && len(contactShareQueryDigits(q)) >= 6)
		d.dir.Filter(q)
	})
	d.search.ConnectActivate(func() {
		if number.Visible() {
			d.phone(d.search.Text())
			return
		}
		d.dir.activate(0)
	})
	d.dir.root.SetVExpand(true)
	page.Append(d.dir.root)
	d.root.AddNamed(page, "contacts")
	s.composeStack.AddNamed(d.root, "compose")
	showDrawerPage(s.composeStack, "compose", "home")
	d.dir.Shown()
	d.search.GrabFocus()
}

func drawerBody(title string, back func()) (*gtk.Box, *gtk.Box) {
	page := gtk.NewBox(gtk.OrientationVertical, 0)
	page.AddCSSClass(drawerPageClass)
	page.AddCSSClass("contact-drawer")
	head := gtk.NewBox(gtk.OrientationHorizontal, 8)
	head.AddCSSClass("community-topbar")
	head.Append(callsButton(iconGoBack, i18n.T("Back"), "header-button", back))
	label := newRowLabel("community-top-name")
	label.SetText(title)
	label.SetHExpand(true)
	head.Append(label)
	page.Append(head)
	return page, head
}

func (d *composeDrawer) contacts() {
	if d.stop != nil {
		d.stop()
		d.stop = nil
	}
	d.back = d.s.closeCompose
	showDrawerPage(d.root, "contacts", "contacts")
	d.search.GrabFocus()
}

func (d *composeDrawer) push(name string, page gtk.Widgetter, back func()) {
	if old := d.root.ChildByName(name); old != nil {
		d.root.Remove(old)
	}
	d.back = back
	d.root.AddNamed(page, name)
	showDrawerPage(d.root, name, "contacts")
}

func (s *Sidebar) closeCompose() {
	d := s.compose
	if d == nil {
		return
	}
	s.compose = nil
	if d.stop != nil {
		d.stop()
	}
	d.dir.Hidden()
	jumpDrawerPage(s.composeStack, "home")
	s.composeStack.Remove(d.root)
}

func (d *composeDrawer) phone(initial string) {
	svc, ok := d.h.Backend().(model.PhoneLookup)
	if !ok {
		return
	}
	page, _ := drawerBody(i18n.T("Phone number"), d.contacts)
	content := gtk.NewBox(gtk.OrientationVertical, 14)
	content.AddCSSClass("phone-pad")
	entry := gtk.NewEntry()
	entry.SetPlaceholderText(i18n.T("Phone number"))
	entry.SetInputPurpose(gtk.InputPurposePhone)
	entry.SetMaxLength(40)
	content.Append(entry)
	hint := gtk.NewLabel("")
	hint.SetWrap(true)
	hint.AddCSSClass("info-muted")
	content.Append(hint)
	for i, keys := range []string{"123", "456", "789", "+0⌫"} {
		row := gtk.NewBox(gtk.OrientationHorizontal, 4)
		row.SetHomogeneous(true)
		for col, key := range keys {
			btn := gtk.NewButton()
			btn.AddCSSClass("phone-digit")
			box := gtk.NewBox(gtk.OrientationVertical, 2)
			digit := gtk.NewLabel(string(key))
			digit.AddCSSClass("phone-numeral")
			box.Append(digit)
			letters := []string{"", "ABC", "DEF", "GHI", "JKL", "MNO", "PQRS", "TUV", "WXYZ", "", "", ""}[i*3+col]
			sub := gtk.NewLabel(letters)
			sub.AddCSSClass("info-muted")
			box.Append(sub)
			btn.SetChild(box)
			if key == '⌫' {
				setAccessibleLabel(btn, i18n.T("Backspace"))
			}
			btn.ConnectClicked(func() {
				if key == '⌫' {
					entry.Delegate().Emit("backspace")
				} else {
					entry.Delegate().Emit("insert-at-cursor", string(key))
				}
				entry.GrabFocusWithoutSelecting()
			})
			row.Append(btn)
		}
		content.Append(row)
	}
	var generation int
	var cancel context.CancelFunc
	reset := func() {
		generation++
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	d.stop = reset
	submit := gtk.NewButtonWithLabel(i18n.T("Start chat"))
	submit.AddCSSClass("tab-action")
	submit.SetHAlign(gtk.AlignCenter)
	change := func() {
		reset()
		hint.SetText(i18n.T("Enter a phone number to start a chat"))
		submit.SetSensitive(len(contactShareQueryDigits(entry.Text())) >= 6)
	}
	entry.ConnectChanged(change)
	change()
	if contactShareQueryDigits(initial) != "" {
		entry.SetText(initial)
		entry.SetPosition(-1)
	}
	submit.ConnectClicked(func() {
		if !submit.Sensitive() {
			return
		}
		submit.SetSensitive(false)
		hint.SetText(i18n.T("Checking number…"))
		q, gen, post := entry.Text(), generation, hostPost(d.h)
		ctx, stop := context.WithTimeout(ctxOf(d.h.c), contactShareTimeout)
		cancel = stop
		go func() {
			defer stop()
			c, err := svc.LookupPhone(ctx, q)
			post(func() {
				if d.s.compose != d || gen != generation {
					return
				}
				submit.SetSensitive(true)
				switch {
				case errors.Is(err, model.ErrNotFound):
					hint.SetText(i18n.T("This number isn’t on WhatsApp."))
				case errors.Is(err, model.ErrInvalid):
					hint.SetText(i18n.T("Check the number and include the country code."))
				case err != nil || c.JID == "":
					hint.SetText(i18n.T("Couldn’t check this number. Try again."))
				default:
					d.s.closeCompose()
					d.s.search.SetText("")
					d.s.ShowArchived(false)
					d.h.SelectChatWith(model.Chat{ID: c.JID, Name: c.DisplayName(), Kind: model.ChatDirect})
				}
			})
		}()
	})
	entry.ConnectActivate(func() { submit.Emit("clicked") })
	content.Append(submit)
	page.Append(vScrollable(content))
	d.push("number", page, d.contacts)
	entry.GrabFocusWithoutSelecting()
}

package gtkui

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/nyaruka/phonenumbers"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

func channelScroller(child gtk.Widgetter) *gtk.ScrolledWindow {
	s := gtk.NewScrolledWindow()
	s.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	if child != nil {
		s.SetChild(child)
	}
	return s
}

func channelDialogCard(width int) *gtk.Box {
	card := gtk.NewBox(gtk.OrientationVertical, 16)
	card.SetHAlign(gtk.AlignCenter)
	card.SetVAlign(gtk.AlignCenter)
	card.SetSizeRequest(width, -1)
	card.AddCSSClass("channel-dialog")
	return card
}

func (d *channelBrowser) chooseRegion() {
	const id = "channel-region"
	h := d.tab.h
	closePage := func() { h.ClosePage(id) }
	card := channelDialogCard(436)
	head := gtk.NewBox(gtk.OrientationHorizontal, 6)
	head.Append(callsButton(iconSidePanelClose, i18n.T("Close"), "header-button", closePage))
	head.Append(callsLabel(i18n.T("Region"), "chat-name"))
	card.Append(head)
	search := newSearchText()
	search.AddCSSClass("search-text")
	setSearchHint(search, i18n.T("Search"))
	card.Append(dialogSearch(search))
	list := gtk.NewListBox()
	list.AddCSSClass("channel-regions")
	list.SetSelectionMode(gtk.SelectionNone)
	scroll := channelScroller(list)
	scroll.SetMinContentHeight(290)
	scroll.SetMaxContentHeight(510)
	scroll.SetPropagateNaturalHeight(true)
	card.Append(scroll)
	type country struct{ code, name string }
	var countries []country
	names := display.English.Regions()
	for code := range phonenumbers.GetSupportedRegions() {
		r, err := language.ParseRegion(code)
		if err == nil && r.IsCountry() {
			countries = append(countries, country{code, names.Name(r)})
		}
	}
	slices.SortFunc(countries, func(a, b country) int { return strings.Compare(a.name, b.name) })
	var selected *gtk.ListBoxRow
	var rows []*gtk.ListBoxRow
	var group *gtk.CheckButton
	for _, c := range countries {
		row := gtk.NewListBoxRow()
		box := gtk.NewBox(gtk.OrientationHorizontal, 22)
		box.AddCSSClass("channel-country")
		radio := gtk.NewCheckButton()
		if group == nil {
			group = radio
		} else {
			radio.SetGroup(group)
		}
		radio.SetActive(c.code == d.region)
		radio.SetCanTarget(false)
		radio.SetFocusable(false)
		radio.AddCSSClass("region-radio")
		box.Append(radio)
		label := callsLabel(c.name, "chat-name")
		label.SetHExpand(true)
		box.Append(label)
		if c.code == d.region {
			selected = row
			row.AddCSSClass("current")
		}
		row.SetChild(box)
		rows = append(rows, row)
		list.Append(row)
	}
	list.ConnectRowActivated(func(row *gtk.ListBoxRow) {
		region := countries[row.Index()].code
		closePage()
		if region != d.region && d.tab.shown {
			d.region = region
			d.sections = nil
			d.cached = model.ChannelPage{}
			d.cachedAt = time.Time{}
			d.loadSuggestions()
			d.listingPage()
		}
	})
	search.ConnectChanged(func() {
		q := strings.ToLower(strings.TrimSpace(search.Text()))
		for i, c := range countries {
			rows[i].SetVisible(strings.Contains(strings.ToLower(c.name), q) || strings.ToLower(c.code) == q)
		}
		scroll.VAdjustment().SetValue(0)
	})
	search.ConnectActivate(func() {
		for _, r := range rows {
			if r.Visible() {
				r.Activate()
				return
			}
		}
	})
	if selected != nil {
		adj := scroll.VAdjustment()
		pending := true
		adj.ConnectChanged(func() {
			if pending && adj.Upper() > adj.PageSize() && adj.PageSize() > 0 {
				pending = false
				// Wait until the viewport has allocated the country rows.
				glib.IdleAdd(func() {
					if scroll.Mapped() && search.Text() == "" {
						adj.SetValue(float64(selected.Allocation().Y()))
					}
				})
			}
		})
	}
	h.ShowPage(FullPage{ID: id, Body: newDialogBackdrop(card, closePage), Fade: true})
	search.GrabFocus()
}

func (d *channelBrowser) create() {
	if d.svc == nil {
		return
	}
	const id = "channel-creation"
	h := d.tab.h
	active, busy := true, false
	closePage := func() {
		if !busy {
			h.ClosePage(id)
		}
	}
	card := channelDialogCard(500)
	card.AddCSSClass("channel-create")
	intro := gtk.NewBox(gtk.OrientationVertical, 22)
	banner := gtk.NewBox(gtk.OrientationHorizontal, 0)
	banner.SetHAlign(gtk.AlignCenter)
	wave := iconDef{24, "M20 2a17 17 0 0 0 0 20l1.5-1A15 15 0 0 1 21.5 3ZM15 0a20 20 0 0 0 0 24l1.5-1A18 18 0 0 1 16.5 1Z"}
	banner.Append(newIcon(wave, 60, "channel-wave"))
	banner.Append(newIcon(channelGlyph, 74, "channel-illustration"))
	banner.Append(newIcon(iconDef{24, "M4 2a17 17 0 0 1 0 20l-1.5-1A15 15 0 0 0 2.5 3ZM9 0a20 20 0 0 1 0 24l-1.5-1A18 18 0 0 0 7.5 1Z"}, 60, "channel-wave"))
	intro.Append(banner)
	title := callsLabel(i18n.T("Create a channel to reach unlimited followers"), "channel-dialog-title")
	title.SetXAlign(.5)
	title.SetJustify(gtk.JustifyCenter)
	intro.Append(title)
	for _, v := range []struct {
		icon        iconDef
		title, desc string
	}{
		{iconDef{24, "M12 2a10 10 0 1 1 0 20a10 10 0 1 1 0-20ZM12 4v5H8v4H4a8 8 0 0 0 8 7v-4h4v-4h4a8 8 0 0 0-8-8Z"}, i18n.T("Anyone can discover your channel"), i18n.T("Channels are public, so anyone can find them and see 30 days of history.")},
		{iconDef{24, "M2 4l2-2 18 18-2 2-3-3C10 22 4 18 1 12l4-5ZM9 5C15 3 21 8 23 12l-3 4-3-3a5 5 0 0 0-5-5Z"}, i18n.T("People see your channel, not you"), i18n.T("Followers can’t see your phone number, profile picture or name, but other admins can.")},
		{iconDef{24, "M12 2l9 4v6q-1 7-9 10-8-3-9-10V6Z"}, i18n.T("You’re responsible for your channel"), i18n.T("Your channel needs to follow WhatsApp’s guidelines and is reviewed against them.")},
	} {
		row := gtk.NewBox(gtk.OrientationHorizontal, 20)
		row.Append(newIcon(v.icon, 24, "channel-intro-icon"))
		col := gtk.NewBox(gtk.OrientationVertical, 4)
		col.Append(callsLabel(v.title, "chat-name"))
		text := callsLabel(v.desc, "chat-preview")
		text.SetMaxWidthChars(43)
		col.Append(text)
		row.Append(col)
		intro.Append(row)
	}
	form := gtk.NewBox(gtk.OrientationVertical, 16)
	form.Append(callsLabel(i18n.T("Create channel"), "channel-dialog-title"))
	var picture []byte
	pick := gtk.NewButton()
	pick.SetHAlign(gtk.AlignCenter)
	pick.AddCSSClass("group-picture")
	pick.SetChild(newIcon(iconDef{24, iconAttachPhotos}, 40, ""))
	setAccessibleLabel(pick, i18n.T("Add channel photo"))
	pick.ConnectClicked(func() {
		chooseProfilePhoto(i18n.T("Channel photo"), h, ctxOf(h.c), form, func(img decodedImage, photo []byte) {
			if !active {
				return
			}
			picture = photo
			avatar := NewAvatar(nil, "", "", 98)
			avatar.showTexture(texPaintable(memoryTexture(img)))
			pick.SetChild(avatar.Root)
		})
	})
	form.Append(pick)
	name := gtk.NewEntry()
	name.AddCSSClass("calls-number")
	name.SetMaxLength(100)
	name.SetPlaceholderText(i18n.T("Channel name"))
	form.Append(name)
	form.Append(callsLabel(i18n.T("Description (optional)"), "chat-preview"))
	desc := gtk.NewTextView()
	desc.SetWrapMode(gtk.WrapWordChar)
	desc.AddCSSClass("group-description")
	form.Append(desc)
	feedback := callsLabel("", "chat-preview")
	feedback.SetVisible(false)
	form.Append(feedback)
	stack := gtk.NewStack()
	stack.SetVhomogeneous(false)
	stack.AddNamed(intro, "intro")
	stack.AddNamed(form, "form")
	body := channelScroller(stack)
	body.SetPropagateNaturalHeight(true)
	body.SetMaxContentHeight(410)
	card.Append(body)
	controls := gtk.NewBox(gtk.OrientationHorizontal, 12)
	controls.SetHAlign(gtk.AlignEnd)
	cancel := gtk.NewButtonWithLabel(i18n.T("Close"))
	cancel.AddCSSClass("channel-link")
	cancel.ConnectClicked(closePage)
	controls.Append(cancel)
	submit := gtk.NewButtonWithLabel(i18n.T("Continue"))
	submit.AddCSSClass("tab-action")
	controls.Append(submit)
	card.Append(controls)
	name.ConnectChanged(func() { submit.SetSensitive(!busy && strings.TrimSpace(name.Text()) != "") })
	submit.ConnectClicked(func() {
		if busy || !active {
			return
		}
		if stack.VisibleChildName() == "intro" {
			stack.SetVisibleChildName("form")
			submit.SetLabel(i18n.T("Create channel"))
			submit.SetSensitive(false)
			name.GrabFocus()
			return
		}
		buf := desc.Buffer()
		description := strings.TrimSpace(buf.Text(buf.StartIter(), buf.EndIter(), false))
		if utf8.RuneCountInString(description) > 2048 {
			feedback.SetText(i18n.T("Keep your description under 2,049 characters."))
			feedback.SetVisible(true)
			return
		}
		title, photo := strings.TrimSpace(name.Text()), picture
		if title == "" {
			return
		}
		busy = true
		submit.GrabFocus()
		card.SetSensitive(false)
		feedback.SetText(i18n.T("Creating channel…"))
		feedback.SetVisible(true)
		type outcome struct {
			chat model.Chat
			err  error
		}
		runInfoCall(h, func(ctx context.Context) outcome {
			chat, err := d.svc.CreateChannel(ctx, title, description, photo)
			return outcome{chat, err}
		}, func(r outcome) {
			busy = false
			if !active {
				return
			}
			if r.err != nil {
				card.SetSensitive(true)
				feedback.SetText(i18n.T("Couldn’t create this channel. Check your connection and channel eligibility."))
				return
			}
			closePage()
			if d.tab.shown {
				d.setSearch("")
				d.tab.Filter("")
				d.tab.load()
				h.SelectChatWith(r.chat)
			}
		})
	})
	h.ShowPage(FullPage{ID: id, Body: newDialogBackdrop(card, closePage), Fade: true, OnClose: func() { active = false; picture = nil }})
	cancel.GrabFocus()
}

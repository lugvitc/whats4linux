package gtkui

// Who asks to be let into a call that we joined by a link: on the card with
// "Let in" and "Decline" for each of them, and in a notification or a toast
// when the user does not see the card.

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callGuestsHeight is the height of the longest list: three people and a half.
const callGuestsHeight = 126

// callGuestsOf is who waits to be let into c.
func callGuestsOf(c model.Call) []model.CallPerson {
	if !callMuteVisible(c) {
		return nil
	}
	return c.Waiting
}

// callGuestsText says that people wait, and who.
func callGuestsText(people []model.CallPerson) (title, names string) {
	if len(people) == 1 {
		return i18n.Tf("%s wants to join the call", callPersonName(people[0])), ""
	}
	all := make([]string, len(people))
	for i, p := range people {
		all[i] = callPersonName(p)
	}
	return i18n.Tf("%d people want to join the call", len(people)), strings.Join(all, ", ")
}

// callGuests is the part of the card with the people who wait. Main thread only.
type callGuests struct {
	o       *callOverlay
	root    *gtk.Box
	head    *gtk.Label
	list    *gtk.Box
	rows    []*callGuestRow
	avatars *Context
	callID  string
}

// callGuestRow stays with its person for good: a click must never let somebody
// else in.
type callGuestRow struct {
	id, jid        string
	root           *gtk.Box
	avatar         *Avatar
	name           *gtk.Label
	guest          *gtk.Label // that they are one, under the name
	person         model.CallPerson
	buttons        *gtk.Box
	letIn, decline *gtk.Button
	doing          *gtk.Label // instead of the buttons while WhatsApp is asked
}

func newCallGuests(o *callOverlay) *callGuests {
	g := &callGuests{o: o, avatars: limitedAvatarContext(o.h.Context(), callCtx(o.h))}
	g.root = gtk.NewBox(gtk.OrientationVertical, 4)
	g.root.AddCSSClass("call-guests")
	g.root.SetVisible(false)
	g.head = callsLabel("", "call-guests-head")
	g.root.Append(g.head)
	g.list = gtk.NewBox(gtk.OrientationVertical, 0)
	scroll := vScrollable(g.list)
	scroll.SetCanFocus(true) // the buttons come later (tabThrough)
	scroll.AddCSSClass("call-people-scroll")
	followUIScale(scroll, func(percent int) {
		scroll.SetMaxContentHeight(scaleSize(callGuestsHeight, percent))
		scroll.SetMinContentHeight(scaleSize(callPersonHeight, percent))
	})
	g.root.Append(scroll)
	return g
}

// show shows who waits for c, those who came first on top, and returns who is
// new.
func (g *callGuests) show(c model.Call) (news []string) {
	people := callGuestsOf(c)
	if callLinkService(g.o.h) == nil {
		people = nil
	}
	if c.ID != g.callID {
		g.keep(nil)
		g.callID = c.ID
	}
	g.keep(people)
	for _, p := range people {
		i := slices.IndexFunc(g.rows, func(r *callGuestRow) bool { return r.id == p.ID })
		if i < 0 {
			i = len(g.rows)
			g.rows = append(g.rows, g.newRow(p.ID))
			g.list.Append(g.rows[i].root)
			title, _ := callGuestsText([]model.CallPerson{p})
			news = append(news, title)
		}
		g.rows[i].bind(p, jobsOf(g.avatars))
	}
	if len(people) > 0 {
		title, _ := callGuestsText(people)
		if len(people) == 1 {
			title = i18n.T("Wants to join the call") // the name is right under it
		}
		g.head.SetText(title)
	}
	g.root.SetVisible(len(people) > 0)
	return news
}

// keep drops the rows of all but these people.
func (g *callGuests) keep(people []model.CallPerson) {
	g.rows = slices.DeleteFunc(g.rows, func(r *callGuestRow) bool {
		if slices.ContainsFunc(people, func(p model.CallPerson) bool { return p.ID == r.id }) {
			return false
		}
		g.leaveFocus(r)
		jobsOf(g.avatars).remove(r.jid)
		g.list.Remove(r.root)
		return true
	})
}

// leaveFocus moves the focus out of r. Not to the next person: a key pressed
// twice would let them in as well.
func (g *callGuests) leaveFocus(r *callGuestRow) {
	if g.o.hasFocus(&r.root.Widget) {
		g.o.chevron.GrabFocus()
	}
}

func (g *callGuests) newRow(id string) *callGuestRow {
	r := &callGuestRow{id: id}
	who := gtk.NewBox(gtk.OrientationHorizontal, 8)
	r.avatar = NewAvatar(g.avatars, "", "", callPersonAvatar)
	who.Append(r.avatar.Root)
	r.name = gtk.NewLabel("")
	r.name.SetXAlign(0)
	r.name.SetEllipsize(pango.EllipsizeEnd)
	r.guest = callsLabel(i18n.T("Guest"), "call-person-state")
	names := gtk.NewBox(gtk.OrientationVertical, 0)
	names.SetHExpand(true)
	names.SetVAlign(gtk.AlignCenter)
	names.Append(r.name)
	names.Append(r.guest)
	who.Append(names)
	r.buttons = gtk.NewBox(gtk.OrientationHorizontal, 6)
	mk := func(label, class string, admit bool) *gtk.Button {
		b := gtk.NewButtonWithLabel(label)
		b.AddCSSClass("call-guest-button")
		b.AddCSSClass(class)
		b.ConnectClicked(func() { g.answer(r, admit) })
		r.buttons.Append(b)
		return b
	}
	r.decline = mk(i18n.T("Decline"), "call-guest-decline", false)
	r.letIn = mk(i18n.T("Let in"), "call-guest-let-in", true)
	r.doing = gtk.NewLabel("")
	r.doing.AddCSSClass("call-person-state")
	r.doing.SetVisible(false)
	end := gtk.NewBox(gtk.OrientationHorizontal, 0)
	end.SetHAlign(gtk.AlignEnd)
	end.SetVAlign(gtk.AlignCenter)
	end.Append(r.buttons)
	end.Append(r.doing)
	r.root = newReflowColumns(2, who, end) // the buttons go under a name that has no room
	r.root.AddCSSClass("call-person")
	return r
}

func (r *callGuestRow) bind(p model.CallPerson, jobs *avatarJobs) {
	if p == r.person {
		return
	}
	r.person = p
	name := callPersonName(p)
	jobs.remove(r.jid)
	jobs.add(p.JID)
	r.jid = p.JID
	r.avatar.Update(p.JID, name)
	r.root.SetTooltipText(name)
	setAccessibleLabel(r.letIn, i18n.Tf("Let %s in", name))
	setAccessibleLabel(r.decline, i18n.Tf("Decline %s", name))
	marked := p.Guest && p.Name != ""
	if marked {
		name = p.Name
	}
	r.name.SetText(name)
	r.guest.SetVisible(marked)
}

// setDoing says what is being done about r instead of offering it; "" = nothing.
func (r *callGuestRow) setDoing(text string) {
	r.doing.SetText(text)
	r.doing.SetVisible(text != "")
	r.buttons.SetVisible(text == "")
}

// answer lets r in or not, which WhatsApp takes seconds to confirm. Their row
// goes with the next state of the call; if it was not confirmed it stays, and the
// user can choose again.
func (g *callGuests) answer(r *callGuestRow, admit bool) {
	ls := callLinkService(g.o.h)
	if ls == nil || r.doing.Visible() {
		return
	}
	g.leaveFocus(r)
	doing := i18n.T("Declining…")
	if admit {
		doing = i18n.T("Letting in…")
	}
	r.setDoing(doing)
	ctl, id := g.o.ctl, g.callID
	go func() {
		ctx, cancel := context.WithTimeout(callCtx(g.o.h), callLinkTimeout)
		err := ls.AdmitToCall(ctx, id, r.id, admit)
		cancel()
		hostPost(g.o.h)(func() {
			r.setDoing("")
			if err == nil || errors.Is(err, model.ErrNotFound) { // or they gave up
				return
			}
			log.Printf("call: answer who waits (let in: %v): %v", admit, err)
			if ctl.call.ID == id && callInProgress(ctl.call) {
				ctl.h.Toast(callGuestProblem(err, callPersonName(r.person), admit))
			}
		})
	}()
}

func callGuestProblem(err error, name string, admit bool) string {
	switch {
	case errors.Is(err, model.ErrCallUnclear) && admit:
		return i18n.Tf("It isn't clear whether %s was let in. See who is still waiting.", name)
	case errors.Is(err, model.ErrCallUnclear):
		return i18n.Tf("It isn't clear whether %s was declined. See who is still waiting.", name)
	case isOffline(err):
		return i18n.T("You're offline")
	case admit:
		return i18n.Tf("Couldn't let %s in", name)
	}
	return i18n.Tf("Couldn't decline %s", name)
}

// callGuestNews is what the user was told about who waits.
type callGuestNews struct {
	callID string
	told   []string // CallPerson.IDs
	shown  bool     // the notification of callID
}

func callGuestsNotificationID(callID string) string { return "call-guests:" + callID }

// updateGuests tells a user who does not see the card about people who began to
// wait.
func (ctl *callCtl) updateGuests() {
	c := ctl.call
	people := callGuestsOf(c)
	if c.ID != ctl.guests.callID || len(people) == 0 {
		ctl.dropGuestNews()
	}
	if len(people) == 0 || ctl.down || callLinkService(ctl.h) == nil {
		return
	}
	news := false
	ids := make([]string, len(people))
	for i, p := range people {
		ids[i] = p.ID
		news = news || !slices.Contains(ctl.guests.told, p.ID)
	}
	ctl.guests.callID, ctl.guests.told = c.ID, ids // who left and comes again is news
	if news && !soundsMuted(ctl.h) {
		ctl.tellGuests(callGuestsText(people))
	}
}

func (ctl *callCtl) tellGuests(title, names string) {
	if callWindowActive(ctl.h) {
		if ctl.overlay == nil || pageCovers(ctl.h, ctl.overlay.root) {
			ctl.h.Toast(title)
		}
		return
	}
	app := callApp(ctl.h)
	if app == nil || !ctl.h.Prefs().CallNotifications {
		return
	}
	ctl.guests.shown = true
	callSend(ctl.h, app, callNotice{ID: callGuestsNotificationID(ctl.guests.callID), Title: title, Body: names, Quiet: true})
}

// takeGuestNotice takes the notification back: nobody waits any more, or the
// user looks at the window.
func (ctl *callCtl) takeGuestNotice() {
	if app := callApp(ctl.h); ctl.guests.shown && app != nil {
		callTakeBack(ctl.h, app, callGuestsNotificationID(ctl.guests.callID))
	}
	ctl.guests.shown = false
}

func (ctl *callCtl) dropGuestNews() {
	ctl.takeGuestNotice()
	ctl.guests = callGuestNews{}
}

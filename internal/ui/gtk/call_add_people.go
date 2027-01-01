package gtkui

// More people for a running call: a button on the call card opens the picker of
// group calls (call_group_dialog.go) with the group's members and our contacts,
// and one in the list of people rings somebody again who is not in the call.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// callAdder and callRinger are the parts of model.CallPeopleService used here.
type callAdder interface {
	AddToCall(ctx context.Context, callID string, jids []string) error
}

type callRinger interface {
	RingAgain(ctx context.Context, callID, personID string) error
}

func registerCallPeople() {
	registerCallAction(CallAction{ID: "add-people", Order: 10, Icon: iconCallPerson, Label: "Add people",
		Visible: func(h *Host, c model.Call) bool {
			_, ok := h.Backend().(callAdder)
			return ok && c.State == model.CallStateActive
		},
		Activate: func(h *Host, c model.Call, _ *gtk.Button) { openCallAddDialog(h, c) }})
	registerEventHandler(model.EventCall, "call-add-people", func(h *Host, ev model.Event) {
		if d := groupCallStateOf(h).dialog; d != nil && d.add != nil && ev.Call != nil {
			d.follow(*ev.Call)
		}
	})
}

// callAdd is what the picker knows when it adds people to a running call.
type callAdd struct {
	call    model.Call // as it is now
	members int        // the group's members come first; the rest are contacts
}

// presence says what somebody does in the call, "" for nothing: they can be
// added.
func (a *callAdd) presence(jid string) string {
	if a.call.Group == nil {
		if callSameUser(jid, a.call.PeerJID) || callSameUser(jid, a.call.ChatJID) {
			return i18n.T("In the call")
		}
		return ""
	}
	for _, p := range a.call.Group.People {
		if p.State != model.CallPersonLeft && (callSameUser(jid, p.JID) || callSameUser(jid, p.ID)) {
			if p.State == model.CallPersonRinging {
				return callPersonState(p)
			}
			return i18n.T("In the call")
		}
	}
	return ""
}

// room is how many more people the call can have.
func (a *callAdd) room() int {
	if a.call.Group == nil {
		return model.MaxGroupCall - 1
	}
	n := model.MaxGroupCall
	for _, p := range a.call.Group.People {
		if p.State != model.CallPersonLeft {
			n--
		}
	}
	return max(n, 0)
}

// find searches all; contacts have a heading when members stand above them.
func (a *callAdd) find(all []model.Member, query string) []model.Member {
	members, contacts := view.FilterMembers(all[:a.members], query), view.FilterMembers(all[a.members:], query)
	if len(members) > 0 && len(contacts) > 0 {
		members = append(members, model.Member{Name: i18n.T("Other contacts")})
	}
	return append(members, contacts...)
}

// openCallAddDialog asks whom to add to c. Main thread.
func openCallAddDialog(h *Host, c model.Call) *groupCallDialog {
	d := &groupCallDialog{h: h, add: &callAdd{call: c}}
	ctx := d.open()
	if ctx == nil {
		return nil
	}
	group, self := "", h.SelfJID()
	if c.Group != nil {
		group = c.Group.JID
	}
	go func() {
		ctx, cancel := context.WithTimeout(ctx, membersTimeout)
		defer cancel()
		people, members, err := callAddPeople(ctx, h.Backend(), group, self)
		hostPost(h)(func() {
			d.add.members = members
			d.setMembers(people, err)
		})
	}()
	return d
}

// callAddPeople lists whom to offer: the members of group (if any; the first
// members of people), then the other contacts. An error only when there is
// nobody.
func callAddPeople(ctx context.Context, backend any, group, self string) (people []model.Member, members int, err error) {
	seen := map[string]bool{}
	add := func(m model.Member) {
		if m.JID != "" && !seen[m.JID] && !callSameUser(m.JID, self) {
			seen[m.JID] = true
			people = append(people, m)
		}
	}
	if gm, ok := backend.(model.GroupMembers); ok && group != "" {
		var list []model.Member
		list, err = gm.GroupMembers(ctx, group)
		for _, m := range view.SortMembers(list, self) {
			add(m)
		}
	}
	members = len(people)
	if cs, ok := backend.(model.ContactShare); ok {
		list, cerr := cs.ShareableContacts(ctx)
		err = errors.Join(err, cerr)
		contacts := make([]model.Member, len(list))
		for i, c := range list {
			contacts[i] = model.Member{JID: c.JID, Name: cmp.Or(c.FullName, c.PushName), Phone: c.Phone}
		}
		for _, m := range view.SortMembers(contacts, self) { // those without a name come last
			add(m)
		}
	}
	if err != nil && len(people) > 0 {
		log.Printf("call: people to add: %v", err)
		err = nil
	}
	return people, members, err
}

// follow keeps the picker up to date with the call, and closes it with it.
func (d *groupCallDialog) follow(c model.Call) {
	if c.ID != d.add.call.ID || c.State != model.CallStateActive {
		d.close()
		return
	}
	d.add.call = c
	if d.cancel == nil { // else those picked ring because of us, and may be needed for another try
		for jid := range d.picked {
			if d.add.presence(jid) != "" {
				delete(d.picked, jid)
			}
		}
	}
	d.render()
}

// syncPresence marks r when that person is in the call already.
func (d *groupCallDialog) syncPresence(r *groupCallRow) {
	in := d.add.presence(r.jid)
	if in != "" {
		r.sub.SetText(in)
		r.check.SetActive(true)
		r.check.SetSensitive(false)
	} else if r.pos >= 0 && r.pos < len(d.shown) {
		r.sub.SetText(view.MemberSubtitle(d.shown[r.pos], ""))
	}
	r.sub.SetVisible(r.sub.Text() != "")
	setClass(&r.box.Widget, "in-call", in != "")
}

// addPicked rings who is picked, off the main thread. Closing the picker calls
// it off as long as nobody rings.
func (d *groupCallDialog) addPicked() {
	a, ok := d.h.Backend().(callAdder)
	if !ok {
		d.fail(i18n.T("Calls aren't available"))
		return
	}
	who, names := d.chosen()
	call := d.add.call.ID
	ctx, cancel := context.WithTimeout(callCtx(d.h), groupCallTimeout)
	d.cancel = cancel
	d.errLabel.SetVisible(false)
	d.render()
	go func() {
		err := a.AddToCall(ctx, call, who)
		cancel()
		hostPost(d.h)(func() { d.added(names, err) })
	}()
}

func (d *groupCallDialog) added(names []string, err error) {
	d.cancel = nil
	if d.closed {
		return // called off, or the call ended
	}
	if err != nil {
		log.Printf("call: add people: %v", err)
		d.follow(d.add.call)
		d.fail(callAddError(err))
		return
	}
	d.close()
	if d.add.call.Group == nil { // the card shows them once the call is a group call
		who := strings.Join(names, ", ")
		if n := len(names); n > 2 {
			who = fmt.Sprintf(i18n.N("%d person", "%d people", n), n)
		}
		d.h.Toast(i18n.Tf("Ringing: %s", who))
	}
}

func callAddError(err error) string {
	switch {
	case errors.Is(err, model.ErrUnsupported):
		return i18n.T("Calls aren't available")
	case isOffline(err):
		return i18n.T("You're offline")
	case errors.Is(err, model.ErrTooFewReachable):
		return i18n.T("None of them can be called right now")
	case errors.Is(err, model.ErrInvalid):
		return i18n.Tf("A group call can have up to %d other people", model.MaxGroupCall)
	}
	return i18n.T("Couldn't add them to the call")
}

// callRingButton rings one person of the open list again. Main thread only.
type callRingButton struct {
	h       *Host
	btn     *gtk.Button
	id      string
	name    string
	ringing string // the person being rung (""): not twice
}

func newCallRingButton(h *Host) *callRingButton {
	b := &callRingButton{h: h, btn: gtk.NewButton()}
	b.btn.AddCSSClass("call-ring-again")
	b.btn.SetVAlign(gtk.AlignCenter)
	b.btn.SetFocusOnClick(false) // it goes away while it rings
	b.btn.SetChild(newIcon(iconChatPhone, 14, ""))
	b.btn.SetTooltipText(i18n.T("Ring again"))
	b.btn.ConnectClicked(b.ring)
	return b
}

func (b *callRingButton) bind(p model.CallPerson) {
	b.id, b.name = p.ID, callPersonName(p)
	_, ok := b.h.Backend().(callRinger)
	b.btn.SetVisible(ok && p.State == model.CallPersonLeft && !p.Guest && // a guest has no phone to ring
		callCtlOf(b.h).call.State == model.CallStateActive)
	b.btn.SetSensitive(b.ringing != b.id)
	setAccessibleLabel(b.btn, i18n.Tf("Ring %s again", b.name))
}

func (b *callRingButton) ring() {
	r, ok := b.h.Backend().(callRinger)
	if !ok || b.ringing == b.id {
		return
	}
	ctl, id, name := callCtlOf(b.h), b.id, b.name
	gen, call := ctl.gen, ctl.call.ID
	b.ringing = id
	b.btn.SetSensitive(false)
	go func() {
		ctx, cancel := context.WithTimeout(callCtx(b.h), groupCallTimeout)
		defer cancel()
		err := r.RingAgain(ctx, call, id)
		hostPost(b.h)(func() {
			if b.ringing == id { // else the row has moved on to somebody else
				b.ringing = ""
			}
			b.btn.SetSensitive(b.ringing != b.id)
			if err == nil {
				return
			}
			log.Printf("call: ring again: %v", err)
			if gen == ctl.gen && call == ctl.call.ID && callInProgress(ctl.call) {
				b.h.Toast(callRingError(name, err))
			}
		})
	}()
}

func callRingError(name string, err error) string {
	switch {
	case errors.Is(err, model.ErrUnsupported):
		return i18n.T("Calls aren't available")
	case isOffline(err):
		return i18n.T("You're offline")
	}
	return i18n.Tf("Couldn't ring %s", name)
}

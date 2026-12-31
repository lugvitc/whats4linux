package gtkui

// Whom to call in a group: its members with check marks, everybody preselected
// unless they are more than a call may have. The dialog stays until the call
// rings, so that nothing is placed after it was closed and a failure can be
// tried again.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

const (
	// groupCallTimeout bounds PlaceGroupCall: the devices of everybody are
	// looked up first.
	groupCallTimeout = time.Minute
	groupCallExtKey  = "call.group"
)

type groupCallState struct{ dialog *groupCallDialog }

func groupCallStateOf(h *Host) *groupCallState {
	return hostExt(h, groupCallExtKey, func() *groupCallState { return &groupCallState{} })
}

type groupCallDialog struct {
	h     *Host
	chat  model.Chat
	video bool
	gen   uint64 // callCtl.gen when it opened: the account
	modal *pollModal
	add   *callAdd // it adds people to a running call (call_add_people.go; nil: it places one)

	search      *gtk.Text
	hint        *gtk.Label
	everybody   *gtk.Button // picks all who are shown, or none of them
	errLabel    *gtk.Label
	stack       *gtk.Stack
	spinner     *gtk.Spinner
	empty       *gtk.Label
	keys        *gtk.StringList
	list        *gtk.ListView
	rows        map[uintptr]*groupCallRow
	spaceKeys   *gtk.EventControllerKey
	summary     *gtk.Label
	call        *gtk.Button
	voice       *gtk.Button // the same without video, beside it
	avatars     *Context
	stopAvatars context.CancelFunc

	all, shown []model.Member
	picked     map[string]bool
	loaded     bool
	loadErr    error
	cancel     context.CancelFunc // of the call being placed (nil: none)
	placing    bool               // that one has video
	closed     bool
}

type groupCallRow struct {
	item      *gtk.ListItem
	box       *gtk.Box
	check     *gtk.CheckButton
	avatar    *Avatar
	name, sub *gtk.Label
	col       *gtk.Box   // these two
	head      *gtk.Label // a heading, instead of a person
	jid       string
	pos       int // index in shown
}

// openGroupCallDialog asks whom of the group chat to call (one dialog at a
// time). Main thread.
func openGroupCallDialog(h *Host, chat model.Chat, video bool) *groupCallDialog {
	gm, ok := h.Backend().(model.GroupMembers)
	if callGroupService(h) == nil || !ok {
		h.Toast(i18n.T("Calls aren't available"))
		return nil
	}
	if ctl := callCtlOf(h); ctl.placing || callInProgress(ctl.call) {
		h.Toast(i18n.T("A call is already in progress"))
		return nil
	}
	d := &groupCallDialog{h: h, chat: chat, video: video}
	ctx := d.open()
	if ctx == nil {
		return nil
	}
	go func() {
		ctx, cancel := context.WithTimeout(ctx, membersTimeout)
		defer cancel()
		list, err := gm.GroupMembers(ctx, chat.ID)
		hostPost(h)(func() { d.setMembers(list, err) })
	}()
	return d
}

// open shows the dialog, which waits for its people (setMembers), and returns
// the context of its life; nil when another dialog is open.
func (d *groupCallDialog) open() context.Context {
	h, st := d.h, groupCallStateOf(d.h)
	if st.dialog != nil {
		return nil
	}
	ctx, stop := context.WithCancel(callCtx(h))
	d.gen, d.rows, d.picked = callCtlOf(h).gen, map[uintptr]*groupCallRow{}, map[string]bool{}
	d.avatars, d.stopAvatars = limitedAvatarContext(h.Context(), ctx), stop
	d.modal = pollShowModal(h, "contact-share-scrim", d.build(), func() {
		d.closed = true
		stop()
		if d.cancel != nil {
			d.cancel()
		}
		if st := groupCallStateOf(h); st.dialog == d {
			st.dialog = nil
		}
	})
	if d.modal == nil {
		stop()
		return nil
	}
	st.dialog = d
	d.render()
	d.search.GrabFocus()
	return ctx
}

// least and most are how many people can be picked.
func (d *groupCallDialog) least() int {
	if d.add != nil {
		return 1
	}
	return model.MinGroupCall
}

func (d *groupCallDialog) most() int {
	if d.add != nil {
		return d.add.room()
	}
	return model.MaxGroupCall
}

func (d *groupCallDialog) build() gtk.Widgetter {
	title := i18n.Tf("Call %s", callDisplayName(model.Call{Name: d.chat.Name, Group: &model.CallGroup{JID: d.chat.ID}}, ""))
	searchHint := i18n.T("Search members")
	if d.add != nil {
		title, searchHint = i18n.T("Add people"), i18n.T("Search name or number")
	}

	d.search = newSearchText()
	d.search.AddCSSClass("contact-share-search")
	setSearchHint(d.search, searchHint)
	d.search.ConnectChanged(d.filter)

	d.hint = gtk.NewLabel("")
	d.hint.AddCSSClass("forward-hint")
	d.hint.SetXAlign(0)
	d.hint.SetHExpand(true)
	d.hint.SetWrap(true)
	d.everybody = gtk.NewButton()
	d.everybody.AddCSSClass("poll-dialog-add")
	d.everybody.SetVAlign(gtk.AlignCenter)
	d.everybody.ConnectClicked(d.toggleEverybody)
	head := gtk.NewBox(gtk.OrientationHorizontal, 12)
	head.AddCSSClass("call-group-head")
	head.Append(d.hint)
	head.Append(d.everybody)

	d.errLabel = gtk.NewLabel("")
	d.errLabel.AddCSSClass("contact-share-error")
	d.errLabel.SetXAlign(0)
	d.errLabel.SetWrap(true)
	d.errLabel.SetVisible(false)

	d.spinner = gtk.NewSpinner()
	d.spinner.AddCSSClass("contact-share-spinner")
	d.spinner.SetSizeRequest(24, 24)
	d.spinner.SetHAlign(gtk.AlignCenter)
	d.spinner.SetVAlign(gtk.AlignStart)
	d.spinner.SetMarginTop(24)
	d.spinner.Start()

	d.empty = gtk.NewLabel("")
	d.empty.AddCSSClass("contact-share-empty")
	d.empty.SetVAlign(gtk.AlignStart)
	d.empty.SetMarginTop(24)
	d.empty.SetWrap(true)
	d.empty.SetJustify(gtk.JustifyCenter)

	d.keys = gtk.NewStringList(nil)
	factory := gtk.NewSignalListItemFactory()
	factory.ConnectSetup(d.setupRow)
	factory.ConnectBind(d.bindRow)
	factory.ConnectTeardown(func(obj *coreglib.Object) {
		if r := d.rows[obj.Native()]; r != nil {
			jobsOf(d.avatars).remove(r.jid)
			delete(d.rows, obj.Native())
		}
	})
	d.list = gtk.NewListView(gtk.NewNoSelection(d.keys), &factory.ListItemFactory)
	d.list.AddCSSClass("contact-share-list")
	d.list.AddCSSClass("forward-list")
	d.list.SetSingleClickActivate(true)
	d.list.ConnectActivate(func(pos uint) { d.toggle(int(pos)) })
	d.list.SetTabBehavior(gtk.ListTabItem) // Tab leaves the list; arrows move between rows
	d.spaceKeys = gtk.NewEventControllerKey()
	d.spaceKeys.SetPropagationPhase(gtk.PhaseCapture) // before the list item's own Space
	d.spaceKeys.ConnectKeyPressed(d.spaceKey)
	d.list.AddController(d.spaceKeys)
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetPropagateNaturalHeight(true)
	scroll.SetMaxContentHeight(forwardListHeight)
	scroll.SetChild(d.list)

	d.stack = gtk.NewStack()
	d.stack.AddCSSClass("contact-share-body")
	d.stack.AddNamed(d.spinner, "loading")
	d.stack.AddNamed(d.empty, "empty")
	d.stack.AddNamed(scroll, "list")

	d.summary = gtk.NewLabel("")
	d.summary.AddCSSClass("forward-summary")
	d.summary.SetXAlign(0)
	d.summary.SetHExpand(true)
	d.summary.SetEllipsize(pango.EllipsizeEnd)
	d.call = gtk.NewButtonWithLabel("")
	d.call.AddCSSClass("forward-send")
	d.call.ConnectClicked(func() { d.submit(d.video) })
	d.voice = gtk.NewButtonWithLabel("")
	d.voice.AddCSSClass("poll-dialog-cancel")
	d.voice.SetVisible(d.video)
	d.voice.ConnectClicked(func() { d.submit(false) })
	footer := gtk.NewBox(gtk.OrientationHorizontal, 12)
	footer.AddCSSClass("forward-footer")
	footer.Append(d.summary)
	footer.Append(d.voice)
	footer.Append(d.call)

	card := pollNewDialogBox()
	card.AddCSSClass("contact-share")
	card.AddCSSClass("forward-dialog")
	pollA11yLabel(card, title)
	card.SetSizeRequest(448, -1)
	card.Append(composerDialogHeader(title, d.close))
	card.Append(dialogSearch(d.search))
	card.Append(head)
	card.Append(d.errLabel)
	card.Append(d.stack)
	card.Append(footer)
	return card
}

func (d *groupCallDialog) setupRow(obj *coreglib.Object) {
	r := &groupCallRow{item: chatListItem(obj), pos: -1}
	r.check = gtk.NewCheckButton()
	r.check.AddCSSClass("forward-check")
	r.check.SetCanTarget(false) // the row's activation toggles it
	r.check.SetCanFocus(false)
	r.name = gtk.NewLabel("")
	r.name.AddCSSClass("contact-share-name")
	r.name.SetXAlign(0)
	r.name.SetEllipsize(pango.EllipsizeEnd)
	r.sub = gtk.NewLabel("")
	r.sub.AddCSSClass("contact-share-phone")
	r.sub.SetXAlign(0)
	r.sub.SetEllipsize(pango.EllipsizeEnd)
	r.col = gtk.NewBox(gtk.OrientationVertical, 2)
	r.col.SetHExpand(true)
	r.col.SetVAlign(gtk.AlignCenter)
	r.col.Append(r.name)
	r.col.Append(r.sub)
	r.head = gtk.NewLabel("")
	r.head.AddCSSClass("call-add-heading")
	r.head.SetXAlign(0)
	r.box = gtk.NewBox(gtk.OrientationHorizontal, 12)
	r.box.AddCSSClass("contact-share-row")
	r.box.Append(r.check)
	r.avatar = NewAvatar(d.avatars, "", "", 40)
	r.box.Append(r.avatar.Root)
	r.box.Append(r.col)
	r.box.Append(r.head)
	r.item.SetChild(r.box)
	d.rows[obj.Native()] = r
}

func (d *groupCallDialog) bindRow(obj *coreglib.Object) {
	r := d.rows[obj.Native()]
	so, ok := chatListItem(obj).Item().Cast().(*gtk.StringObject)
	if r == nil || !ok {
		return
	}
	i, err := strconv.Atoi(so.String())
	if err != nil || i < 0 || i >= len(d.shown) {
		return
	}
	m := d.shown[i]
	name, sub := view.MemberTitle(m, ""), view.MemberSubtitle(m, "")
	jobs := jobsOf(d.avatars)
	jobs.remove(r.jid)
	jobs.add(m.JID)
	r.jid, r.pos = m.JID, i
	heading := m.JID == ""
	for _, w := range []gtk.Widgetter{r.check, r.avatar.Root, r.col} {
		gtk.BaseWidget(w).SetVisible(!heading)
	}
	r.head.SetText(name)
	r.head.SetVisible(heading)
	r.item.SetActivatable(!heading)
	r.avatar.Update(m.JID, name)
	r.name.SetText(name)
	r.sub.SetText(sub)
	r.sub.SetVisible(sub != "")
	r.item.SetAccessibleLabel(name)
	setAccessibleLabel(r.check, name)
	d.syncRow(r)
}

// syncRow shows r's check mark; the others are dimmed once the call is full.
func (d *groupCallDialog) syncRow(r *groupCallRow) {
	on := d.picked[r.jid]
	r.check.SetActive(on)
	r.check.SetSensitive(on || len(d.picked) < d.most())
	if d.add != nil {
		d.syncPresence(r)
	}
}

func (d *groupCallDialog) setMembers(list []model.Member, err error) {
	if d.closed {
		return
	}
	d.loaded, d.loadErr = true, err
	self := d.h.SelfJID()
	if d.add == nil {
		list = view.SortMembers(list, self)
	}
	for _, m := range list {
		if m.JID != "" && !callSameUser(m.JID, self) {
			d.all = append(d.all, m)
		}
	}
	if d.add == nil && len(d.all) <= model.MaxGroupCall {
		for _, m := range d.all {
			d.picked[m.JID] = true
		}
	}
	if err != nil {
		log.Printf("call: group members: %v", err)
	}
	d.filter()
}

func (d *groupCallDialog) filter() {
	if d.add != nil {
		d.shown = d.add.find(d.all, d.search.Text())
	} else {
		d.shown = view.FilterMembers(d.all, d.search.Text())
	}
	keys := make([]string, len(d.shown))
	for i := range keys {
		keys[i] = strconv.Itoa(i)
	}
	d.keys.Splice(0, d.keys.NItems(), keys)
	d.render()
}

// spaceKey toggles the focused row on a plain Space, like a check list.
func (d *groupCallDialog) spaceKey(keyval, _ uint, state gdk.ModifierType) bool {
	if keyval != gdk.KEY_space && keyval != gdk.KEY_KP_Space || state&gtk.AcceleratorGetDefaultModMask() != 0 {
		return false
	}
	for _, r := range d.rows {
		if p := gtk.BaseWidget(r.box).Parent(); r.pos >= 0 && p != nil && gtk.BaseWidget(p).HasFocus() {
			d.toggle(r.pos)
			return true
		}
	}
	return false
}

func (d *groupCallDialog) toggle(i int) {
	if d.cancel != nil || d.closed || i < 0 || i >= len(d.shown) {
		return
	}
	switch jid := d.shown[i].JID; {
	case d.add != nil && (jid == "" || d.add.presence(jid) != ""): // a heading, or there already
		return
	case d.picked[jid]:
		delete(d.picked, jid)
	case len(d.picked) < d.most():
		d.picked[jid] = true
	}
	d.render()
}

// missing counts the people shown who are not picked.
func (d *groupCallDialog) missing() int {
	n := 0
	for _, m := range d.shown {
		if !d.picked[m.JID] {
			n++
		}
	}
	return n
}

func (d *groupCallDialog) toggleEverybody() {
	all := d.missing() == 0
	for _, m := range d.shown {
		if all {
			delete(d.picked, m.JID)
		} else {
			d.picked[m.JID] = true
		}
	}
	d.render()
}

func (d *groupCallDialog) render() {
	if d.loaded {
		d.spinner.Stop()
	}
	few := len(d.all) < d.least()
	page, text := "empty", ""
	switch {
	case !d.loaded:
		page = "loading"
	case isOffline(d.loadErr):
		text = i18n.T("You're offline")
	case d.add != nil && d.loadErr != nil:
		text = i18n.T("Failed to load contacts")
	case d.add != nil && len(d.shown) == 0:
		text = i18n.T("No contacts found")
	case d.loadErr != nil:
		text = i18n.T("Couldn't load the group's members")
	case few:
		text = i18n.Tf("A group call needs at least %d other people", model.MinGroupCall)
	case len(d.shown) == 0:
		text = i18n.T("No members found")
	default:
		page = "list"
	}
	d.empty.SetText(text)
	d.stack.SetVisibleChildName(page)

	n, ready := len(d.picked), d.loaded && d.loadErr == nil && !few
	hint := ""
	switch {
	case !ready:
	case n < d.least() && d.add == nil:
		hint = i18n.Tf("Choose at least %d people", model.MinGroupCall)
	case n >= d.most() && len(d.all) > n:
		hint = i18n.Tf("A group call can have up to %d other people", model.MaxGroupCall)
	}
	d.hint.SetText(hint)
	missing, placing := d.missing(), d.cancel != nil
	if missing == 0 {
		d.everybody.SetLabel(i18n.T("Deselect all"))
	} else {
		d.everybody.SetLabel(i18n.T("Select all"))
	}
	d.everybody.SetVisible(d.add == nil && page == "list" && n+missing <= model.MaxGroupCall)
	d.everybody.SetSensitive(!placing)

	d.summary.SetText("")
	if n > 0 {
		d.summary.SetText(fmt.Sprintf(i18n.N("%d person", "%d people", n), n))
	}
	for btn, video := range map[*gtk.Button]bool{d.call: d.video, d.voice: false} {
		switch {
		case placing && d.placing == video:
			btn.SetLabel(i18n.T("Calling…"))
		case d.add != nil:
			btn.SetLabel(i18n.T("Add"))
		case video:
			btn.SetLabel(i18n.T("Video call"))
		default:
			btn.SetLabel(i18n.T("Voice call"))
		}
		btn.SetSensitive(ready && n >= d.least() && n <= d.most() && !placing)
	}
	d.list.SetSensitive(!placing)
	d.search.SetSensitive(!placing)
	for _, r := range d.rows {
		d.syncRow(r)
	}
}

// submit calls who is picked, off the main thread. Closing the dialog calls it
// off as long as nobody rings.
func (d *groupCallDialog) submit(video bool) {
	if d.cancel != nil || d.closed || len(d.picked) < d.least() || len(d.picked) > d.most() {
		return
	}
	if d.add != nil {
		d.addPicked()
		return
	}
	ctl, gs := callCtlOf(d.h), callGroupService(d.h)
	if ctl.placing || callInProgress(ctl.call) {
		d.fail(i18n.T("A call is already in progress"))
		return
	}
	who, _ := d.chosen()
	ctx, cancel := context.WithTimeout(callCtx(d.h), groupCallTimeout)
	d.cancel, d.placing, ctl.placing = cancel, video, true
	d.errLabel.SetVisible(false)
	d.render()
	gen := ctl.gen
	go func() {
		err := gs.PlaceGroupCall(ctx, d.chat.ID, who, video)
		cancel()
		hostPost(d.h)(func() {
			if gen == ctl.gen {
				ctl.placing = false
			}
			d.placed(err)
		})
	}()
}

// chosen lists the JIDs and names of who is picked.
func (d *groupCallDialog) chosen() (who, names []string) {
	for _, m := range d.all {
		if d.picked[m.JID] {
			who, names = append(who, m.JID), append(names, view.MemberTitle(m, ""))
		}
	}
	return who, names
}

func (d *groupCallDialog) placed(err error) {
	d.cancel = nil
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("call: place group call: %v", err)
	}
	switch {
	case d.closed: // called off
		if cs := callService(d.h); err == nil && cs != nil && d.gen == callCtlOf(d.h).gen {
			go func() { // the phones ring already
				if err := cs.HangUp(); err != nil {
					log.Printf("call: call off a group call: %v", err)
				}
			}()
		}
	case err != nil:
		d.fail(callPlaceError(err))
	default:
		d.close()
	}
}

func (d *groupCallDialog) fail(text string) {
	d.errLabel.SetText(text)
	d.errLabel.SetVisible(true)
	d.render()
}

func (d *groupCallDialog) close() { d.modal.close() }

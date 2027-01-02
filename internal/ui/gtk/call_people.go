package gtkui

// The group part of the call card: the pictures of those whose camera is on, a
// line that says who is in the call, and under it, on a click, everybody with
// what they do.

import (
	"slices"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	callPeopleHeight = 168 // of the open list: four people and a half
	callPersonHeight = 36  // the list never gets lower than one of them
	callPersonAvatar = 28
	callTileAvatar   = 40
)

// callPeople is the group part of one card. Main thread only.
type callPeople struct {
	h       *Host
	tileBox *gtk.Box // above the call's name
	tiles   []*callTile

	root     *gtk.Box // under it
	toggle   *gtk.Button
	line     *gtk.Label
	revealer *gtk.Revealer
	list     *gtk.Box
	rows     []*callPersonRow
	avatars  *Context

	group    *model.CallGroup // shown (nil: none)
	speaking []string         // CallPerson.IDs (call_status.go)
	open     bool
	opened   func() // the list opens: the card makes room for it
}

func newCallPeople(h *Host) *callPeople {
	p := &callPeople{h: h, avatars: limitedAvatarContext(h.Context(), callCtx(h))}
	p.tileBox = newCallTileBox()
	p.tileBox.AddCSSClass("call-video")
	p.tileBox.SetVisible(false)

	p.line = gtk.NewLabel("")
	p.line.SetXAlign(0)
	p.line.SetHExpand(true)
	p.line.SetWrap(true)
	p.line.SetWrapMode(pango.WrapWordChar)
	p.line.SetLines(2)
	p.line.SetEllipsize(pango.EllipsizeEnd)
	head := gtk.NewBox(gtk.OrientationHorizontal, 6)
	head.Append(p.line)
	arrow := newIcon(iconCallChevron, 14, "call-chevron-icon")
	arrow.SetVAlign(gtk.AlignCenter)
	head.Append(arrow)
	p.toggle = gtk.NewButton()
	p.toggle.AddCSSClass("call-people")
	p.toggle.SetChild(head)
	p.toggle.SetTooltipText(i18n.T("People in the call"))
	setAccessibleLabel(p.toggle, i18n.T("People in the call"))
	callA11yExpanded(p.toggle, false)
	p.toggle.ConnectClicked(func() { p.setOpen(!p.open) })

	p.list = gtk.NewBox(gtk.OrientationVertical, 0)
	p.list.AddCSSClass("call-people-list")
	scroll := vScrollable(p.list)
	followUIScale(scroll, func(percent int) {
		scroll.SetMaxContentHeight(scaleSize(callPeopleHeight, percent))
		scroll.SetMinContentHeight(scaleSize(callPersonHeight, percent))
	})
	scroll.AddCSSClass("call-people-scroll")
	p.revealer = gtk.NewRevealer()
	p.revealer.SetTransitionType(gtk.RevealerTransitionTypeSlideDown)
	p.revealer.SetTransitionDuration(motionPage)
	p.revealer.SetChild(scroll)

	p.root = gtk.NewBox(gtk.OrientationVertical, 0)
	p.root.Append(p.toggle)
	p.root.Append(p.revealer)
	p.root.SetVisible(false)
	return p
}

// show shows c's people, or nothing in a call between two or one that is over.
func (p *callPeople) show(c model.Call) {
	if c.Group == nil || !callInProgress(c) || callPeopleUnknown(c) {
		p.hide()
		return
	}
	p.group = c.Group
	line := callPeopleLine(c.Group)
	p.line.SetText(line)
	setAccessibleLabel(p.toggle, i18n.T("People in the call")+": "+line)
	p.root.SetVisible(true)
	p.fill()
	var ids []string
	us := callSelf(p.h, c)
	if callHasVideo(c) && callGroupService(p.h) != nil && !callInWindow(p.h, c) {
		prev := make([]string, len(p.tiles))
		for i, t := range p.tiles {
			prev[i] = t.id
		}
		ids = callTileIDs(prev, c.Group)
		if us != nil {
			ids = callIDsWithSelf(prev, ids)
		}
	}
	p.showTiles(ids, append(us, c.Group.People...))
}

func (p *callPeople) hide() {
	p.group = nil
	p.setOpen(false)
	p.showTiles(nil, nil)
	p.root.SetVisible(false)
}

// setOpen slides the list open or shut.
func (p *callPeople) setOpen(open bool) {
	open = open && p.group != nil
	if open == p.open {
		return
	}
	p.open = open
	if open && p.opened != nil {
		p.opened()
	}
	setClass(&p.toggle.Widget, "open", open)
	if open {
		p.line.SetLines(1) // the list has everybody, and a small window needs the room
	} else {
		p.line.SetLines(2)
	}
	callA11yExpanded(p.toggle, open)
	p.fill()
	p.revealer.SetRevealChild(open)
}

// fill brings the open list up to date; a closed one has no rows (and loads no
// pictures).
func (p *callPeople) fill() {
	var people []model.CallPerson
	if p.open {
		people = callPeopleSorted(p.group)
	}
	for len(p.rows) > len(people) {
		last := p.rows[len(p.rows)-1]
		last.release()
		p.list.Remove(last.root)
		releaseGoHandlers(last.root)
		p.rows = p.rows[:len(p.rows)-1]
	}
	for len(p.rows) < len(people) {
		r := newCallPersonRow(p.avatars)
		r.again = newCallRingButton(p.h)
		r.root.Append(r.again.btn)
		p.rows = append(p.rows, r)
		p.list.Append(r.root)
	}
	for i, r := range p.rows {
		r.bind(people[i])
		r.again.bind(people[i])
	}
	p.markSpeaking(p.speaking)
}

// showTiles has a tile for each of ids, who are among people, in this order.
func (p *callPeople) showTiles(ids []string, people []model.CallPerson) {
	keep := p.tiles[:0:0]
	for _, t := range p.tiles {
		if slices.Contains(ids, t.id) {
			keep = append(keep, t)
		} else {
			p.tileBox.Remove(t.root)
			t.pic.SetPaintable(nil)
			releaseGoHandlers(t.root)
		}
	}
	p.tiles = keep
	for i, id := range ids {
		person := people[slices.IndexFunc(people, func(c model.CallPerson) bool { return c.ID == id })]
		if i == len(p.tiles) { // those that stay come first (callTileIDs)
			t := newCallTile(p.h, id, callTileAvatar)
			p.tiles = append(p.tiles, t)
			p.tileBox.Append(t.root)
		}
		p.tiles[i].bind(person)
	}
	p.markSpeaking(p.speaking)
	p.tileBox.SetVisible(len(ids) > 0)
}

// poll shows the newest pictures.
func (p *callPeople) poll() {
	for _, t := range p.tiles {
		f, seq := callPicture(p.h, t.id)
		if seq == 0 && t.id == callSelfID {
			t.clear()
		}
		if seq == 0 || seq == t.seq || !callFrameValid(f) || t.broken {
			continue
		}
		t.seq = seq
		showTileFrame(t.root, t.pic, f, t.id == callSelfID)
		t.pic.SetVisible(true)
	}
}

// clear takes the picture down: the last one must not stand there like a live
// one.
func (t *callTile) clear() {
	t.pic.SetVisible(false)
	t.pic.SetPaintable(nil)
}

// callTile is the picture of one person, their avatar until there is one, and
// their name.
type callTile struct {
	id     string
	root   *gtk.Overlay
	pic    *gtk.Picture
	avatar *Avatar
	name   *gtk.Label
	voice  *callVoice
	seq    uint64
	broken bool // their pictures cannot be shown
	hand   *gtk.Label
}

func newCallTile(h *Host, id string, avatar int) *callTile {
	t := &callTile{id: id, root: gtk.NewOverlay(), pic: gtk.NewPicture(), name: gtk.NewLabel("")}
	t.root.AddCSSClass("call-tile")
	t.root.SetOverflow(gtk.OverflowHidden) // round corners
	t.avatar = NewAvatar(h.Context(), "", "", avatar)
	face := gtk.BaseWidget(t.avatar.Root)
	face.SetHAlign(gtk.AlignCenter)
	face.SetVAlign(gtk.AlignCenter)
	t.root.SetChild(t.avatar.Root)
	t.pic.SetContentFit(gtk.ContentFitCover)
	t.pic.SetVisible(false)
	t.root.AddOverlay(t.pic)
	t.hand = newCallTileHand(t.root)
	t.name.AddCSSClass("call-tile-name")
	t.name.SetEllipsize(pango.EllipsizeEnd)
	t.name.SetHAlign(gtk.AlignStart)
	t.name.SetVAlign(gtk.AlignEnd)
	t.root.AddOverlay(t.name)
	t.voice = newTileVoice(t.root)
	if id == callSelfID {
		limitCallTile(t.root)
	}
	return t
}

func (t *callTile) bind(p model.CallPerson) {
	name := callPersonName(p)
	if name != t.name.Text() || t.broken != p.VideoError {
		t.avatar.Update(p.JID, name)
		t.name.SetText(name)
		t.name.SetEllipsize(callNameCut(p))
		label := i18n.T("Your video")
		if p.ID != callSelfID {
			label = i18n.Tf("Video of %s", name)
		}
		setAccessibleLabel(t.pic, label)
	}
	t.voice.bind(p)
	t.broken = p.VideoError
	tip := ""
	if t.broken {
		t.clear()
		tip = callPersonState(p)
	}
	t.root.SetTooltipText(tip)
	t.hand.SetVisible(p.HandRaised)
}

// callPersonRow is one person in the open list.
type callPersonRow struct {
	root        *gtk.Box
	avatar      *Avatar
	name, state *gtk.Label
	voice       *callVoice
	jid         string
	jobs        *avatarJobs
	hand        *gtk.Label
	again       *callRingButton
}

func newCallPersonRow(avatars *Context) *callPersonRow {
	r := &callPersonRow{root: gtk.NewBox(gtk.OrientationHorizontal, 8), jobs: jobsOf(avatars)}
	r.root.AddCSSClass("call-person")
	r.avatar = NewAvatar(avatars, "", "", callPersonAvatar)
	r.root.Append(r.avatar.Root)
	r.name = gtk.NewLabel("")
	r.name.SetXAlign(0)
	r.name.SetHExpand(true)
	r.name.SetEllipsize(pango.EllipsizeEnd)
	r.root.Append(r.name)
	r.voice = newCallVoice(r.avatar.Root)
	r.root.Append(r.voice.icon)
	r.state = gtk.NewLabel("")
	r.state.AddCSSClass("call-person-state")
	r.root.Append(r.state)
	r.hand = newCallHand()
	r.root.InsertChildAfter(r.hand, r.name)
	return r
}

func (r *callPersonRow) bind(p model.CallPerson) {
	name := callPersonName(p)
	if p.JID != r.jid || name != r.name.Text() {
		r.release()
		r.jid = p.JID
		r.jobs.add(p.JID)
		r.avatar.Update(p.JID, name)
		r.name.SetText(name)
		r.name.SetEllipsize(callNameCut(p))
	}
	r.voice.bind(p)
	r.state.SetText(callPersonState(p))
	setClass(&r.root.Widget, "away", p.State != model.CallPersonJoined)
	r.hand.SetVisible(p.HandRaised)
}

func (r *callPersonRow) release() {
	r.jobs.remove(r.jid)
	r.jid = ""
}

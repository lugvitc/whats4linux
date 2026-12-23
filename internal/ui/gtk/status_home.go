package gtkui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

var (
	statusCamera = iconDef{24, "M8 3h8l2 3h3q2 0 2 2v11q0 2-2 2H3q-2 0-2-2V8q0-2 2-2h3ZM9 5 7 8H3v11h18V8h-4l-2-3ZM12 9a4.5 4.5 0 1 0 0 9 4.5 4.5 0 1 0 0-9ZM12 11a2.5 2.5 0 1 1 0 5 2.5 2.5 0 1 1 0-5Z"}
)

type statusHome struct {
	controls        *gtk.Box
	menu, add, mine *gtk.MenuButton
	back, watch     *gtk.Button
	stack           *gtk.Stack
	privacy         *gtk.Box
	own             model.StatusGroup
	self            *Avatar
	publisher       model.StatusPublisher
	previewStops    []func()
	editor          *statusEditor
}

// Status stack pages: the list, and the privacy page that slides over it.
const (
	statusListPage    = "list"
	statusPrivacyPage = "privacy"
)

func (t *statusTab) buildHome(list *gtk.Box) {
	t.publisher, _ = t.h.Backend().(model.StatusPublisher)
	t.stack = gtk.NewStack()
	t.stack.SetVhomogeneous(false)
	t.stack.SetHhomogeneous(false)
	t.stack.AddNamed(list, statusListPage)
	t.privacy = gtk.NewBox(gtk.OrientationVertical, 10)
	t.privacy.AddCSSClass("status-privacy")
	t.privacy.AddCSSClass(drawerPageClass) // slides over the list
	t.stack.AddNamed(t.privacy, statusPrivacyPage)
	t.root.SetChild(t.stack)
	t.controls = gtk.NewBox(gtk.OrientationHorizontal, 8)
	t.controls.SetVisible(false)
	t.menu = headerMenuButton(iconMenu, i18n.T("Menu"), "header-button")
	statusPopup(t.menu, statusOption{"changes-prevent-symbolic", i18n.T("Status privacy"), t.showPrivacy})
	t.controls.Append(t.menu)
	addActions := []statusOption{{"image-x-generic-symbolic", i18n.T("Photos & videos"), t.chooseMedia}, {"document-edit-symbolic", i18n.T("Text"), func() { t.compose(nil) }}}
	t.add = headerMenuButton(iconNewPlus, i18n.T("Add status"), "new-chat")
	t.add.SetCursorFromName("pointer")
	statusPopup(t.add, addActions...)
	t.controls.Append(t.add)
	t.back = callsButton(storyLeft, i18n.T("Back"), "header-button", t.showList)
	t.back.SetVisible(false)
	if s := t.h.sidebar; s != nil && s.header != nil {
		s.header.Append(t.controls)
		s.header.Prepend(t.back)
	}
	t.mine = gtk.NewMenuButton()
	t.mine.SetAlwaysShowArrow(false)
	t.mine.AddCSSClass("status-mine")
	t.mine.SetChild(t.myRow(false))
	statusPopup(t.mine, addActions...)
	guardMenuButton(t.mine)
	setAccessibleLabel(t.mine, i18n.T("Add status"))
	t.watch = gtk.NewButton()
	t.watch.AddCSSClass("status-watch")
	t.watch.SetVisible(false)
	t.watch.ConnectClicked(func() { openStoryViewer(t.h, t.own) })
	list.Prepend(t.watch)
	list.Prepend(t.mine)
}

func (t *statusTab) myName() string {
	if s := t.h.sidebar; s != nil && s.self != nil && s.self.name != "" {
		return s.self.name
	}
	return i18n.T("You")
}

func (t *statusTab) myRow(has bool) gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationHorizontal, 16)
	box.AddCSSClass("status-row")
	avatar := gtk.NewOverlay()
	followUIScale(avatar, func(percent int) {
		side := statusRingSide(percent)
		avatar.SetSizeRequest(side, side)
	})
	if has {
		av := NewAvatar(t.h.Context(), t.h.SelfJID(), t.myName(), 40)
		avatar.SetChild(av.Root)
	} else {
		t.self = NewAvatar(t.h.Context(), t.h.SelfJID(), t.myName(), 40)
		avatar.SetChild(t.self.Root)
		plus := gtk.NewLabel("+")
		plus.AddCSSClass("status-plus")
		plus.SetVAlign(gtk.AlignEnd)
		plus.SetHAlign(gtk.AlignEnd)
		avatar.AddOverlay(plus)
	}
	box.Append(avatar)
	labels := gtk.NewBox(gtk.OrientationVertical, 2)
	labels.SetHExpand(true)
	labels.SetVAlign(gtk.AlignCenter)
	mine := callsLabel(i18n.T("My status"), "status-name")
	mine.AddCSSClass("chat-name") // the Chats row's name
	labels.Append(mine)
	hint := i18n.T("Click to add status update")
	if has {
		hint = view.VoteTimeLabel(t.own.LastAt.Local(), t.now())
	}
	labels.Append(callsLabel(hint, "status-time"))
	box.Append(labels)
	return box
}

func (t *statusTab) showList() {
	t.back.SetVisible(false)
	t.controls.SetVisible(t.shown)
	showDrawerPage(t.stack, statusListPage, statusListPage)
	if s := t.h.sidebar; s != nil && s.title != nil {
		s.title.SetText(i18n.T("Status"))
	}
}

func (t *statusTab) showHome() {
	t.showList()
	if s := t.h.sidebar; s != nil && s.header != nil {
		s.headerMenu.SetVisible(false)
		t.h.CloseSidePanel("")
		t.h.ShowContent(ContentPage{ID: statusTabID, Body: t.welcome()})
	}
	if id := t.h.SelfJID(); id != t.self.id {
		t.self.Update(id, t.myName())
	}
	t.self.UpdateName(t.myName())
	t.loadOwn()
}

func (t *statusTab) loadOwn() {
	if t.publisher == nil {
		return
	}
	ctx, cancel := context.WithTimeout(statusContext(t.h), 15*time.Second)
	gen, post := t.gen, hostPost(t.h)
	go func() {
		defer cancel()
		own, err := t.publisher.OwnStatus(ctx)
		post(func() {
			if t.gen != gen || err != nil {
				return
			}
			t.own = own
			t.own.Name = i18n.T("My status")
			t.updateOwn()
		})
	}()
}

func (t *statusTab) updateOwn() {
	has := len(t.own.Updates) > 0
	old := t.watch.Child()
	if has {
		t.watch.SetChild(t.myRow(true))
	} else {
		t.watch.SetChild(nil)
	}
	releaseGoHandlers(old) // the row it replaces is dropped for good
	t.watch.SetVisible(has)
	t.mine.SetVisible(!has)
}

func (t *statusTab) hideHome() {
	t.controls.SetVisible(false)
	t.menu.Popdown()
	t.add.Popdown()
	t.mine.Popdown()
	t.back.SetVisible(false)
	// Shown starts on the list: no privacy page sliding away then.
	jumpDrawerPage(t.stack, statusListPage)
	if s := t.h.sidebar; s != nil && s.header != nil {
		s.headerMenu.SetVisible(true)
		t.h.CloseContent(statusTabID)
	}
}

func (t *statusTab) welcome() gtk.Widgetter {
	outer := gtk.NewBox(gtk.OrientationVertical, 0)
	outer.AddCSSClass("welcome") // the bottom bar of every tab's welcome pane
	outer.AddCSSClass("status-welcome")
	box := gtk.NewBox(gtk.OrientationVertical, 12)
	box.SetVExpand(true)
	box.SetVAlign(gtk.AlignCenter)
	box.SetHAlign(gtk.AlignCenter)
	outer.Append(box)
	icon := newIcon(railStatus, 64, "status-symbol")
	icon.SetHAlign(gtk.AlignCenter)
	box.Append(icon)
	title := gtk.NewLabel(i18n.T("Share statuses"))
	title.AddCSSClass("status-title")
	box.Append(title)
	desc := gtk.NewLabel(i18n.T("Share photos, videos and text that disappear after 24 hours."))
	desc.SetWrap(true)
	desc.SetJustify(gtk.JustifyCenter)
	desc.AddCSSClass("status-time")
	box.Append(desc)
	actions := gtk.NewBox(gtk.OrientationHorizontal, 24)
	actions.SetHAlign(gtk.AlignCenter)
	actions.SetMarginTop(16)
	for _, o := range []struct {
		icon  iconDef
		label string
		run   func()
	}{
		{iconMsgEdit, i18n.T("Text status"), func() { t.compose(nil) }},
		{statusCamera, i18n.T("Photo and video"), t.chooseMedia},
	} {
		col := gtk.NewBox(gtk.OrientationVertical, 8)
		btn := callsButton(o.icon, o.label, "status-new", o.run)
		btn.SetHAlign(gtk.AlignCenter)
		col.Append(btn)
		col.Append(callsLabel(o.label, "status-action-name"))
		actions.Append(col)
	}
	box.Append(actions)
	return outer
}

func statusAudienceLabel(a model.StatusAudience) string {
	switch a.Mode {
	case "contacts":
		return i18n.T("My contacts")
	case "whitelist":
		return fmt.Sprintf(i18n.T("Only share with… (%d included)"), len(a.List))
	case "blacklist":
		return fmt.Sprintf(i18n.T("My contacts except… (%d excluded)"), len(a.List))
	}
	return i18n.T("Status privacy unavailable")
}

func (t *statusTab) audience(done func(model.StatusAudience)) {
	if t.publisher == nil {
		done(model.StatusAudience{})
		return
	}
	gen, post := t.gen, hostPost(t.h)
	ctx, cancel := context.WithTimeout(statusContext(t.h), 15*time.Second)
	go func() {
		defer cancel()
		a, err := t.publisher.StatusPrivacy(ctx)
		if err != nil {
			a = model.StatusAudience{}
		}
		post(func() {
			if t.gen == gen {
				done(a)
			}
		})
	}()
}

func (t *statusTab) showPrivacy() {
	t.back.SetVisible(true)
	t.controls.SetVisible(false)
	if s := t.h.sidebar; s != nil {
		s.title.SetText(i18n.T("Status privacy"))
	}
	showDrawerPage(t.stack, statusPrivacyPage, statusListPage)
	for t.privacy.FirstChild() != nil {
		t.privacy.Remove(t.privacy.FirstChild())
	}
	t.privacy.Append(callsLabel(i18n.T("Who can see my statuses on WhatsApp"), "status-time"))
	line := callsLabel(i18n.T("Loading…"), "status-name")
	t.privacy.Append(line)
	t.privacy.Append(callsLabel(i18n.T("Change who can see your updates in WhatsApp on your phone under Settings → Privacy → Status."), "status-time"))
	details := callsLabel("", "status-time")
	t.privacy.Append(details)
	t.audience(func(a model.StatusAudience) {
		line.SetText(statusAudienceLabel(a))
		var names []string
		for _, id := range a.List {
			name, ok := t.h.Name(id)
			if !ok || name == "" {
				name = id
			}
			names = append(names, name)
		}
		details.SetText(strings.Join(names, ", "))
	})
}

// Use the cached status itself for the list, never fetch the full update or
// report a view just to paint a row.
func (t *statusTab) preview(layer *gtk.Overlay, g model.StatusGroup) {
	if len(g.Updates) == 0 {
		return
	}
	m := g.Updates[len(g.Updates)-1]
	if m.Kind == model.KindText && m.StatusStyle != nil && m.StatusStyle.Background != 0 {
		thumb := gtk.NewDrawingArea()
		followUIScale(thumb, func(percent int) {
			side := statusThumbSide(percent)
			thumb.SetSizeRequest(side, side)
		})
		thumb.SetHAlign(gtk.AlignCenter)
		thumb.SetVAlign(gtk.AlignCenter)
		thumb.SetDrawFunc(func(_ *gtk.DrawingArea, cr *cairo.Context, w, h int) {
			cr.Arc(float64(w)/2, float64(h)/2, math.Min(float64(w), float64(h))/2, 0, 6.284)
			cr.Clip()
			paintStatusBackground(cr, m)
		})
		layer.AddOverlay(thumb)
		return
	}
	if m.Media == nil {
		return
	}
	path := m.Media.ThumbPath
	if path == "" && m.Kind == model.KindImage {
		path = m.Media.LocalPath
	}
	if path == "" {
		return
	}
	pic := gtk.NewPicture()
	pic.SetContentFit(gtk.ContentFitCover)
	clip := gtk.NewOverlay()
	followUIScale(clip, func(percent int) {
		side := statusThumbSide(percent)
		clip.SetSizeRequest(side, side)
	})
	clip.SetHAlign(gtk.AlignCenter)
	clip.SetVAlign(gtk.AlignCenter)
	clip.SetOverflow(gtk.OverflowHidden)
	clip.AddCSSClass("avatar")
	clip.SetChild(gtk.NewBox(gtk.OrientationHorizontal, 0))
	clip.AddOverlay(pic)
	pic.SetVisible(false)
	layer.AddOverlay(clip)
	side := statusThumbSide(uiScalePercent)
	req := imageRequest{ChatID: model.StatusBroadcastJID, Path: path, W: side, H: side, Fit: fitContain, Scale: max(t.root.ScaleFactor(), 1)}
	stop := mediaLoaderFor(t.h).Load(req, func(tex cachedTexture, err error) {
		if err == nil && tex.Tex != nil {
			pic.SetPaintable(texPaintable(tex.Tex))
			pic.SetVisible(true)
		}
	})
	t.previewStops = append(t.previewStops, stop)
}

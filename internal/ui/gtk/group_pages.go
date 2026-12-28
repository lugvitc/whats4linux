package gtkui

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func (p *chatInfoPanel) invitePage() {
	if !p.canManage(model.RestrictAdding) {
		return
	}
	col := gtk.NewBox(gtk.OrientationVertical, 16)
	col.AddCSSClass("group-form")
	active := true
	var url string
	value := infoLabel("", "info-text")
	value.AddCSSClass("group-link")
	qr := gtk.NewImage()
	qr.SetPixelSize(200)
	qr.SetHAlign(gtk.AlignCenter)
	setAccessibleLabel(qr, i18n.T("Group invite QR code"))
	col.Append(qr)
	col.Append(value)
	col.Append(infoLabel(i18n.T("Anyone with this link can join or request to join the group. Only share it with people you trust."), "info-muted"))
	copyLink := communityShortcut(i18n.T("Copy link"), iconGalleryLink, false, func() {
		if url != "" {
			value.Clipboard().SetText(url)
			p.h.Toast(i18n.T("Link copied"))
		}
	})
	col.Append(copyLink)
	reset, label := infoRowButton(iconInfoBlock, i18n.T("Reset link"), true)
	col.Append(reset)
	type result struct {
		url string
		err error
	}
	load := func(revoke bool) {
		qr.Clear()
		qr.SetVisible(false)
		value.SetText(i18n.T("Loading…"))
		copyLink.SetSensitive(false)
		reset.SetSensitive(false)
		svc, id := p.manager(), p.chat.ID
		runInfoCall(p.h, func(ctx context.Context) result {
			link, err := svc.GroupInviteLink(ctx, id, revoke)
			return result{link, err}
		}, func(r result) {
			if !active {
				return
			}
			reset.SetSensitive(true)
			url = r.url
			if r.err != nil || url == "" {
				url = ""
				label.SetText(i18n.T("Try again"))
				value.SetText(i18n.T("Couldn’t load invite link."))
				return
			}
			label.SetText(i18n.T("Reset link"))
			copyLink.SetSensitive(true)
			value.SetText(url)
			if data, err := qrPNG(url, 200); err == nil {
				if tex, err := gdk.NewTextureFromBytes(glib.NewBytes(data)); err == nil {
					qr.SetFromPaintable(tex)
					qr.SetVisible(true)
				}
			}
		})
	}
	reset.ConnectClicked(func() {
		if url == "" {
			load(false)
			return
		}
		showConfirm(p.h, confirmSpec{Title: i18n.T("Reset link?"), Body: i18n.T("The old invite link will stop working."), Confirm: i18n.T("Reset link"), Danger: true, SafeDefault: true}, func(ok, _ bool) {
			if ok && active {
				load(true)
			}
		})
	})
	p.nav.Push(i18n.T("Invite via link"), vScrollable(col), func() { active = false; url = ""; value.SetText("") })
	load(false)
}

func (p *chatInfoPanel) requestsPage() {
	if !p.canManage(model.ApproveMember) {
		return
	}
	col := gtk.NewBox(gtk.OrientationVertical, 8)
	col.AddCSSClass("group-form")
	status := infoLabel(i18n.T("Loading…"), "info-muted")
	col.Append(status)
	active := true
	p.nav.Push(i18n.T("Pending members"), vScrollable(col), func() { active = false })
	svc, id := p.manager(), p.chat.ID
	type result struct {
		ms  []model.Member
		err error
	}
	runInfoCall(p.h, func(ctx context.Context) result { ms, err := svc.GroupRequests(ctx, id); return result{ms, err} }, func(r result) {
		if !active {
			return
		}
		if r.err != nil {
			status.SetText(i18n.T("Couldn’t load requests."))
			return
		}
		remaining := len(r.ms)
		status.SetText(i18n.T("No pending requests"))
		status.SetVisible(remaining == 0)
		for _, m := range r.ms {
			row := gtk.NewBox(gtk.OrientationHorizontal, 8)
			name := view.MemberTitle(m, "")
			label := newRowLabel("member-title")
			label.SetText(name)
			label.SetHExpand(true)
			row.Append(label)
			for _, op := range []struct {
				a     model.GroupAction
				title string
				icon  iconDef
				class string
			}{
				{model.RejectMember, i18n.T("Reject"), iconSidePanelClose, "header-button"},
				{model.ApproveMember, i18n.T("Approve"), iconCallCheck, "calls-green"},
			} {
				row.Append(callsButton(op.icon, op.title, op.class, func() {
					showConfirm(p.h, confirmSpec{Title: op.title, Body: name, Confirm: op.title, Danger: op.a == model.RejectMember, SafeDefault: true}, func(ok, _ bool) {
						if !active || !ok {
							return
						}
						row.SetSensitive(false)
						p.changeGroup(model.GroupChange{Action: op.a, Members: []string{m.JID}}, func(ok bool) {
							if !active {
								return
							}
							if !ok {
								row.SetSensitive(true)
								return
							}
							col.Remove(row)
							remaining--
							status.SetVisible(remaining == 0)
						})
					})
				}))
			}
			col.Append(row)
		}
	})
}

func prepareGroupPhoto(path string) (decodedImage, []byte, error) {
	data, err := readMediaFile(path, defaultLimits.MaxFileBytes)
	if err != nil {
		return decodedImage{}, nil, err
	}
	return prepareProfilePhoto(data)
}

func prepareProfilePhoto(data []byte) (decodedImage, []byte, error) {
	img, err := decodeBytes(data, 640, 640, fitCover, defaultLimits)
	if err != nil {
		return decodedImage{}, nil, err
	}
	rgba := &image.RGBA{Pix: img.Pix, Stride: img.Stride, Rect: image.Rect(0, 0, img.W, img.H)}
	var buf bytes.Buffer
	if err = jpeg.Encode(&buf, rgba, &jpeg.Options{Quality: 88}); err != nil {
		return decodedImage{}, nil, err
	}
	return img, buf.Bytes(), nil
}

func (p *chatInfoPanel) picturePage() {
	if !p.canManage(model.ChangeGroupPicture) {
		return
	}
	col := gtk.NewBox(gtk.OrientationVertical, 14)
	col.AddCSSClass("group-form")
	preview := NewAvatar(p.avatars, p.chat.ID, p.displayName(), 150)
	gtk.BaseWidget(preview.Root).SetHAlign(gtk.AlignCenter)
	col.Append(preview.Root)
	active := true
	var photo []byte
	var save *gtk.Button
	apply := func(change model.GroupChange) {
		col.SetSensitive(false)
		p.changeGroup(change, func(ok bool) {
			if active {
				col.SetSensitive(true)
				if ok {
					p.nav.Pop()
				}
			}
		})
	}
	save = tabButton(i18n.T("Save"), func() {
		if len(photo) > 0 {
			apply(model.GroupChange{Action: model.ChangeGroupPicture, Photo: photo})
		}
	})
	save.SetVisible(false)
	choose, _ := infoRowButton(iconDef{24, iconAttachPhotos}, i18n.T("Upload photo"), false)
	choose.ConnectClicked(func() {
		chooseProfilePhoto(i18n.T("Group photo"), p.h, p.ctx, col, func(img decodedImage, data []byte) {
			if !active {
				return
			}
			photo = data
			preview.Update("", "")
			preview.showTexture(texPaintable(memoryTexture(img)))
			save.SetVisible(true)
		})
	})
	col.Append(choose)
	remove, _ := infoRowButton(iconInfoBlock, i18n.T("Remove photo"), true)
	remove.ConnectClicked(func() {
		showConfirm(p.h, confirmSpec{Title: i18n.T("Remove group photo?"), Body: p.displayName(), Confirm: i18n.T("Remove"), Danger: true, SafeDefault: true}, func(ok, _ bool) {
			if ok && active {
				apply(model.GroupChange{Action: model.RemoveGroupPicture})
			}
		})
	})
	col.Append(remove)
	col.Append(save)
	p.nav.Push(i18n.T("Group photo"), vScrollable(col), func() { active = false; photo = nil })
}

type commonGroups struct {
	root   *gtk.Box
	closed bool
}

func (s *commonGroups) Root() gtk.Widgetter { return s.root }
func (s *commonGroups) Refresh()            {}
func (s *commonGroups) Close()              { s.closed = true }
func newCommonGroups(p *chatInfoPanel) infoSection {
	svc, ok := p.h.Backend().(model.SharedGroups)
	if !ok || p.chat.ID == p.selfJID() {
		return nil
	}
	s := &commonGroups{root: infoBlock()}
	s.root.SetVisible(false)
	id := p.chat.ID
	runInfoCall(p.h, func(ctx context.Context) []model.Chat { chats, _ := svc.GroupsInCommon(ctx, id); return chats }, func(chats []model.Chat) {
		if s.closed || len(chats) == 0 {
			return
		}
		s.root.Append(infoLabel(i18n.Tf("Groups in common (%d)", len(chats)), "info-muted"))
		appendGroup := func(c model.Chat) {
			row := gtk.NewButton()
			row.AddCSSClass("info-row-button")
			box := gtk.NewBox(gtk.OrientationHorizontal, 14)
			jobsOf(p.avatars).add(c.ID)
			box.Append(NewAvatar(p.avatars, c.ID, c.Name, memberAvatarSize).Root)
			name := newRowLabel("info-row-title")
			name.SetText(c.Name)
			box.Append(name)
			row.SetChild(box)
			row.ConnectClicked(func() { p.h.SelectChatWith(c) })
			s.root.Append(row)
		}
		// Keep contact info quick to open even for contacts in many groups.
		const preview = 3
		for _, c := range chats[:min(preview, len(chats))] {
			appendGroup(c)
		}
		if len(chats) > preview {
			more := gtk.NewButtonWithLabel(i18n.Tf("View all (%d more)", len(chats)-preview))
			more.AddCSSClass("members-more")
			more.ConnectClicked(func() {
				s.root.Remove(more)
				for _, c := range chats[preview:] {
					appendGroup(c)
				}
			})
			s.root.Append(more)
		}
		s.root.SetVisible(true)
	})
	return s
}

func chooseProfilePhoto(title string, h *Host, ctx context.Context, target gtk.Widgetter, done func(decodedImage, []byte)) {
	col := gtk.BaseWidget(target)
	dialog := gtk.NewFileDialog()
	dialog.SetTitle(title)
	filter := gtk.NewFileFilter()
	filter.AddMIMEType("image/*")
	filter.SetName(i18n.T("Images"))
	filters := gio.NewListStore(gtk.GTypeFileFilter)
	filters.Append(filter.Object)
	dialog.SetFilters(filters)
	dialog.SetDefaultFilter(filter)
	dialog.Open(ctx, h.Window(), func(res gio.AsyncResulter) {
		file, err := dialog.OpenFinish(res)
		if err != nil || file == nil || ctx.Err() != nil || !col.Mapped() {
			return
		}
		path := file.Path()
		col.SetSensitive(false)
		type prepared struct {
			img  decodedImage
			data []byte
			err  error
		}
		runInfoCall(h, func(context.Context) prepared {
			img, data, e := prepareGroupPhoto(path)
			return prepared{img, data, e}
		}, func(r prepared) {
			col.SetSensitive(true)
			if !col.Mapped() {
				return
			}
			if r.err != nil {
				h.Toast(i18n.T("Couldn’t open this photo."))
				return
			}
			done(r.img, r.data)
		})
	})
}

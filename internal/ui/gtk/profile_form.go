package gtkui

import (
	"context"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
)

var iconProfileFolder = iconDef{24, "M2 6a2 2 0 0 1 2-2h6l2 2h8a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2ZM4 6v12h16V8h-9L9 6Z"}

type profileForm struct {
	h    *Host
	ctx  context.Context
	col  *gtk.Box
	svc  model.AccountEditor
	busy bool
}

// Profile data belongs to the drawer or settings screen that requested it.
// Capture the session and widgets on GTK's thread and cancel work on leave.
func profileWork[T any](h *Host, parent context.Context, work func(context.Context) T, done func(T)) {
	if parent.Err() != nil {
		return
	}
	session, post := infoStateOf(h), h.Context().Post
	go func() {
		ctx, cancel := context.WithTimeout(parent, 15*time.Second)
		defer cancel()
		v := work(ctx)
		if parent.Err() != nil {
			return
		}
		post(func() {
			if parent.Err() == nil && infoStateOf(h) == session {
				done(v)
			}
		})
	}()
}

func (f *profileForm) loadAbout(done func(model.ProfileAbout, error)) {
	type result struct {
		value model.ProfileAbout
		err   error
	}
	svc := f.svc
	if svc == nil {
		return
	}
	profileWork(f.h, f.ctx, func(ctx context.Context) result {
		v, err := svc.ProfileAbout(ctx)
		return result{v, err}
	}, func(r result) { done(r.value, r.err) })
}

func (f *profileForm) run(save func(context.Context) error, ok func()) {
	if f.ctx.Err() != nil || f.busy || f.svc == nil {
		return
	}
	f.busy = true
	col := f.col
	col.SetSensitive(false)
	profileWork(f.h, f.ctx, save, func(err error) {
		f.busy = false
		col.SetSensitive(true)
		if err != nil {
			f.h.Toast(i18n.T("Couldn’t save your profile. Please try again."))
			return
		}
		ok()
		f.h.Toast(i18n.T("Profile updated"))
	})
}

// Both Settings and the rail drawer edit the same account and use the same
// preview, confirmation and removal flow.
func (f *profileForm) addPhoto(me, name string, thumbnail *Avatar) *Avatar {
	h, ctx, col, svc := f.h, f.ctx, f.col, f.svc
	alive := func() bool { return ctx.Err() == nil }
	// Avatar loading should end with this form, even if the session stays open.
	c := h.Context()
	avatar := NewAvatar(&Context{Ctx: ctx, Backend: c.Backend, Dark: c.Dark, Post: func(fn func()) {
		c.Post(func() {
			if alive() {
				fn()
			}
		})
	}}, me, name, 120)
	photo := gtk.NewButton()
	photo.AddCSSClass("account-photo")
	photo.SetHAlign(gtk.AlignCenter)
	overlay := gtk.NewOverlay()
	overlay.SetChild(avatar.Root)
	avatar.initials.SetOpacity(0)
	camera := newIcon(channelCamera, 42, "profile-camera")
	camera.SetHAlign(gtk.AlignCenter)
	camera.SetVAlign(gtk.AlignCenter)
	camera.SetCanTarget(false)
	overlay.AddOverlay(camera)
	photo.SetChild(overlay)
	photo.SetSensitive(svc != nil)
	photo.SetCursorFromName("pointer")
	photo.SetTooltipText(i18n.T("Change profile photo"))
	setAccessibleLabel(photo, i18n.T("Change profile photo"))
	col.Append(photo)
	photoOptions := gtk.NewBox(gtk.OrientationHorizontal, 8)
	photoOptions.SetHAlign(gtk.AlignCenter)
	photoOptions.SetVisible(false)
	col.Append(photoOptions)
	var pending []byte
	preview := func(img decodedImage, data []byte) {
		if !alive() {
			return
		}
		pending = data
		avatar.Update("", "")
		avatar.showTexture(texPaintable(memoryTexture(img)))
		photoOptions.SetVisible(true)
	}
	menu := guardPopover(gtk.NewPopover())
	menu.AddCSSClass("chat-menu")
	menu.SetHasArrow(false)
	choices := gtk.NewBox(gtk.OrientationVertical, 0)
	menu.SetChild(choices)
	action := func(icon iconDef, label string, fn func()) *gtk.Button {
		row := gtk.NewBox(gtk.OrientationHorizontal, 12)
		row.Append(newIcon(icon, 18, ""))
		row.Append(gtk.NewLabel(label))
		b := gtk.NewButton()
		b.SetChild(row)
		b.AddCSSClass("msg-action")
		b.SetCursorFromName("pointer")
		b.ConnectClicked(func() {
			menu.Popdown()
			if alive() {
				fn()
			}
		})
		choices.Append(b)
		return b
	}
	action(channelCamera, i18n.T("Take photo"), func() {
		col.SetSensitive(false)
		type result struct {
			img  decodedImage
			data []byte
			err  error
		}
		profileWork(h, ctx, func(work context.Context) result {
			data, err := voip.CapturePhoto(work)
			if err != nil {
				return result{err: err}
			}
			img, data, err := prepareProfilePhoto(data)
			return result{img, data, err}
		}, func(r result) {
			col.SetSensitive(true)
			if r.err != nil {
				h.Toast(i18n.T("Couldn’t take a photo."))
				return
			}
			preview(r.img, r.data)
		})
	})
	action(iconProfileFolder, i18n.T("Upload photo"), func() {
		chooseProfilePhoto(i18n.T("Profile photo"), h, ctx, col, preview)
	})
	photo.ConnectClicked(func() {
		if menu.Parent() == nil {
			menu.SetParent(photo)
		}
		showPopover(menu)
	})
	photo.ConnectUnmap(func() {
		if menu.Parent() != nil {
			menu.Popdown()
			menu.Unparent()
		}
	})
	photoOptions.Append(profileAction(i18n.T("Cancel"), "settings-cancel", func() {
		pending = nil
		avatar.Update(me, name)
		photoOptions.SetVisible(false)
	}))
	photoOptions.Append(profileAction(i18n.T("Save photo"), "settings-save", func() {
		data := pending
		if len(data) == 0 {
			return
		}
		f.run(func(ctx context.Context) error { return svc.SetProfilePhoto(ctx, data) }, func() {
			pending = nil
			if avatar.image != nil && thumbnail != nil {
				thumbnail.showTexture(avatar.image.Paintable())
			}
			photoOptions.SetVisible(false)
		})
	}))
	remove := action(iconQuoteClose, i18n.T("Remove photo"), func() {
		showConfirm(h, confirmSpec{Title: i18n.T("Remove profile photo?"), Confirm: i18n.T("Remove"), SafeDefault: true, Danger: true}, func(ok, _ bool) {
			if !ok || !alive() {
				return
			}
			f.run(func(ctx context.Context) error { return svc.SetProfilePhoto(ctx, nil) }, func() {
				pending = nil
				photoOptions.SetVisible(false)
				avatar.Update(me, name)
				avatar.Reload()
				if thumbnail != nil {
					thumbnail.Reload()
				}
			})
		})
	})
	remove.SetSensitive(svc != nil)

	showPhotoState := func() {
		empty := avatar.initials.Visible()
		camera.SetVisible(empty)
		remove.SetVisible(!empty && !photoOptions.Visible())
	}
	avatar.initials.Connect("notify::visible", showPhotoState)
	photoOptions.Connect("notify::visible", showPhotoState)
	showPhotoState()
	return avatar
}

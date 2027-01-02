package gtkui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

const statusEditorID = "status-editor"

var statusColors = []uint32{0xc3a143, 0x008069, 0x7253a4, 0x932d58, 0x31558a, 0x202020}
var statusFonts = []int32{0, 6, 2, 8}
var statusPalette = iconDef{24, "M12 2C6 2 2 6 2 12s5 10 10 10q4 0 3-4l-1-2h3q5 0 5-5C22 6 17 2 12 2ZM7 10a1.5 1.5 0 1 0 0 3 1.5 1.5 0 1 0 0-3ZM11 6a1.5 1.5 0 1 0 0 3 1.5 1.5 0 1 0 0-3ZM17 8a1.5 1.5 0 1 0 0 3 1.5 1.5 0 1 0 0-3Z"}

type statusEditor struct {
	tab                    *statusTab
	root                   *gtk.Box
	input                  *gtk.TextView
	hint, audienceLabel    *gtk.Label
	send                   *gtk.Button
	audience               model.StatusAudience
	media                  *model.Attachment
	photo                  *gtk.Picture
	video                  *mediaStream
	stop                   func()
	cancel                 context.CancelFunc
	color, font            int
	ready, sending, closed bool
	paged                  bool // shown with Host.ShowPage: the photo clears once the page has faded out
}

func (t *statusTab) chooseMedia() {
	gen := t.gen
	attachChooseFile(t.h, false, func(files []*gio.File) {
		if len(files) == 0 || gen != t.gen || !t.shown {
			return
		}
		if len(files) != 1 {
			t.h.Toast(i18n.T("Choose one photo or video for this update."))
			return
		}
		post := hostPost(t.h)
		go func() {
			file, err := pickFirstAttachable(gfilePaths(files))
			kind := classifyAttachment(file.Mime)
			post(func() {
				if gen != t.gen || !t.shown {
					return
				}
				if err != nil || kind != model.KindImage && kind != model.KindVideo {
					t.h.Toast(i18n.T("Choose a photo or video."))
					return
				}
				t.compose(&model.Attachment{Kind: kind, Path: file.Path, Mime: file.Mime})
			})
		}()
	})
}

func (t *statusTab) compose(media *model.Attachment) {
	if t.editor != nil {
		return
	}
	e := &statusEditor{tab: t, media: media, ready: media == nil}
	t.editor = e
	e.build()
	t.h.ShowPage(FullPage{ID: statusEditorID, Body: e.root, Fade: true, OnClose: e.release, OnRemoved: e.clearPhoto})
	e.paged = t.h.u != nil
	e.input.GrabFocus()
	t.audience(func(a model.StatusAudience) {
		if e.closed {
			return
		}
		e.audience = a
		e.audienceLabel.SetText(statusAudienceLabel(a))
		if a.Mode == "whitelist" && len(a.List) == 0 {
			e.audienceLabel.SetText(i18n.T("No recipients. Select contacts on your phone to share."))
		}
		e.refresh()
	})
}

func (e *statusEditor) build() {
	e.root = gtk.NewBox(gtk.OrientationVertical, 0)
	e.root.AddCSSClass("story-editor")
	e.root.SetVExpand(true)
	e.root.SetHExpand(true)
	bar := gtk.NewBox(gtk.OrientationHorizontal, 12)
	bar.AddCSSClass("status-editor-bar")
	bar.Append(statusButton(iconSidePanelClose, i18n.T("Close"), e.close))
	spacer := gtk.NewBox(gtk.OrientationHorizontal, 0)
	spacer.SetHExpand(true)
	bar.Append(spacer)
	e.root.Append(bar)
	e.input = gtk.NewTextView()
	e.input.SetAcceptsTab(false) // Tab moves on: a status has no use for tab characters
	e.input.SetWrapMode(gtk.WrapWordChar)
	e.input.SetJustification(gtk.JustifyCenter)
	e.input.SetVAlign(gtk.AlignCenter)
	e.input.SetVExpand(true)
	bar.Append(statusEmoji(e.tab.h, func(seq string) { e.input.Buffer().InsertAtCursor(seq); e.input.GrabFocus() }))
	if e.media == nil {
		e.root.AddCSSClass("color0")
		font := gtk.NewButtonWithLabel("Aa")
		font.SetTooltipText(i18n.T("Font"))
		font.AddCSSClass("story-control")
		font.ConnectClicked(func() { cycleStatusStyle(e.root, "font", &e.font, len(statusFonts)); e.input.GrabFocus() })
		bar.Append(font)
		bar.Append(statusButton(statusPalette, i18n.T("Background colour"), func() { cycleStatusStyle(e.root, "color", &e.color, len(statusColors)); e.input.GrabFocus() }))
	} else {
		e.root.AddCSSClass("media-post")
		e.preview()
	}
	overlay := gtk.NewOverlay()
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetChild(e.input)
	scroll.SetVExpand(e.media == nil)
	if e.media != nil {
		scroll.SetMinContentHeight(68)
	}
	overlay.SetChild(scroll)
	e.hint = gtk.NewLabel(i18n.T("Type a status"))
	if e.media != nil {
		e.hint.SetText(i18n.T("Add a caption"))
	}
	e.hint.SetCanTarget(false)
	e.hint.AddCSSClass("status-placeholder")
	overlay.AddOverlay(e.hint)
	e.root.Append(overlay)
	foot := gtk.NewBox(gtk.OrientationHorizontal, 12)
	foot.AddCSSClass("status-editor-bar")
	e.audienceLabel = gtk.NewLabel(i18n.T("Checking status privacy…"))
	e.audienceLabel.SetHAlign(gtk.AlignStart)
	e.audienceLabel.SetVAlign(gtk.AlignCenter)
	e.audienceLabel.SetHExpand(true)
	// One line that takes the row's width when it needs it. A wrapping
	// label that does not fill its row is given the narrowest width that
	// fits the row's height: "Status privacy unavailable" stood on two
	// lines in a 129 px pill on an empty row.
	e.audienceLabel.SetEllipsize(pango.EllipsizeEnd)
	e.audienceLabel.AddCSSClass("status-audience")
	foot.Append(e.audienceLabel)
	e.send = statusButton(iconChatSend, i18n.T("Share status"), e.submit)
	e.send.AddCSSClass("story-send")
	foot.Append(e.send)
	e.root.Append(foot)
	watchEmpty(e.input, e.hint.SetVisible)
	e.input.Buffer().ConnectChanged(e.refresh)
	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(k, _ uint, _ gdk.ModifierType) bool {
		if k == gdk.KEY_Escape {
			e.close()
			return true
		}
		return false
	})
	e.root.AddController(keys)
	e.refresh()
}

func cycleStatusStyle(root *gtk.Box, prefix string, index *int, n int) {
	root.RemoveCSSClass(fmt.Sprint(prefix, *index))
	*index = (*index + 1) % n
	root.AddCSSClass(fmt.Sprint(prefix, *index))
}

func (e *statusEditor) preview() {
	e.photo = gtk.NewPicture()
	e.photo.SetContentFit(gtk.ContentFitContain)
	e.photo.SetCanShrink(true)
	e.photo.SetVExpand(true)
	e.root.Append(e.photo)
	if e.media.Kind == model.KindVideo {
		e.video = newPlayerStream(e.media.Path, true, true)
		show := func() {
			if e.closed || e.ready {
				return
			}
			if e.video.Error() != nil {
				e.tab.h.Toast(i18n.T(storyLoadFailed))
				return
			}
			if e.video.Prepared() {
				e.ready = true
				e.photo.SetPaintable(e.video.Paintable())
				if e.send != nil {
					e.refresh()
				}
			}
		}
		e.video.OnChange(show)
		e.video.Play()
		show()
		return
	}
	req := imageRequest{Path: e.media.Path, W: 1280, H: 900, Scale: 1, Fit: fitContain}
	e.stop = mediaLoaderFor(e.tab.h).Load(req, func(tex cachedTexture, err error) {
		if e.closed {
			return
		}
		if err != nil || tex.Tex == nil {
			e.tab.h.Toast(i18n.T(storyLoadFailed))
			return
		}
		e.photo.SetPaintable(texPaintable(tex.Tex))
		e.ready = true
		if e.send != nil {
			e.refresh()
		}
	})
}

func (e *statusEditor) text() string {
	b := e.input.Buffer()
	start, end := b.Bounds()
	return strings.TrimSpace(b.Text(start, end, true))
}

func (e *statusEditor) refresh() {
	count := e.input.Buffer().CharCount()
	setClass(&e.root.Widget, "long-text", count > 100)
	e.send.SetSensitive(!e.sending && e.ready && e.audience.Mode != "" && (e.audience.Mode != "whitelist" || len(e.audience.List) > 0) && (e.media != nil || count <= 700 && e.text() != ""))
	if count > 700 && e.media == nil {
		e.audienceLabel.SetText(i18n.T("Text statuses are limited to 700 characters."))
	} else if !e.sending && e.audience.Mode != "" && (e.audience.Mode != "whitelist" || len(e.audience.List) > 0) {
		e.audienceLabel.SetText(statusAudienceLabel(e.audience))
	}
}

func (e *statusEditor) submit() {
	if e.closed || e.sending || !e.send.Sensitive() {
		return
	}
	p := model.StatusPost{Text: e.text(), Background: statusColors[e.color], Font: statusFonts[e.font], Audience: e.audience}
	if e.media != nil {
		media := *e.media
		media.Caption = p.Text
		p.Media = &media
	}
	e.sending = true
	e.send.SetSensitive(false)
	e.input.SetEditable(false)
	e.audienceLabel.SetText(i18n.T("Sharing status…"))
	t := e.tab
	ctx, cancel := context.WithTimeout(statusContext(t.h), 5*time.Minute)
	e.cancel = cancel
	post := hostPost(t.h)
	go func() {
		defer cancel()
		err := t.publisher.PostStatus(ctx, p)
		post(func() {
			if e.closed {
				return
			}
			if err != nil {
				e.sending = false
				e.input.SetEditable(true)
				e.audience = model.StatusAudience{}
				e.audienceLabel.SetText(i18n.T("Couldn’t share. Checking status privacy…"))
				t.h.Toast(i18n.T("Couldn't share status. Check the audience and try again."))
				t.audience(func(a model.StatusAudience) {
					if !e.closed {
						e.audience = a
						e.audienceLabel.SetText(statusAudienceLabel(a))
						e.refresh()
					}
				})
				return
			}
			e.close()
			t.h.Toast(i18n.T("Status shared"))
			t.loadOwn()
		})
	}()
}

func (e *statusEditor) close() {
	if !e.closed {
		e.tab.h.ClosePage(statusEditorID)
		e.release()
	}
}

func (e *statusEditor) release() {
	if e.closed {
		return
	}
	e.closed = true
	if e.stop != nil {
		e.stop()
	}
	if e.cancel != nil {
		e.cancel()
	}
	if e.video != nil {
		e.video.Release()
		e.clearPhoto() // it showed the stream: not past the stream's release
	}
	if !e.paged {
		e.clearPhoto()
	}
	e.tab.editor = nil
}

// clearPhoto drops the shown photo (the page has faded out).
func (e *statusEditor) clearPhoto() {
	if e.photo != nil {
		e.photo.SetPaintable(nil)
	}
}

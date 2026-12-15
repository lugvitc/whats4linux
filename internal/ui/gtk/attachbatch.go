package gtkui

import (
	"context"
	"fmt"
	"log"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The batch editor owns a draft while its full-page preview is open.
// Captions belong to files, so changing the selected thumbnail preserves them.
const attachmentBatchPageID = "attachment.batch"

type batchFile struct {
	item    stagedItem
	caption string
}

type attachmentBatchSlot struct{ cur *attachmentBatch }

func attachmentBatchOf(h *Host) *attachmentBatchSlot {
	return hostExt(h, attachmentBatchPageID, func() *attachmentBatchSlot { return &attachmentBatchSlot{} })
}

type attachmentBatch struct {
	ctl      *attachCtl
	chatID   string
	files    []batchFile
	selected int
	sending  bool
	closed   bool
	asking   bool
	root     *gtk.Box
	preview  *gtk.Box
	strip    *gtk.Box
	caption  *gtk.Entry
	send     *gtk.Button
	sendWrap *gtk.Overlay
	count    *gtk.Label
	busy     *gtk.Spinner
	cancel   []func()
	keys     *gtk.EventControllerKey
	keyOwner *gtk.Widget
}

func openAttachmentBatch(c *attachCtl, chatID string, items []stagedItem) {
	if c == nil || c.h == nil || !c.accepts(chatID) || len(items) == 0 {
		return
	}
	slot := attachmentBatchOf(c.h)
	if b := slot.cur; b != nil && !b.closed && b.chatID == chatID {
		if !b.sending {
			for _, it := range items {
				b.files = append(b.files, batchFile{item: it})
			}
			b.selected = len(b.files) - len(items)
			b.render()
		}
		return
	}
	b := &attachmentBatch{ctl: c, chatID: chatID}
	if st := c.states[chatID]; st != nil && !st.Sending() {
		if it, ok := st.Staged(); ok {
			b.files = append(b.files, batchFile{item: it})
			st.Remove() // ownership of a pasted temp file moves to the batch
			delete(c.states, chatID)
			delete(c.suggestDoc, chatID)
			c.changed()
		}
	}
	for _, it := range items {
		b.files = append(b.files, batchFile{item: it})
	}
	b.selected = len(b.files) - len(items)
	b.build()
	slot.cur = b
	if c.h.chat != nil {
		c.h.chat.showAttachmentBatch(b.root)
	}
	b.caption.GrabFocus()
}

func (b *attachmentBatch) build() {
	b.root = gtk.NewBox(gtk.OrientationVertical, 0)
	b.root.AddCSSClass("attach-batch")
	b.root.SetHExpand(true)
	b.root.SetVExpand(true)
	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool { return b.key(keyval, state) })
	b.keys = keys
	if win := b.ctl.h.Window(); win != nil {
		b.keyOwner = gtk.BaseWidget(win)
	} else {
		b.keyOwner = gtk.BaseWidget(b.root)
	}
	b.keyOwner.AddController(keys)
	header := gtk.NewBox(gtk.OrientationHorizontal, 12)
	header.AddCSSClass("attach-batch-header")
	close := gtk.NewButtonWithLabel("×")
	close.AddCSSClass("flat")
	close.SetTooltipText(i18n.T("Close attachment preview"))
	close.ConnectClicked(b.askDiscard)
	header.Append(close)
	title := i18n.T("Attachments")
	if chat, ok := b.ctl.h.OpenChat(); ok && chat.ID == b.chatID {
		title = chat.Name
	}
	label := gtk.NewLabel(title)
	label.SetXAlign(0)
	label.SetHExpand(true)
	header.Append(label)
	b.root.Append(header)
	b.preview = gtk.NewBox(gtk.OrientationVertical, 8)
	b.preview.AddCSSClass("attach-batch-preview")
	b.preview.SetHExpand(true)
	b.preview.SetVExpand(true)
	b.root.Append(b.preview)
	b.caption = gtk.NewEntry()
	b.caption.AddCSSClass("attach-batch-caption")
	b.caption.SetPlaceholderText(i18n.T("Add a caption"))
	b.caption.SetHAlign(gtk.AlignCenter)
	b.caption.SetWidthChars(50)
	b.caption.ConnectChanged(func() {
		if !b.closed && !b.sending && b.selected < len(b.files) {
			b.files[b.selected].caption = b.caption.Text()
		}
	})
	b.root.Append(b.caption)
	footer := gtk.NewBox(gtk.OrientationHorizontal, 12)
	footer.AddCSSClass("attach-batch-footer")
	stripScroll := gtk.NewScrolledWindow()
	stripScroll.SetPolicy(gtk.PolicyAutomatic, gtk.PolicyNever)
	stripScroll.SetHExpand(true)
	stripScroll.SetMinContentWidth(100)
	b.strip = gtk.NewBox(gtk.OrientationHorizontal, 8)
	b.strip.SetHAlign(gtk.AlignCenter)
	stripScroll.SetChild(b.strip)
	footer.Append(stripScroll)
	b.busy = gtk.NewSpinner()
	footer.Append(b.busy)
	b.send = b.ctl.h.chat.input.borrowSend(b.sendAll)
	b.send.SetTooltipText(i18n.T("Send attachments"))
	sendWrap := gtk.NewOverlay()
	sendWrap.AddCSSClass("attach-batch-send-wrap")
	sendWrap.SetChild(b.send)
	b.sendWrap = sendWrap
	b.count = gtk.NewLabel("")
	b.count.AddCSSClass("attach-batch-count")
	b.count.SetHAlign(gtk.AlignEnd)
	b.count.SetVAlign(gtk.AlignStart)
	sendWrap.AddOverlay(b.count)
	footer.Append(sendWrap)
	b.root.Append(footer)
	b.render()
}

func (b *attachmentBatch) key(keyval uint, state gdk.ModifierType) bool {
	if b.closed || b.asking {
		return false
	}
	switch keyval {
	case gdk.KEY_Escape:
		b.askDiscard()
		return true
	case gdk.KEY_Return, gdk.KEY_KP_Enter:
		if state&(gdk.ControlMask|gdk.ShiftMask|gdk.AltMask|gdk.SuperMask) == 0 {
			b.sendAll()
			return true
		}
	}
	return false
}

func (b *attachmentBatch) clearPictures() {
	for _, cancel := range b.cancel {
		cancel()
	}
	b.cancel = nil
	for child := b.preview.FirstChild(); child != nil; child = b.preview.FirstChild() {
		b.preview.Remove(child)
	}
	for child := b.strip.FirstChild(); child != nil; child = b.strip.FirstChild() {
		b.strip.Remove(child)
	}
}

func (b *attachmentBatch) render() {
	b.clearPictures()
	if len(b.files) == 0 {
		return
	}
	if b.selected >= len(b.files) {
		b.selected = len(b.files) - 1
	}
	it := b.files[b.selected].item
	if pictureKind(it.Att.Kind) {
		picture := gtk.NewPicture()
		picture.SetContentFit(gtk.ContentFitContain)
		picture.SetCanShrink(true)
		picture.SetHExpand(true)
		picture.SetVExpand(true)
		picture.SetAlternativeText(it.Name)
		b.preview.Append(picture)
		path := it.Att.Path
		b.cancel = append(b.cancel, mediaLoaderFor(b.ctl.h).Load(imageRequest{Path: path, W: 900, H: 600, Scale: max(b.root.ScaleFactor(), 1), Fit: fitContain}, func(t cachedTexture, err error) {
			if !b.closed && err == nil && t.Tex != nil {
				picture.SetPaintable(texPaintable(t.Tex))
			}
		}))
	} else {
		file := gtk.NewLabel(kindEmoji(it.Att.Kind) + "\n" + it.Name + "\n" + formatKB(it.Size))
		file.AddCSSClass("attach-batch-file")
		file.SetHExpand(true)
		file.SetVExpand(true)
		b.preview.Append(file)
	}
	b.caption.SetText(b.files[b.selected].caption)
	b.caption.SetVisible(!captionless(it.Att.Kind))
	b.caption.SetSensitive(!b.sending)
	b.send.SetSensitive(!b.sending)
	b.busy.SetSpinning(b.sending)
	b.count.SetText(fmt.Sprintf("%d", len(b.files)))
	for i, file := range b.files {
		index := i
		wrap := gtk.NewOverlay()
		wrap.AddCSSClass("attach-batch-tile-wrap")
		button := gtk.NewButton()
		button.AddCSSClass("attach-batch-tile")
		if i == b.selected {
			button.AddCSSClass("selected")
		}
		button.SetTooltipText(file.item.Name)
		button.SetSensitive(!b.sending)
		button.ConnectClicked(func() { b.selected = index; b.render() })
		if pictureKind(file.item.Att.Kind) {
			pic := gtk.NewPicture()
			pic.SetSizeRequest(52, 52)
			pic.SetContentFit(gtk.ContentFitCover)
			button.SetChild(pic)
			b.cancel = append(b.cancel, mediaLoaderFor(b.ctl.h).Load(imageRequest{Path: file.item.Att.Path, W: 52, H: 52, Scale: max(b.root.ScaleFactor(), 1), Fit: fitCover}, func(t cachedTexture, err error) {
				if !b.closed && err == nil && t.Tex != nil {
					pic.SetPaintable(texPaintable(t.Tex))
				}
			}))
		} else {
			button.SetLabel(kindEmoji(file.item.Att.Kind))
		}
		wrap.SetChild(button)
		remove := gtk.NewButtonWithLabel("×")
		remove.AddCSSClass("attach-batch-tile-remove")
		remove.SetHAlign(gtk.AlignEnd)
		remove.SetVAlign(gtk.AlignStart)
		remove.SetTooltipText(i18n.T("Remove file"))
		remove.SetSensitive(!b.sending)
		remove.ConnectClicked(func() { b.removeAt(index) })
		wrap.AddOverlay(remove)
		b.strip.Append(wrap)
	}
	add := gtk.NewButtonWithLabel("+")
	add.AddCSSClass("attach-batch-tile")
	add.SetTooltipText(i18n.T("Add files"))
	add.SetSensitive(!b.sending)
	add.ConnectClicked(func() {
		attachChooseFile(b.ctl.h, true, func(files []*gio.File) {
			if len(files) > 0 && !b.closed {
				b.ctl.StageResolved(b.chatID, func() []string { return gfilePaths(files) }, false)
			}
		})
	})
	b.strip.Append(add)
}

func (b *attachmentBatch) removeAt(index int) {
	if b.sending || len(b.files) == 0 {
		return
	}
	if index < 0 || index >= len(b.files) {
		return
	}
	b.ctl.drop(tempOf(b.files[index].item))
	b.files = append(b.files[:index], b.files[index+1:]...)
	if len(b.files) == 0 {
		b.close()
		return
	}
	if index < b.selected {
		b.selected--
	}
	b.render()
}

func (b *attachmentBatch) sendAll() {
	if b.sending || len(b.files) == 0 {
		return
	}
	for _, f := range b.files {
		if captionTooLong(f.item.Att.Kind, f.caption) {
			b.ctl.deps.toast(i18n.T("The caption is too long"))
			return
		}
	}
	svc := b.ctl.service()
	if svc == nil {
		return
	}
	files := append([]batchFile(nil), b.files...)
	ctx := b.ctl.deps.ctx()
	b.sending = true
	b.render()
	b.ctl.deps.run(func() {
		sent := 0
		var failure error
		for _, f := range files {
			att := f.item.Att
			if !captionless(att.Kind) {
				att.Caption = f.caption
			}
			msg, err := svc.SendMedia(ctx, b.chatID, att, model.SendOptions{})
			if err != nil && msg.ID == "" {
				failure = err
				break
			}
			if err != nil {
				log.Printf("attach %s: send: %v", b.chatID, err)
			}
			sent++
		}
		b.ctl.deps.post(func() { b.sent(sent, failure) })
	})
}

func (b *attachmentBatch) sent(sent int, failure error) {
	for _, file := range b.files[:sent] {
		b.ctl.drop(tempOf(file.item))
	}
	b.files = b.files[sent:]
	b.sending = false
	if failure != nil && !b.closed {
		b.ctl.deps.toast(sendMediaErrorText(failure))
	}
	if b.closed {
		b.release()
		return
	}
	if len(b.files) == 0 {
		b.close()
		return
	}
	b.selected = 0
	b.render()
}

func (b *attachmentBatch) closedByHost() {
	if b.keyOwner != nil && b.keys != nil {
		b.keyOwner.RemoveController(b.keys)
		b.keyOwner, b.keys = nil, nil
	}
	if b.sendWrap != nil {
		b.sendWrap.SetChild(nil)
		b.ctl.h.chat.input.returnSend()
		b.sendWrap = nil
	}
	if b.ctl.h.chat != nil {
		b.ctl.h.chat.hideAttachmentBatch(b.root)
	}
	b.closed = true
	b.clearPictures()
	if attachmentBatchOf(b.ctl.h).cur == b {
		attachmentBatchOf(b.ctl.h).cur = nil
	}
	if !b.sending {
		b.release()
	}
}

func (b *attachmentBatch) close() {
	if b == nil || b.closed {
		return
	}
	b.closedByHost()
}

func (b *attachmentBatch) askDiscard() {
	if b == nil || b.closed || b.asking {
		return
	}
	if len(b.files) == 0 {
		b.close()
		return
	}
	b.asking = true
	d := newAlertDialog(i18n.T("Discard selection?"))
	d.SetButtons([]string{i18n.T("Cancel"), i18n.T("Discard")})
	d.SetCancelButton(0)
	d.SetDefaultButton(0)
	d.SetModal(true)
	d.Choose(context.Background(), b.ctl.h.Window(), func(res gio.AsyncResulter) {
		choice, err := d.ChooseFinish(res)
		b.asking = false
		if err == nil && choice == 1 && !b.closed {
			b.close()
		}
	})
}

func (b *attachmentBatch) release() {
	for _, file := range b.files {
		b.ctl.drop(tempOf(file.item))
	}
	b.files = nil
}

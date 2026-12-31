package gtkui

import (
	"context"
	"fmt"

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
	item      stagedItem
	caption   string
	fromDraft bool
}

type attachmentBatchSlot struct{ cur *attachmentBatch }

func attachmentBatchOf(h *Host) *attachmentBatchSlot {
	return hostExt(h, attachmentBatchPageID, func() *attachmentBatchSlot { return &attachmentBatchSlot{} })
}

type batchTile struct {
	wrap   *gtk.Overlay
	button *gtk.Button
	cancel func()
}

type attachmentBatch struct {
	ctl           *attachCtl
	reply         *quoteView
	chatID        string
	files         []batchFile
	tiles         []*batchTile
	selected      int
	closed        bool
	asking        bool
	root          *gtk.Box
	preview       *gtk.Box
	strip         *gtk.Box
	addBtn        *gtk.Button
	input         *composer
	caption       *gtk.Box
	draft         string // restored on discard or if its file isn't sent with a caption
	sticker       *gtk.CheckButton
	send          *gtk.Button
	sendWrap      *gtk.Overlay
	count         *gtk.Label
	previewCancel func()
	keys          *gtk.EventControllerKey
	keyOwner      *gtk.Widget
}

func openAttachmentBatch(c *attachCtl, chatID string, items []stagedItem) {
	if c == nil || c.h == nil || len(items) == 0 {
		return
	}
	if c.h.chat == nil || !c.accepts(chatID) {
		for _, it := range items {
			c.dropItem(it)
		}
		return
	}
	slot := attachmentBatchOf(c.h)
	if b := slot.cur; b != nil && !b.closed && b.chatID == chatID {
		b.addFiles(items)
		return
	}
	k := c.h.chat.input
	b := &attachmentBatch{ctl: c, chatID: chatID, input: k, draft: k.text()}
	if st := c.states[chatID]; st != nil && !st.Sending() {
		if it, ok := st.Staged(); ok {
			items = append([]stagedItem{it}, items...)
			st.Remove() // ownership of a pasted temp file moves to the batch
			delete(c.states, chatID)
			delete(c.suggestDoc, chatID)
			c.changed()
		}
	}
	b.build()
	b.addFiles(items)
	slot.cur = b
	c.h.chat.showAttachmentBatch(b.root)
	if b.caption.Visible() {
		k.focus()
		k.updateMentions()
	}
}

func (b *attachmentBatch) addFiles(items []stagedItem) {
	if len(b.files) > 0 {
		b.saveCaption()
	}
	prev := b.selected
	seed := b.draft != ""
	for _, f := range b.files {
		if f.fromDraft {
			seed = false
			break
		}
	}
	b.selected = len(b.files)
	b.ensureAddButton()
	for _, it := range items {
		f := batchFile{item: it}
		// Seed just one caption, even if the user pastes more files later.
		if seed && !captionless(it.Att.Kind) {
			b.selected = len(b.files)
			f.caption, f.fromDraft = b.draft, true
			seed = false
		}
		b.files = append(b.files, f)
		tile := b.newTile(f)
		var after gtk.Widgetter
		if len(b.tiles) > 0 {
			after = b.tiles[len(b.tiles)-1].wrap
		}
		b.strip.InsertChildAfter(tile.wrap, after)
		b.tiles = append(b.tiles, tile)
	}
	b.updateTileSelection(prev, b.selected)
	b.renderPreview()
}

// Read the outgoing markup after any mention pick has finished applying its
// tag. A buffer changed callback would capture the visible name too early.
func (b *attachmentBatch) saveCaption() {
	b.files[b.selected].caption = b.input.text()
}

func (b *attachmentBatch) selectFile(index int) {
	if b.closed || index < 0 || index >= len(b.files) {
		return
	}
	b.saveCaption()
	prev := b.selected
	b.selected = index
	if prev == index {
		return
	}
	b.updateTileSelection(prev, index)
	b.renderPreview()
}

func (b *attachmentBatch) updateTileSelection(prev, cur int) {
	if prev >= 0 && prev < len(b.tiles) && prev != cur {
		b.tiles[prev].button.RemoveCSSClass("selected")
	}
	if cur >= 0 && cur < len(b.tiles) {
		b.tiles[cur].button.AddCSSClass("selected")
	}
}

func (b *attachmentBatch) tileIndex(t *batchTile) int {
	for i, cur := range b.tiles {
		if cur == t {
			return i
		}
	}
	return -1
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
	close := gtk.NewButton()
	close.SetChild(newIcon(iconSidePanelClose, backIconSize, ""))
	close.AddCSSClass("header-button")
	close.AddCSSClass("attach-batch-close")
	close.SetTooltipText(i18n.T("Close attachment preview"))
	setAccessibleLabel(close, i18n.T("Close attachment preview"))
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
	b.sticker = gtk.NewCheckButtonWithLabel(i18n.T("Send as sticker"))
	b.sticker.ConnectToggled(func() {
		if b.closed || b.selected >= len(b.files) {
			return
		}
		att := &b.files[b.selected].item.Att
		if !canToggleSticker(att.Mime) || (att.Kind != model.KindImage && att.Kind != model.KindSticker) {
			return
		}
		if b.sticker.Active() {
			att.Kind = model.KindSticker
		} else {
			att.Kind = model.KindImage
		}
		b.caption.SetVisible(!b.sticker.Active())
	})
	header.Append(b.sticker)
	b.root.Append(header)
	if rb := replyBarOf(b.ctl.h); rb != nil && rb.active() {
		q := newQuoteView(b.ctl.h)
		q.show(rb.quote, b.ctl.h.Context().Dark != nil && b.ctl.h.Context().Dark())
		b.root.Append(q.box)
		b.reply = q
	}
	b.preview = gtk.NewBox(gtk.OrientationVertical, 8)
	b.preview.AddCSSClass("attach-batch-preview")
	b.preview.SetHExpand(true)
	b.preview.SetVExpand(true)
	b.root.Append(b.preview)
	b.caption = gtk.NewBox(gtk.OrientationHorizontal, 0)
	b.caption.AddCSSClass("composer-pill")
	b.caption.AddCSSClass("attach-batch-caption")
	b.input.borrowForBatch(b)
	b.root.Append(b.caption)
	footer := gtk.NewBox(gtk.OrientationHorizontal, 12)
	footer.AddCSSClass("attach-batch-footer")
	stripScroll := gtk.NewScrolledWindow()
	stripScroll.SetPolicy(gtk.PolicyAutomatic, gtk.PolicyNever)
	stripScroll.SetHExpand(true)
	stripScroll.SetMinContentWidth(100)
	b.strip = gtk.NewBox(gtk.OrientationHorizontal, 8)
	b.strip.SetHomogeneous(true) // one tile size, whatever a thumbnail asks for
	b.strip.SetHAlign(gtk.AlignCenter)
	stripScroll.SetChild(b.strip)
	footer.Append(stripScroll)
	b.send = b.input.send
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
}

func (b *attachmentBatch) key(keyval uint, state gdk.ModifierType) bool {
	if b.closed || b.asking {
		return false
	}
	if b.input.preedit {
		return false
	}
	// Window capture runs before the text view. Let the picker handle
	// Enter, Tab, navigation and Escape before sending or discarding.
	if b.input.key(keyval, state) {
		return true
	}
	if keyval == gdk.KEY_Escape {
		b.askDiscard()
		return true
	}
	return false
}

func (b *attachmentBatch) clearPreview() {
	if b.previewCancel != nil {
		b.previewCancel()
		b.previewCancel = nil
	}
	for child := b.preview.FirstChild(); child != nil; child = b.preview.FirstChild() {
		b.preview.Remove(child)
	}
}

func (b *attachmentBatch) clearPictures() {
	b.clearPreview()
	for _, tile := range b.tiles {
		if tile.cancel != nil {
			tile.cancel()
		}
	}
	b.tiles = nil
	b.addBtn = nil
	for child := b.strip.FirstChild(); child != nil; child = b.strip.FirstChild() {
		b.strip.Remove(child)
	}
}

func (b *attachmentBatch) ensureAddButton() {
	if b.addBtn != nil {
		return
	}
	add := gtk.NewButton()
	add.SetChild(newIcon(iconEmojiMore, 24, "")) // the plain plus
	add.AddCSSClass("attach-batch-tile")
	add.AddCSSClass("attach-batch-add")
	add.SetTooltipText(i18n.T("Add files"))
	setAccessibleLabel(add, i18n.T("Add files"))
	add.ConnectClicked(func() {
		attachChooseFile(b.ctl.h, true, func(files []*gio.File) {
			if len(files) > 0 && !b.closed {
				b.ctl.StageResolved(b.chatID, func() []string { return gfilePaths(files) }, false)
			}
		})
	})
	b.addBtn = add
	b.strip.Append(add)
}

func (b *attachmentBatch) newTile(file batchFile) *batchTile {
	tile := &batchTile{}
	wrap := gtk.NewOverlay()
	wrap.AddCSSClass("attach-batch-tile-wrap")
	button := gtk.NewButton()
	button.AddCSSClass("attach-batch-tile")
	button.SetTooltipText(file.item.Name)
	button.ConnectClicked(func() {
		if i := b.tileIndex(tile); i >= 0 {
			b.selectFile(i)
		}
	})
	if pictureKind(file.item.Att.Kind) {
		pic := gtk.NewPicture()
		pic.SetSizeRequest(52, 52)
		pic.SetContentFit(gtk.ContentFitCover)
		button.SetChild(pic)
		tile.cancel = mediaLoaderFor(b.ctl.h).Load(imageRequest{Path: file.item.Att.Path, W: 52, H: 52, Scale: max(b.root.ScaleFactor(), 1), Fit: fitCover}, func(t cachedTexture, err error) {
			if !b.closed && err == nil && t.Tex != nil {
				pic.SetPaintable(texPaintable(t.Tex))
			}
		})
	} else {
		button.SetChild(newIcon(mediaIconDef(file.item.Att.Kind), 22, ""))
		setAccessibleLabel(button, file.item.Name)
	}
	wrap.SetChild(button)
	remove := gtk.NewButton()
	remove.SetChild(newIcon(iconSidePanelClose, 14, ""))
	remove.AddCSSClass("attach-batch-tile-remove")
	remove.SetHAlign(gtk.AlignEnd)
	remove.SetVAlign(gtk.AlignStart)
	remove.SetTooltipText(i18n.T("Remove file"))
	setAccessibleLabel(remove, i18n.T("Remove file"))
	remove.ConnectClicked(func() {
		if i := b.tileIndex(tile); i >= 0 {
			b.removeAt(i)
		}
	})
	wrap.AddOverlay(remove)
	tile.wrap = wrap
	tile.button = button
	return tile
}

func (b *attachmentBatch) renderPreview() {
	b.clearPreview()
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
		b.previewCancel = mediaLoaderFor(b.ctl.h).Load(imageRequest{Path: path, W: 900, H: 600, Scale: max(b.root.ScaleFactor(), 1), Fit: fitContain}, func(t cachedTexture, err error) {
			if !b.closed && err == nil && t.Tex != nil {
				picture.SetPaintable(texPaintable(t.Tex))
			}
		})
	} else {
		file := gtk.NewBox(gtk.OrientationVertical, 10)
		file.SetVAlign(gtk.AlignCenter)
		file.Append(newIcon(mediaIconDef(it.Att.Kind), 40, ""))
		file.Append(gtk.NewLabel(it.Name + "\n" + formatKB(it.Size)))
		file.AddCSSClass("attach-batch-file")
		file.SetHExpand(true)
		file.SetVExpand(true)
		b.preview.Append(file)
	}
	b.sticker.SetVisible(canToggleSticker(it.Att.Mime) && (it.Att.Kind == model.KindImage || it.Att.Kind == model.KindSticker))
	b.sticker.SetActive(it.Att.Kind == model.KindSticker)
	if caption := b.files[b.selected].caption; caption != b.input.text() {
		b.input.setText(caption)
	}
	b.caption.SetVisible(!captionless(it.Att.Kind))
	b.send.SetSensitive(true)
	b.count.SetText(fmt.Sprintf("%d", len(b.files)))
}

func (b *attachmentBatch) removeAt(index int) {
	if b.closed || len(b.files) == 0 {
		return
	}
	if index < 0 || index >= len(b.files) {
		return
	}
	b.saveCaption()
	b.ctl.dropItem(b.files[index].item)
	b.files = append(b.files[:index], b.files[index+1:]...)
	tile := b.tiles[index]
	if tile.cancel != nil {
		tile.cancel()
	}
	b.strip.Remove(tile.wrap)
	b.tiles = append(b.tiles[:index], b.tiles[index+1:]...)
	if len(b.files) == 0 {
		b.close()
		return
	}
	if index < b.selected {
		b.selected--
	} else if b.selected >= len(b.files) {
		b.selected = len(b.files) - 1
	}
	b.updateTileSelection(-1, b.selected)
	b.renderPreview()
}

func (b *attachmentBatch) sendAll() {
	if b.closed || b.asking || len(b.files) == 0 || b.input.locked || b.input.held {
		return
	}
	b.saveCaption()
	for _, f := range b.files {
		if captionTooLong(f.item.Att.Kind, f.caption) {
			b.ctl.deps.toast(i18n.T("The caption is too long"))
			return
		}
	}
	v := b.ctl.h.chat
	if v == nil || v.ctl.chatID() != b.chatID || b.ctl.service() == nil {
		return
	}
	opts := v.sendOptionsOf(b.chatID)
	for _, f := range b.files {
		if f.fromDraft && !captionless(f.item.Att.Kind) {
			b.draft = ""
			break
		}
	}
	files := b.files
	b.files = nil // transfer ownership, including pasted temp files
	b.close()
	v.ctl.queueUploads(b.ctl, files, opts)
	if !opts.IsZero() {
		for _, source := range v.input.acc.sources {
			source.Sent(b.chatID)
		}
	}
}

func (b *attachmentBatch) closedByHost() {
	if b.reply != nil {
		b.reply.dropThumb()
		b.reply = nil
	}
	if b.keyOwner != nil && b.keys != nil {
		b.keyOwner.RemoveController(b.keys)
		b.keyOwner, b.keys = nil, nil
	}
	if b.sendWrap != nil {
		b.sendWrap.SetChild(nil)
		b.input.returnFromBatch()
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
	b.release()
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
		b.ctl.dropItem(file.item)
	}
	b.files = nil
}

package gtkui

import (
	"context"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Attachment registrations (M4 Task 7): the "Photos & videos" and
// "Document" attach menu entries (before M6's Poll and Contact), the
// "attach.preview" card above the input row, the send interceptor and
// enabler that send a staged attachment with the composer text as caption
// (R-M4-5), paste and drop hooks, logout reset and screenshot actions.

// Attach menu icons (Material "photo_library" and "description"; React's
// entries read "📷 Photos & videos" and "📄 Document").
const (
	iconAttachPhotos   = "M22 16V4c0-1.1-.9-2-2-2H8c-1.1 0-2 .9-2 2v12c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2zm-11-4l2.03 2.71L16 11l4 5H8l3-4zM2 6v14c0 1.1.9 2 2 2h14v-2H4V6H2z"
	iconAttachDocument = "M14 2H6c-1.1 0-1.99.9-1.99 2L4 20c0 1.1.89 2 1.99 2H18c1.1 0 2-.9 2-2V8l-6-6zm2 16H8v-2h8v2zm0-4H8v-2h8v2zm-3-5V3.5L18.5 9H13z"
)

// attachInterceptPrio orders the attachment interceptor among others.
const attachInterceptPrio = 10

func init() { registerAttachExtensions() }

// registerAttachExtensions registers every attachment extension (init;
// tests call it after isolateExtensions).
func registerAttachExtensions() {
	registerBubblePart(BubblePartSpec{ID: "attach.upload", Slot: SlotContent, Kinds: []model.MessageKind{kindUpload}, New: newUploadPart})
	registerAttachMenuItem(AttachMenuItem{
		ID: "photos", Label: "Photos & videos", Icon: iconAttachPhotos, Order: 10,
		Visible:  attachMenuVisible,
		Activate: func(h *Host, chatID string) { attachPick(h, chatID, false) },
	})
	registerAttachMenuItem(AttachMenuItem{
		ID: "document", Label: "Document", Icon: iconAttachDocument, Order: 20,
		Visible:  attachMenuVisible,
		Activate: func(h *Host, chatID string) { attachPick(h, chatID, true) },
	})
	registerComposerAccessory(ComposerAccessorySpec{
		ID: "attach.preview", Slot: ComposerAbove, Order: 10, New: newAttachPreview,
	})
	registerSendInterceptor(attachInterceptPrio, attachIntercept)
	registerSendEnabler(attachPendingAny)
	registerStartup("attach.paste", attachPasteStartup)
	registerStartup("attach.drop", attachDropStartup)
	registerEventHandler(model.EventLoggedOut, "attach-reset", func(h *Host, _ model.Event) {
		if c := attachCtlOf(h); c != nil {
			c.Reset()
		}
		setDropActive(h, false)
	})
	registerAttachShots()
}

// attachMenuVisible: files can be attached when the backend sends media
// and the chat is not a channel (the backend refuses channel media).
func attachMenuVisible(h *Host, chatID string) bool {
	if _, ok := h.Backend().(model.MediaService); !ok {
		return false
	}
	return chatKindOf(chatID) != model.ChatNewsletter
}

// attachChooseFile opens the file chooser (photos and videos filter
// unless document) and calls cb on the main thread with the chosen file
// (nil = cancelled). Its path is resolved off the main thread (a GVfs
// location can block). Replaced in tests.
var attachChooseFile = func(h *Host, document bool, cb func(files []*gio.File)) {
	d := gtk.NewFileDialog()
	d.SetModal(true)
	if document {
		d.SetTitle(i18n.T("Document"))
	} else {
		d.SetTitle(i18n.T("Photos & videos"))
		f := gtk.NewFileFilter()
		f.SetName(i18n.T("Photos & videos"))
		f.AddMIMEType("image/*")
		f.AddMIMEType("video/*")
		store := gio.NewListStore(gtk.GTypeFileFilter)
		store.Append(f.Object)
		d.SetFilters(store)
		d.SetDefaultFilter(f)
	}
	d.OpenMultiple(context.Background(), h.Window(), func(res gio.AsyncResulter) {
		list, err := d.OpenMultipleFinish(res)
		if err != nil || list == nil {
			cb(nil)
			return
		}
		files := make([]*gio.File, 0, list.NItems())
		for i := uint(0); i < list.NItems(); i++ {
			if obj := list.Item(i); obj != nil {
				files = append(files, &gio.File{Object: obj})
			}
		}
		cb(files)
	})
}

// attachPick runs the file chooser for chatID and stages the choice
// (React: one file per pick).
func attachPick(h *Host, chatID string, document bool) {
	c := attachCtlOf(h)
	if c == nil || !c.CanStage(chatID) {
		return
	}
	attachChooseFile(h, document, func(files []*gio.File) {
		if len(files) != 0 {
			c.StageResolvedBatch(chatID, func() []string { return gfilePaths(files) }, document)
		}
	})
}

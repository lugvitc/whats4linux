package gtkui

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Icons from the WhatsApp Web chat-list overflow menu (24x24 viewBox).
var (
	iconMenuBizTools   = iconDef{24, "M5 4h14c.28 0 .52.1.71.29.2.19.29.43.29.71 0 .28-.1.52-.29.71A.94.94 0 0 1 19 6H5a.97.97 0 0 1-.71-.29A.97.97 0 0 1 4 5c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29Zm0 16a.97.97 0 0 1-.71-.29A.97.97 0 0 1 4 19v-5h-.17a.96.96 0 0 1-.78-.36c-.2-.24-.27-.52-.2-.84l1-5a.99.99 0 0 1 .35-.58c.18-.14.4-.22.63-.22h14.35a.99.99 0 0 1 .97.8l1 5c.07.32 0 .6-.2.84a.96.96 0 0 1-.77.36H20v5c0 .28-.1.52-.29.71A.94.94 0 0 1 19 20a.97.97 0 0 1-.71-.29A.97.97 0 0 1 18 19v-5h-4v5c0 .28-.1.52-.29.71A.94.94 0 0 1 13 20H5Zm1-2h6v-4H6v4Zm-.95-6h13.9l-.6-3H5.65l-.6 3Z"}
	iconMenuNewGroup   = iconDef{24, "M12.5 11.95a5.96 5.96 0 0 0 0-7.9c1 .13 1.83.57 2.5 1.32.67.75 1 1.63 1 2.63s-.33 1.88-1 2.63a3.97 3.97 0 0 1-2.5 1.32ZM17.45 20a3.65 3.65 0 0 0 .55-2v-1c0-.6-.13-1.17-.4-1.71a5.11 5.11 0 0 0-1.05-1.44c.85.3 1.64.69 2.36 1.16A2.25 2.25 0 0 1 20 17v1c0 .55-.2 1.02-.59 1.41-.39.4-.86.59-1.41.59h-.55ZM20 11h-1a.97.97 0 0 1-.71-.29A.97.97 0 0 1 18 10c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29h1V8c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29.28 0 .52.1.71.29.2.19.29.43.29.71v1h1c.28 0 .52.1.71.29.2.19.29.43.29.71 0 .28-.1.52-.29.71A.94.94 0 0 1 23 11h-1v1c0 .28-.1.52-.29.71A.94.94 0 0 1 21 13a.97.97 0 0 1-.71-.29A.97.97 0 0 1 20 12v-1ZM8 12a3.9 3.9 0 0 1-2.83-1.18A3.85 3.85 0 0 1 4 8c0-1.1.4-2.04 1.17-2.83A3.85 3.85 0 0 1 8 4c1.1 0 2.04.4 2.82 1.17A3.85 3.85 0 0 1 12 8c0 1.1-.4 2.04-1.18 2.82A3.85 3.85 0 0 1 8 12Zm-8 6v-.8c0-.57.15-1.09.44-1.56a2.9 2.9 0 0 1 1.16-1.09 13.76 13.76 0 0 1 9.65-1.16c1.07.26 2.12.64 3.15 1.16.48.25.87.61 1.16 1.09.3.47.44 1 .44 1.56v.8c0 .55-.2 1.02-.59 1.41-.39.4-.86.59-1.41.59H2c-.55 0-1.02-.2-1.41-.59C.19 19.02 0 18.55 0 18Zm8-8c.55 0 1.02-.2 1.41-.59.4-.39.59-.86.59-1.41 0-.55-.2-1.02-.59-1.41C9.02 6.19 8.55 6 8 6c-.55 0-1.02.2-1.41.59C6.19 6.98 6 7.45 6 8c0 .55.2 1.02.59 1.41.39.4.86.59 1.41.59Zm-6 8h12v-.8a.97.97 0 0 0-.5-.85c-.9-.45-1.8-.79-2.72-1.01a11.6 11.6 0 0 0-5.55 0c-.92.22-1.83.56-2.73 1.01a.97.97 0 0 0-.5.85v.8Z"}
	iconMenuAdvertise  = iconDef{24, "M21 13h-2a.97.97 0 0 1-.71-.29A.97.97 0 0 1 18 12c0-.28.1-.52.29-.71.19-.2.43-.29.71-.29h2c.28 0 .52.1.71.29.2.19.29.43.29.71 0 .28-.1.52-.29.71A.94.94 0 0 1 21 13Zm-4.4 3.8a.91.91 0 0 1 .65-.4c.27-.03.52.03.75.2l1.6 1.2c.23.17.37.38.4.65.03.27-.03.52-.2.75a.91.91 0 0 1-.65.4c-.27.03-.52-.03-.75-.2l-1.6-1.2a.91.91 0 0 1-.4-.65c-.03-.27.03-.52.2-.75Zm3-10.6L18 7.4c-.23.17-.48.23-.75.2a.91.91 0 0 1-.65-.4 1.03 1.03 0 0 1-.2-.75.91.91 0 0 1 .4-.65l1.6-1.2c.23-.17.48-.23.75-.2s.48.17.65.4c.17.23.23.48.2.75a.91.91 0 0 1-.4.65ZM5 15H4c-.55 0-1.02-.2-1.41-.59-.4-.39-.59-.86-.59-1.41v-2c0-.55.2-1.02.59-1.41C2.98 9.19 3.45 9 4 9h4l3.47-2.1c.34-.2.68-.2 1.02 0 .34.2.51.5.51.87v8.45c0 .39-.17.68-.51.88-.34.2-.68.2-1.02 0L8 15H7v3c0 .28-.1.52-.29.71A.94.94 0 0 1 6 19a.97.97 0 0 1-.71-.29A.97.97 0 0 1 5 18v-3Zm6-.55v-4.9L8.55 11H4v2h4.55L11 14.45Zm3 .9v-6.7A4.57 4.57 0 0 1 15.5 12a4.57 4.57 0 0 1-1.5 3.35Z"}
	iconMenuBroadcast  = iconDef{24, "M17.52 3c1.5 0 2.7 1.2 2.7 2.7v1.36a.95.95 0 0 1-1.9 0V5.7c0-.4-.3-.7-.7-.7H4.29c-.4 0-.7.3-.7.7l.21 10.48c0 .4.3.7.7.7h3.3l-.08 2.13 2.38-2.13h1.85a.95.95 0 0 1-.1 1.9H10.8l-3.5 3a.9.9 0 0 1-.5.2 1 1 0 0 1-1-1v-2.2H4.5c-1.5 0-2.7-1.2-2.7-2.7L1.6 5.71A2.7 2.7 0 0 1 4.3 3h13.22Zm2.16 6.52a1 1 0 0 1 1.41.12l.25.32a7.7 7.7 0 0 1-.28 9.85l-.23.23a1 1 0 0 1-1.39-1.44l.17-.17a5.71 5.71 0 0 0-.05-7.5l-.06-.09a1 1 0 0 1 .18-1.32ZM16.55 11.77a1 1 0 0 1 1.4.13 4.25 4.25 0 0 1-.16 5.76 1 1 0 1 1-1.38-1.44c.67-.64.9-2 .02-3.04a1 1 0 0 1 .12-1.4ZM13.3 13.9a1 1 0 1 1 1.42 1.42 1 1 0 0 1-1.42-1.42Z"}
	iconMenuCatalogue  = iconDef{24, "M5 21c-.55 0-1.02-.2-1.41-.59-.4-.39-.59-.86-.59-1.41V5c0-.55.2-1.02.59-1.41C3.98 3.19 4.45 3 5 3h14c.55 0 1.02.2 1.41.59.4.39.59.86.59 1.41v14c0 .55-.2 1.02-.59 1.41-.39.4-.86.59-1.41.59H5Zm0-2h3.32v-3.32H5V19Zm5.32 0h3.36v-3.32h-3.36V19Zm5.36 0H19v-3.32h-3.32V19ZM5 13.68h3.32v-3.36H5v3.36Zm5.32 0h3.36v-3.36h-3.36v3.36Zm5.36 0H19v-3.36h-3.32v3.36ZM5 8.32h3.32V5H5v3.32Zm5.32 0h3.36V5h-3.36v3.32Zm5.36 0H19V5h-3.32v3.32Z"}
	iconMenuQuickReply = iconDef{24, "M11 21h-1l1-7H7.5c-.58 0-.57-.32-.38-.66.19-.34.05-.08.07-.12C8.48 10.94 10.42 7.54 13 3h1l-1 7h3.5c.49 0 .56.33.47.51l-.07.15C12.96 17.55 11 21 11 21Z"}
	iconMenuStarred    = iconDef{24, "M12 17.27 18.18 21l-1.64-7.03L22 9.24l-7.19-.62L12 2 9.19 8.62 2 9.24l5.45 4.73L5.82 21 12 17.27Z"}
	iconMenuSelect     = iconDef{24, "M19 3H5c-1.1 0-2 .9-2 2v14c0 1.1.9 2 2 2h14c1.1 0 2-.9 2-2V5c0-1.1-.9-2-2-2Zm-9 14-5-5 1.41-1.41L10 14.17l7.59-7.59L19 8l-9 9Z"}
	iconMenuLists      = iconDef{24, "M4 6H2v14c0 1.1.9 2 2 2h14v-2H4V6Zm16-4H8c-1.1 0-2 .9-2 2v12c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2V4c0-1.1-.9-2-2-2Zm-3 9h-4v4h-2v-4H7V9h4V5h2v4h4v2Z"}
	iconMenuMarkRead   = iconDef{24, "M3 9 .94 5.53A1 1 0 0 1 1.79 4h17.54C20.81 4 22 5.2 22 6.67v10.66c0 1.48-1.2 2.67-2.67 2.67H5.67A2.67 2.67 0 0 1 3 17.33V9Zm2-.55L3.53 6h15.8c.37 0 .67.3.67.67v10.66c0 .37-.3.67-.67.67H5.67a.67.67 0 0 1-.67-.67V8.45ZM7 10a1 1 0 0 1 1-1h9a1 1 0 1 1 0 2H8a1 1 0 0 1-1-1Zm0 4a1 1 0 0 1 1-1h6a1 1 0 1 1 0 2H8a1 1 0 0 1-1-1Z"}
	iconMenuAppLock    = iconDef{24, "M18 8h-1V6c0-2.76-2.24-5-5-5S7 3.24 7 6v2H6c-1.1 0-2 .9-2 2v10c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2V10c0-1.1-.9-2-2-2Zm-6 9c-1.1 0-2-.9-2-2s.9-2 2-2 2 .9 2 2-.9 2-2 2Zm3.1-9H8.9V6c0-1.71 1.39-3.1 3.1-3.1 1.71 0 3.1 1.39 3.1 3.1v2Z"}
	iconMenuLogout     = iconDef{24, "M5 21q-.825 0-1.413-.588T3 19V5q0-.825.588-1.413T5 3h7v2H5v14h7v2H5Zm11-4-1.375-1.45 2.55-2.55H9v-2h8.175l-2.55-2.55L16 7l5 5-5 5Z"}
)

type headerOverflowItem struct {
	label  string
	icon   iconDef
	danger bool
	sep    bool
	run    func(s *Sidebar)
}

func (s *Sidebar) newHeaderMenuPopover() *gtk.Popover {
	pop := gtk.NewPopover()
	pop.SetHasArrow(false)
	pop.AddCSSClass("chat-menu")
	pop.AddCSSClass("header-chat-menu")

	list := gtk.NewBox(gtk.OrientationVertical, 0)

	openBiz := func(pageID string) func(*Sidebar) {
		return func(s *Sidebar) {
			h := s.c.host()
			if h == nil {
				return
			}
			s.ShowTab(bizToolsTabID)
			if pageID != "" {
				showBizPage(h, pageID)
			}
		}
	}

	items := []headerOverflowItem{
		{label: i18n.T("Business tools"), icon: iconMenuBizTools, run: openBiz("")},
		{label: i18n.T("New group"), icon: iconMenuNewGroup, run: func(s *Sidebar) { openNewGroupDialog(s.c.host(), s) }},
		{label: i18n.T("Advertise"), icon: iconMenuAdvertise, run: openBiz(bizPageAdvertise)},
		{label: i18n.T("Business broadcast"), icon: iconMenuBroadcast, run: openBiz(bizPageBroadcasts)},
		{label: i18n.T("Catalogue"), icon: iconMenuCatalogue, run: openBiz(bizPageCatalogue)},
		{label: i18n.T("Quick replies"), icon: iconMenuQuickReply, run: openBiz(bizPageQuickReplies)},
		{label: i18n.T("Starred messages"), icon: iconMenuStarred, run: func(s *Sidebar) { openStarredPage(s.c.host()) }},
		{label: i18n.T("Select chats"), icon: iconMenuSelect, run: func(s *Sidebar) { s.setSelectMode(true) }},
		{label: i18n.T("Lists"), icon: iconMenuLists, run: openBiz(bizPageLists)},
		{label: i18n.T("Mark all as read"), icon: iconMenuMarkRead, run: func(s *Sidebar) { s.markAllRead() }},
		{sep: true},
		{label: i18n.T("App lock"), icon: iconMenuAppLock, run: func(s *Sidebar) { openAppLockDialog(s.c.host()) }},
		{label: i18n.T("Log out"), icon: iconMenuLogout, danger: true, run: func(s *Sidebar) {
			if s.Root != nil {
				gtk.BaseWidget(s.Root).ActivateAction(actionLogout, nil)
			}
		}},
	}

	for _, it := range items {
		if it.sep {
			sep := gtk.NewSeparator(gtk.OrientationHorizontal)
			list.Append(sep)
			continue
		}
		item := it
		btn := gtk.NewButton()
		btn.AddCSSClass("msg-action")
		btn.SetHasFrame(false)
		btn.SetCursorFromName("pointer")
		if item.danger {
			btn.AddCSSClass("danger")
		}
		setAccessibleLabel(btn, item.label)

		row := gtk.NewBox(gtk.OrientationHorizontal, 12)
		row.SetHAlign(gtk.AlignStart)
		followUIScale(row, func(percent int) { row.SetSpacing(scaleSize(12, percent)) })
		icon := newIcon(item.icon, 18, "msg-action-icon")
		icon.SetVAlign(gtk.AlignCenter)
		lbl := gtk.NewLabel(item.label)
		lbl.SetXAlign(0)
		lbl.SetVAlign(gtk.AlignCenter)
		row.Append(icon)
		row.Append(lbl)
		btn.SetChild(row)

		btn.ConnectClicked(func() {
			pop.Popdown()
			safeCall("header menu "+item.label, func() { item.run(s) })
		})
		list.Append(btn)
	}

	pop.SetChild(list)
	return pop
}

// markAllRead marks every unread chat in the inbox read on the backend and
// clears the local unread badges immediately.
func (s *Sidebar) markAllRead() {
	if s == nil || s.inbox == nil || s.inbox.list == nil {
		return
	}
	var ids []string
	for _, c := range s.inbox.list.chats {
		if view.ShowsUnread(c) {
			ids = append(ids, c.ID)
		}
	}
	h := s.c.host()
	if len(ids) == 0 {
		if h != nil {
			h.Toast(i18n.T("All chats are already read"))
		}
		return
	}
	for i := range s.inbox.list.chats {
		if view.ShowsUnread(s.inbox.list.chats[i]) {
			s.inbox.list.chats[i].Unread = 0
			s.inbox.list.chats[i].MarkedUnread = false
		}
	}
	s.refresh()
	if h != nil {
		h.Toast(fmt.Sprintf(i18n.T("Marked %d chats as read"), len(ids)))
	}
	c := s.c
	if c == nil || c.Backend == nil {
		return
	}
	go func() {
		ctx := ctxOf(c)
		for _, id := range ids {
			if err := c.Backend.MarkRead(ctx, id, nil); err != nil && ctx.Err() == nil {
				log.Printf("mark all read %s: %v", id, err)
			}
		}
	}()
}

// --- Select chats mode ---

func (s *Sidebar) ensureSelectBar() *gtk.Box {
	if s.selectBar != nil {
		return s.selectBar
	}
	bar := gtk.NewBox(gtk.OrientationHorizontal, 6)
	bar.AddCSSClass("select-chats-bar")
	bar.SetVisible(false)

	countLbl := gtk.NewLabel("0 selected")
	countLbl.AddCSSClass("select-chats-count")
	countLbl.SetXAlign(0)
	countLbl.SetHExpand(true)
	s.selectCount = countLbl
	bar.Append(countLbl)

	readBtn := gtk.NewButtonWithLabel(i18n.T("Read"))
	readBtn.AddCSSClass("select-chats-btn")
	readBtn.ConnectClicked(func() { s.bulkMarkRead() })
	bar.Append(readBtn)

	archBtn := gtk.NewButtonWithLabel(i18n.T("Archive"))
	archBtn.AddCSSClass("select-chats-btn")
	archBtn.ConnectClicked(func() { s.bulkArchive() })
	bar.Append(archBtn)

	doneBtn := gtk.NewButtonWithLabel(i18n.T("Done"))
	doneBtn.AddCSSClass("select-chats-btn")
	doneBtn.AddCSSClass("primary")
	doneBtn.ConnectClicked(func() { s.setSelectMode(false) })
	bar.Append(doneBtn)

	s.selectBar = bar
	if s.inbox != nil && s.inbox.root != nil {
		s.inbox.root.Prepend(bar)
	}
	return bar
}

func (s *Sidebar) setSelectMode(on bool) {
	if s.selectedIDs == nil {
		s.selectedIDs = make(map[string]bool)
	}
	s.selectMode = on
	if !on {
		clear(s.selectedIDs)
	}
	bar := s.ensureSelectBar()
	bar.SetVisible(on)
	s.updateSelectBar()
	s.syncSelectRowClasses()
}

func (s *Sidebar) toggleSelectChat(chatID string) {
	if s.selectedIDs == nil {
		s.selectedIDs = make(map[string]bool)
	}
	if s.selectedIDs[chatID] {
		delete(s.selectedIDs, chatID)
	} else {
		s.selectedIDs[chatID] = true
	}
	s.updateSelectBar()
	s.syncSelectRowClasses()
}

func (s *Sidebar) updateSelectBar() {
	if s.selectCount == nil {
		return
	}
	n := len(s.selectedIDs)
	if n == 1 {
		s.selectCount.SetText(i18n.T("1 selected"))
	} else {
		s.selectCount.SetText(fmt.Sprintf(i18n.T("%d selected"), n))
	}
}

func (s *Sidebar) syncSelectRowClasses() {
	s.eachRow(func(_ *sidebarPage, r *chatRow) {
		if s.selectMode && s.selectedIDs[r.id] {
			r.root.AddCSSClass("chat-row-selected")
		} else {
			r.root.RemoveCSSClass("chat-row-selected")
		}
	})
}

func (s *Sidebar) bulkMarkRead() {
	ids := make([]string, 0, len(s.selectedIDs))
	for id := range s.selectedIDs {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return
	}
	for i := range s.inbox.list.chats {
		if s.selectedIDs[s.inbox.list.chats[i].ID] {
			s.inbox.list.chats[i].Unread = 0
			s.inbox.list.chats[i].MarkedUnread = false
		}
	}
	s.setSelectMode(false)
	s.refresh()
	if h := s.c.host(); h != nil {
		h.Toast(fmt.Sprintf(i18n.T("Marked %d chats as read"), len(ids)))
	}
	c := s.c
	if c == nil || c.Backend == nil {
		return
	}
	go func() {
		ctx := ctxOf(c)
		for _, id := range ids {
			if err := c.Backend.MarkRead(ctx, id, nil); err != nil && ctx.Err() == nil {
				log.Printf("bulk mark read %s: %v", id, err)
			}
		}
	}()
}

func (s *Sidebar) bulkArchive() {
	ids := make([]string, 0, len(s.selectedIDs))
	for id := range s.selectedIDs {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return
	}
	act, ok := s.c.Backend.(chatActions)
	s.setSelectMode(false)
	if !ok {
		if h := s.c.host(); h != nil {
			h.Toast(i18n.T("Archive not available"))
		}
		return
	}
	go func() {
		ctx := ctxOf(s.c)
		for _, id := range ids {
			if err := act.ToggleChatArchive(ctx, id, true); err != nil && ctx.Err() == nil {
				log.Printf("bulk archive %s: %v", id, err)
			}
		}
		s.c.Post(func() {
			s.refresh()
			if h := s.c.host(); h != nil {
				h.Toast(fmt.Sprintf(i18n.T("Archived %d chats"), len(ids)))
			}
		})
	}()
}

// --- Modal theme helper ---

func applyHostTheme(h *Host, win *gtk.Window) {
	if h == nil || win == nil {
		return
	}
	if w := h.Window(); w != nil {
		win.SetTransientFor(w)
		if w.HasCSSClass("dark") {
			win.AddCSSClass("dark")
		} else {
			win.RemoveCSSClass("dark")
		}
	}
	win.SetModal(true)
}

// --- New group dialog ---

func openNewGroupDialog(h *Host, s *Sidebar) {
	if h == nil {
		return
	}
	win := gtk.NewWindow()
	win.SetTitle(i18n.T("New group"))
	win.SetDefaultSize(420, 480)
	win.SetResizable(false)
	applyHostTheme(h, win)

	box := gtk.NewBox(gtk.OrientationVertical, 12)
	box.AddCSSClass("new-group-dialog")

	title := gtk.NewLabel(i18n.T("New group"))
	title.AddCSSClass("app-lock-title")
	title.SetXAlign(0)
	box.Append(title)

	nameEntry := gtk.NewEntry()
	nameEntry.SetPlaceholderText(i18n.T("Group name"))
	nameEntry.SetMaxLength(100)
	box.Append(nameEntry)

	searchEntry := gtk.NewEntry()
	searchEntry.SetPlaceholderText(i18n.T("Search contacts to add"))
	box.Append(searchEntry)

	selected := make(map[string]bool)
	listBox := gtk.NewBox(gtk.OrientationVertical, 2)
	listBox.AddCSSClass("new-group-list")

	type contactItem struct {
		id   string
		name string
	}
	var contacts []contactItem
	seen := make(map[string]bool)
	if s != nil && s.inbox != nil && s.inbox.list != nil {
		for _, ch := range s.inbox.list.chats {
			if ch.Kind == model.ChatGroup || ch.ID == "" || seen[ch.ID] {
				continue
			}
			if strings.HasSuffix(ch.ID, "@newsletter") || strings.HasSuffix(ch.ID, "@broadcast") {
				continue
			}
			seen[ch.ID] = true
			name := ch.Name
			if name == "" {
				name = ch.ID
			}
			contacts = append(contacts, contactItem{id: ch.ID, name: name})
		}
	}

	renderContacts := func(filter string) {
		for c := listBox.FirstChild(); c != nil; {
			next := gtk.BaseWidget(c).NextSibling()
			listBox.Remove(c)
			c = next
		}
		q := strings.ToLower(strings.TrimSpace(filter))
		for _, ct := range contacts {
			if q != "" && !strings.Contains(strings.ToLower(ct.name), q) {
				continue
			}
			item := ct
			cb := gtk.NewCheckButtonWithLabel(item.name)
			cb.AddCSSClass("new-group-member-row")
			cb.SetActive(selected[item.id])
			cb.ConnectToggled(func() {
				if cb.Active() {
					selected[item.id] = true
				} else {
					delete(selected, item.id)
				}
			})
			listBox.Append(cb)
		}
		if listBox.FirstChild() == nil {
			empty := gtk.NewLabel(i18n.T("No contacts found"))
			empty.AddCSSClass("app-lock-sub")
			empty.SetMarginTop(16)
			empty.SetMarginBottom(16)
			listBox.Append(empty)
		}
	}
	renderContacts("")
	searchEntry.ConnectChanged(func() { renderContacts(searchEntry.Text()) })

	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetChild(listBox)
	box.Append(scroll)

	errLbl := gtk.NewLabel("")
	errLbl.AddCSSClass("app-lock-error")
	errLbl.SetXAlign(0)
	errLbl.SetVisible(false)
	box.Append(errLbl)

	actions := gtk.NewBox(gtk.OrientationHorizontal, 8)
	actions.SetHAlign(gtk.AlignEnd)
	cancelBtn := gtk.NewButtonWithLabel(i18n.T("Cancel"))
	cancelBtn.AddCSSClass("select-chats-btn")
	cancelBtn.ConnectClicked(func() { win.Close() })
	actions.Append(cancelBtn)

	createBtn := gtk.NewButtonWithLabel(i18n.T("Create group"))
	createBtn.AddCSSClass("select-chats-btn")
	createBtn.AddCSSClass("primary")
	createBtn.ConnectClicked(func() {
		name := strings.TrimSpace(nameEntry.Text())
		if name == "" {
			errLbl.SetText(i18n.T("Enter a group name"))
			errLbl.SetVisible(true)
			return
		}
		gc, ok := h.Backend().(model.GroupManager)
		if !ok {
			errLbl.SetText(i18n.T("Creating groups is not available on this backend"))
			errLbl.SetVisible(true)
			return
		}
		participants := make([]string, 0, len(selected))
		for id := range selected {
			participants = append(participants, id)
		}
		createBtn.SetSensitive(false)
		go func() {
			chat, _, err := gc.CreateGroup(ctxOf(h.c), model.NewGroup{Name: name, Members: participants})
			glib.IdleAdd(func() {
				if err != nil {
					createBtn.SetSensitive(true)
					errLbl.SetText(fmt.Sprintf(i18n.T("Could not create group: %v"), err))
					errLbl.SetVisible(true)
					return
				}
				win.Close()
				h.Toast(fmt.Sprintf(i18n.T("Created group \"%s\""), chat.Name))
				if s != nil && chat.ID != "" {
					s.Select(chat.ID)
				}
			})
		}()
	})
	actions.Append(createBtn)
	box.Append(actions)

	win.SetChild(box)
	win.Present()
	nameEntry.GrabFocus()
}

// --- App lock ---

type appLockConfig struct {
	Hash string `json:"hash"`
}

func appLockConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, misc.APP_NAME, "app_lock.json"), nil
}

func loadAppLockHash() string {
	p, err := appLockConfigPath()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	var cfg appLockConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return ""
	}
	return cfg.Hash
}

func saveAppLockHash(hash string) error {
	p, err := appLockConfigPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	if hash == "" {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	data, err := json.Marshal(appLockConfig{Hash: hash})
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
}

const appLockPBKDF2Iter = 100_000

func hashPasscode(pin string) string {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		panic(fmt.Errorf("app lock salt: %w", err))
	}
	dk, err := pbkdf2.Key(sha256.New, pin, salt, appLockPBKDF2Iter, 32)
	if err != nil {
		panic(fmt.Errorf("app lock kdf: %w", err))
	}
	return "pbkdf2$" + hex.EncodeToString(salt) + "$" + hex.EncodeToString(dk)
}

func verifyPasscode(pin, stored string) bool {
	if strings.HasPrefix(stored, "pbkdf2$") {
		parts := strings.Split(stored, "$")
		if len(parts) != 3 {
			return false
		}
		salt, err := hex.DecodeString(parts[1])
		if err != nil {
			return false
		}
		want, err := hex.DecodeString(parts[2])
		if err != nil {
			return false
		}
		got, err := pbkdf2.Key(sha256.New, pin, salt, appLockPBKDF2Iter, len(want))
		if err != nil {
			return false
		}
		return subtle.ConstantTimeCompare(got, want) == 1
	}
	sum := sha256.Sum256([]byte("whats4linux-lock:" + pin))
	legacy := hex.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(legacy), []byte(stored)) == 1
}

func openAppLockDialog(h *Host) {
	if h == nil {
		return
	}
	existing := loadAppLockHash()
	if existing != "" {
		showAppLockScreen(h, existing)
		return
	}
	win := gtk.NewWindow()
	win.SetTitle(i18n.T("App lock"))
	win.SetDefaultSize(360, 240)
	win.SetResizable(false)
	applyHostTheme(h, win)

	box := gtk.NewBox(gtk.OrientationVertical, 12)
	box.AddCSSClass("app-lock-dialog")

	title := gtk.NewLabel(i18n.T("Set up App lock"))
	title.AddCSSClass("app-lock-title")
	title.SetXAlign(0)
	box.Append(title)

	sub := gtk.NewLabel(i18n.T("Enter a passcode (at least 4 characters) to lock Whats4Linux."))
	sub.AddCSSClass("app-lock-sub")
	sub.SetWrap(true)
	sub.SetXAlign(0)
	box.Append(sub)

	entry := gtk.NewPasswordEntry()
	entry.SetShowPeekIcon(true)
	box.Append(entry)

	errLbl := gtk.NewLabel("")
	errLbl.AddCSSClass("app-lock-error")
	errLbl.SetXAlign(0)
	errLbl.SetVisible(false)
	box.Append(errLbl)

	actions := gtk.NewBox(gtk.OrientationHorizontal, 8)
	actions.SetHAlign(gtk.AlignEnd)
	cancelBtn := gtk.NewButtonWithLabel(i18n.T("Cancel"))
	cancelBtn.AddCSSClass("select-chats-btn")
	cancelBtn.ConnectClicked(func() { win.Close() })
	actions.Append(cancelBtn)

	lockBtn := gtk.NewButtonWithLabel(i18n.T("Enable & Lock"))
	lockBtn.AddCSSClass("select-chats-btn")
	lockBtn.AddCSSClass("primary")
	lockBtn.ConnectClicked(func() {
		pin := entry.Text()
		if len(pin) < 4 {
			errLbl.SetText(i18n.T("Passcode must be at least 4 characters"))
			errLbl.SetVisible(true)
			return
		}
		hash := hashPasscode(pin)
		if err := saveAppLockHash(hash); err != nil {
			errLbl.SetText(fmt.Sprintf(i18n.T("Could not save passcode: %v"), err))
			errLbl.SetVisible(true)
			return
		}
		win.Close()
		showAppLockScreen(h, hash)
	})
	actions.Append(lockBtn)
	box.Append(actions)

	win.SetChild(box)
	win.Present()
	entry.GrabFocus()
}

func showAppLockScreen(h *Host, hash string) {
	showAppLockScreenWithCallback(h, hash, nil)
}

func enforceAppLockOnStartup(h *Host) {
	if h == nil {
		return
	}
	hash := loadAppLockHash()
	if hash == "" {
		return
	}
	win := h.Window()
	if win != nil {
		win.SetSensitive(false)
	}
	showAppLockScreenWithCallback(h, hash, func() {
		if w := h.Window(); w != nil {
			w.SetSensitive(true)
			w.Present()
		}
	})
}

func showAppLockScreenWithCallback(h *Host, hash string, onUnlock func()) {
	win := gtk.NewWindow()
	win.SetTitle(i18n.T("Whats4Linux Locked"))
	win.SetDefaultSize(360, 260)
	win.SetResizable(false)
	win.SetDeletable(false)
	applyHostTheme(h, win)

	box := gtk.NewBox(gtk.OrientationVertical, 12)
	box.AddCSSClass("app-lock-dialog")
	box.SetVAlign(gtk.AlignCenter)

	icon := newIcon(iconMenuAppLock, 32, "msg-action-icon")
	icon.SetHAlign(gtk.AlignCenter)
	box.Append(icon)

	title := gtk.NewLabel(i18n.T("Whats4Linux is locked"))
	title.AddCSSClass("app-lock-title")
	title.SetHAlign(gtk.AlignCenter)
	box.Append(title)

	sub := gtk.NewLabel(i18n.T("Enter your passcode to unlock."))
	sub.AddCSSClass("app-lock-sub")
	sub.SetHAlign(gtk.AlignCenter)
	box.Append(sub)

	entry := gtk.NewPasswordEntry()
	entry.SetShowPeekIcon(true)
	box.Append(entry)

	errLbl := gtk.NewLabel("")
	errLbl.AddCSSClass("app-lock-error")
	errLbl.SetHAlign(gtk.AlignCenter)
	errLbl.SetVisible(false)
	box.Append(errLbl)

	var failed int
	var lockedUntil time.Time
	tryUnlock := func() {
		if !lockedUntil.IsZero() && time.Now().Before(lockedUntil) {
			errLbl.SetText(i18n.T("Too many attempts. Try again shortly."))
			errLbl.SetVisible(true)
			return
		}
		if verifyPasscode(entry.Text(), hash) {
			win.SetDeletable(true)
			win.Close()
			if onUnlock != nil {
				onUnlock()
			}
			return
		}
		failed++
		if failed >= 3 {
			lockedUntil = time.Now().Add(time.Duration(failed-2) * 5 * time.Second)
		}
		errLbl.SetText(i18n.T("Incorrect passcode"))
		errLbl.SetVisible(true)
		entry.SetText("")
		entry.GrabFocus()
	}
	entry.ConnectActivate(tryUnlock)

	btns := gtk.NewBox(gtk.OrientationHorizontal, 8)
	btns.SetHAlign(gtk.AlignCenter)

	disableBtn := gtk.NewButtonWithLabel(i18n.T("Disable lock"))
	disableBtn.AddCSSClass("select-chats-btn")
	disableBtn.ConnectClicked(func() {
		if !verifyPasscode(entry.Text(), hash) {
			errLbl.SetText(i18n.T("Enter passcode first to disable"))
			errLbl.SetVisible(true)
			return
		}
		if err := saveAppLockHash(""); err != nil {
			errLbl.SetText(fmt.Sprintf(i18n.T("Could not disable lock: %v"), err))
			errLbl.SetVisible(true)
			return
		}
		win.SetDeletable(true)
		win.Close()
		if onUnlock != nil {
			onUnlock()
		}
		h.Toast(i18n.T("App lock disabled"))
	})
	btns.Append(disableBtn)

	unlockBtn := gtk.NewButtonWithLabel(i18n.T("Unlock"))
	unlockBtn.AddCSSClass("select-chats-btn")
	unlockBtn.AddCSSClass("primary")
	unlockBtn.ConnectClicked(tryUnlock)
	btns.Append(unlockBtn)
	box.Append(btns)

	win.SetChild(box)
	win.Present()
	entry.GrabFocus()
}

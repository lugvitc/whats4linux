package gtkui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	bizHelpCentreURL    = "https://faq.whatsapp.com/"
	bizHelpBusinessURL  = "https://business.whatsapp.com/"
	bizHelpSupportURL   = "https://www.whatsapp.com/contact/noclient/"
	bizAudienceMaxShown = 5
)

// newBizPageShell wraps a business sub-page with a fixed top header bar and a
// padded scrollable content column so cards never stick to window edges.
func newBizPageShell(cssClass, title, subtitle string) (*gtk.Box, *gtk.Box) {
	root := gtk.NewBox(gtk.OrientationVertical, 0)
	root.AddCSSClass("biz-page")
	if cssClass != "" {
		root.AddCSSClass(cssClass)
	}
	root.SetHExpand(true)
	root.SetVExpand(true)

	header := gtk.NewBox(gtk.OrientationVertical, 2)
	header.AddCSSClass("biz-page-header")

	titleLbl := gtk.NewLabel(title)
	titleLbl.AddCSSClass("biz-page-title")
	titleLbl.SetXAlign(0)
	titleLbl.SetWrap(true)
	header.Append(titleLbl)

	if subtitle != "" {
		subLbl := gtk.NewLabel(subtitle)
		subLbl.AddCSSClass("biz-page-subtitle")
		subLbl.SetXAlign(0)
		subLbl.SetWrap(true)
		header.Append(subLbl)
	}
	root.Append(header)

	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetHExpand(true)
	scroll.SetVExpand(true)
	scroll.AddCSSClass("biz-page-scroll")

	wrap := gtk.NewBox(gtk.OrientationVertical, 0)
	wrap.AddCSSClass("biz-page-content")
	wrap.SetHExpand(true)
	wrap.SetVAlign(gtk.AlignStart)

	col := gtk.NewBox(gtk.OrientationVertical, 16)
	col.SetHAlign(gtk.AlignCenter)
	col.SetHExpand(true)
	col.SetSizeRequest(620, -1)
	wrap.Append(col)

	scroll.SetChild(wrap)
	root.Append(scroll)
	return root, col
}

func newBizInfoCard(icon iconDef, title, body string) *gtk.Box {
	card := gtk.NewBox(gtk.OrientationVertical, 8)
	card.AddCSSClass("biz-card")

	row := gtk.NewBox(gtk.OrientationHorizontal, 12)
	row.SetVAlign(gtk.AlignStart)

	iconWrap := gtk.NewBox(gtk.OrientationHorizontal, 0)
	iconWrap.AddCSSClass("biz-card-icon")
	iconWrap.SetVAlign(gtk.AlignCenter)
	iconWrap.Append(newIcon(icon, 22, "biz-muted-icon"))
	row.Append(iconWrap)

	text := gtk.NewBox(gtk.OrientationVertical, 4)
	text.SetHExpand(true)

	tLbl := gtk.NewLabel(title)
	tLbl.AddCSSClass("settings-row-title")
	tLbl.SetXAlign(0)
	tLbl.SetWrap(true)
	text.Append(tLbl)

	bLbl := gtk.NewLabel(body)
	bLbl.AddCSSClass("settings-row-desc")
	bLbl.SetXAlign(0)
	bLbl.SetWrap(true)
	text.Append(bLbl)

	row.Append(text)
	card.Append(row)
	return card
}

func newBizLinkCard(icon iconDef, title, desc, buttonLabel string, onClick func()) *gtk.Box {
	card := gtk.NewBox(gtk.OrientationHorizontal, 12)
	card.AddCSSClass("biz-card")
	card.AddCSSClass("biz-link-card")
	card.SetVAlign(gtk.AlignCenter)

	iconWrap := gtk.NewBox(gtk.OrientationHorizontal, 0)
	iconWrap.AddCSSClass("biz-card-icon")
	iconWrap.SetVAlign(gtk.AlignCenter)
	iconWrap.Append(newIcon(icon, 22, "biz-muted-icon"))
	card.Append(iconWrap)

	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)

	tLbl := gtk.NewLabel(title)
	tLbl.AddCSSClass("settings-row-title")
	tLbl.SetXAlign(0)
	tLbl.SetWrap(true)
	text.Append(tLbl)

	if desc != "" {
		dLbl := gtk.NewLabel(desc)
		dLbl.AddCSSClass("settings-row-desc")
		dLbl.SetXAlign(0)
		dLbl.SetWrap(true)
		text.Append(dLbl)
	}
	card.Append(text)

	btn := gtk.NewButtonWithLabel(buttonLabel)
	btn.AddCSSClass("biz-btn-secondary")
	btn.SetVAlign(gtk.AlignCenter)
	btn.SetCursorFromName("pointer")
	btn.ConnectClicked(onClick)
	card.Append(btn)

	return card
}

// newBizCataloguePage shows the Catalogue info/empty state.
func newBizCataloguePage(h *Host) gtk.Widgetter {
	scroll, col := newBizPageShell(
		"biz-catalogue-page",
		i18n.T("Catalogue"),
		i18n.T("Show products and services"),
	)

	emptyCard := gtk.NewBox(gtk.OrientationVertical, 12)
	emptyCard.AddCSSClass("biz-card")
	emptyCard.AddCSSClass("biz-empty-card")
	emptyCard.SetHAlign(gtk.AlignFill)

	hero := gtk.NewBox(gtk.OrientationHorizontal, 0)
	hero.AddCSSClass("biz-empty-icon")
	hero.SetHAlign(gtk.AlignCenter)
	hero.Append(newIcon(iconSettingsGear, 28, "biz-hero-svg"))
	emptyCard.Append(hero)

	hTitle := gtk.NewLabel(i18n.T("Manage your catalogue on your phone"))
	hTitle.AddCSSClass("settings-row-title")
	hTitle.SetJustify(gtk.JustifyCenter)
	hTitle.SetWrap(true)
	emptyCard.Append(hTitle)

	hDesc := gtk.NewLabel(i18n.T("Catalogue items sync from WhatsApp Business on your primary phone. Add, edit, or hide products and collections in the mobile app to keep them updated here."))
	hDesc.AddCSSClass("settings-row-desc")
	hDesc.SetJustify(gtk.JustifyCenter)
	hDesc.SetWrap(true)
	hDesc.SetMaxWidthChars(54)
	emptyCard.Append(hDesc)

	actions := gtk.NewBox(gtk.OrientationHorizontal, 10)
	actions.SetHAlign(gtk.AlignCenter)

	learnBtn := gtk.NewButtonWithLabel(i18n.T("Learn more"))
	learnBtn.AddCSSClass("biz-btn-secondary")
	learnBtn.SetCursorFromName("pointer")
	learnBtn.ConnectClicked(func() {
		openLinkFn(bizHelpCentreURL)
	})
	actions.Append(learnBtn)

	refreshBtn := gtk.NewButtonWithLabel(i18n.T("Sync tips"))
	refreshBtn.AddCSSClass("biz-btn-primary")
	refreshBtn.SetCursorFromName("pointer")
	refreshBtn.ConnectClicked(func() {
		if h != nil {
			h.Toast(i18n.T("Open WhatsApp Business on your phone → Business tools → Catalogue to refresh items."))
		}
	})
	actions.Append(refreshBtn)

	emptyCard.Append(actions)
	col.Append(emptyCard)

	col.Append(newBizInfoCard(
		iconSettingsChat,
		i18n.T("Keep products easy to browse"),
		i18n.T("Include clear photos, prices, and short descriptions on your phone so customers can ask about items directly in chat."),
	))

	return scroll
}

type bizQuickReply struct {
	Shortcut string `json:"shortcut"`
	Message  string `json:"message"`
}

func bizQuickRepliesPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, misc.APP_NAME, "quick_replies.json"), nil
}

func loadBizQuickReplies() []bizQuickReply {
	path, err := bizQuickRepliesPath()
	if err != nil {
		return nil
	}
	data, err := readCappedFile(path, bizAudienceMaxBytes)
	if err != nil {
		return nil
	}
	var out []bizQuickReply
	if err := json.Unmarshal(data, &out); err != nil {
		return nil
	}
	return out
}

func saveBizQuickReplies(items []bizQuickReply) error {
	path, err := bizQuickRepliesPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// bizAsyncCall runs f off the GTK main thread with a timeout, then posts
// done to the main loop. A nil host or a missing Post callback runs done
// synchronously (the same fallback runInfoCall uses), so a page built
// without a full UI still behaves. Callers must not touch GTK from f.
func bizAsyncCall(h *Host, f func(ctx context.Context) error, done func(err error)) {
	if h == nil || h.Context() == nil || h.Context().Post == nil {
		done(f(ctxOf(h.Context())))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(ctxOf(h.Context()), bizAsyncTimeout)
		defer cancel()
		err := f(ctx)
		h.Context().Post(func() { done(err) })
	}()
}

const bizAsyncTimeout = 30 * time.Second

// newBizQuickRepliesPage is backed by model.QuickReplyService (WhatsApp
// appstate WAPatchRegular) when available, falling back to local JSON storage.
func newBizQuickRepliesPage(h *Host) gtk.Widgetter {
	scroll, col := newBizPageShell(
		"biz-quick-replies-page",
		i18n.T("Quick replies"),
		i18n.T("Reuse frequent messages"),
	)

	var qrSvc model.QuickReplyService
	if h != nil {
		qrSvc, _ = h.Backend().(model.QuickReplyService)
	}

	var items []bizQuickReply
	loadItems := func() {
		if qrSvc != nil {
			synced := qrSvc.QuickReplies()
			items = make([]bizQuickReply, 0, len(synced))
			for _, q := range synced {
				items = append(items, bizQuickReply{Shortcut: q.Shortcut, Message: q.Message})
			}
			return
		}
		items = loadBizQuickReplies()
	}
	loadItems()

	addCard := gtk.NewBox(gtk.OrientationVertical, 10)
	addCard.AddCSSClass("biz-card")

	addTitle := gtk.NewLabel(i18n.T("Add quick reply"))
	addTitle.AddCSSClass("biz-card-title")
	addTitle.SetXAlign(0)
	addCard.Append(addTitle)

	shortcutEntry := gtk.NewEntry()
	shortcutEntry.AddCSSClass("biz-entry")
	shortcutEntry.SetPlaceholderText(i18n.T("Shortcut (e.g. thanks)"))
	addCard.Append(shortcutEntry)

	msgEntry := gtk.NewEntry()
	msgEntry.AddCSSClass("biz-entry")
	msgEntry.SetPlaceholderText(i18n.T("Message template"))
	addCard.Append(msgEntry)

	addActions := gtk.NewBox(gtk.OrientationHorizontal, 10)
	saveBtn := gtk.NewButtonWithLabel(i18n.T("Save reply"))
	saveBtn.AddCSSClass("biz-btn-primary")
	saveBtn.SetCursorFromName("pointer")
	addActions.Append(saveBtn)

	shortcutsBtn := gtk.NewButtonWithLabel(i18n.T("Keyboard shortcuts"))
	shortcutsBtn.AddCSSClass("biz-btn-secondary")
	shortcutsBtn.SetCursorFromName("pointer")
	shortcutsBtn.ConnectClicked(func() {
		if h == nil {
			return
		}
		if p := openSettings(h); p != nil {
			p.Select("shortcuts")
		}
	})
	addActions.Append(shortcutsBtn)
	msgEntry.ConnectActivate(func() { saveBtn.Emit("clicked") })
	addCard.Append(addActions)
	col.Append(addCard)

	listCard := gtk.NewBox(gtk.OrientationVertical, 10)
	listCard.AddCSSClass("biz-card")
	listTitle := gtk.NewLabel(i18n.T("Saved replies"))
	listTitle.AddCSSClass("biz-card-title")
	listTitle.SetXAlign(0)
	listCard.Append(listTitle)
	listBody := gtk.NewBox(gtk.OrientationVertical, 8)
	listCard.Append(listBody)
	col.Append(listCard)

	var render func()
	render = func() {
		for c := listBody.FirstChild(); c != nil; c = listBody.FirstChild() {
			releaseGoHandlers(c)
			listBody.Remove(c)
		}
		if len(items) == 0 {
			empty := gtk.NewLabel(i18n.T("No quick replies saved yet. Add a shortcut above to sync and reuse common answers quickly."))
			empty.AddCSSClass("biz-muted")
			empty.SetXAlign(0)
			empty.SetWrap(true)
			listBody.Append(empty)
			return
		}
		for i, qr := range items {
			idx := i
			it := qr
			row := gtk.NewBox(gtk.OrientationHorizontal, 12)
			row.AddCSSClass("biz-list-row")

			text := gtk.NewBox(gtk.OrientationVertical, 2)
			text.SetHExpand(true)
			sc := gtk.NewLabel("/" + it.Shortcut)
			sc.AddCSSClass("settings-row-title")
			sc.SetXAlign(0)
			text.Append(sc)
			body := gtk.NewLabel(it.Message)
			body.AddCSSClass("biz-muted")
			body.SetXAlign(0)
			body.SetWrap(true)
			text.Append(body)
			row.Append(text)

			copyBtn := gtk.NewButtonWithLabel(i18n.T("Copy"))
			copyBtn.AddCSSClass("biz-btn-secondary")
			copyBtn.SetVAlign(gtk.AlignCenter)
			copyBtn.SetCursorFromName("pointer")
			copyBtn.ConnectClicked(func() {
				gtk.BaseWidget(copyBtn).Clipboard().SetText(it.Message)
				if h != nil {
					h.Toast(i18n.Tf("Copied /%s to clipboard", it.Shortcut))
				}
			})
			row.Append(copyBtn)

			delBtn := gtk.NewButtonWithLabel(i18n.T("Delete"))
			delBtn.AddCSSClass("biz-btn-secondary")
			delBtn.SetVAlign(gtk.AlignCenter)
			delBtn.SetCursorFromName("pointer")
			delBtn.ConnectClicked(func() {
				scName := it.Shortcut
				confirmDelete := func() {
					if qrSvc != nil {
						bizAsyncCall(h, func(ctx context.Context) error {
							return qrSvc.DeleteQuickReply(ctx, scName)
						}, func(err error) {
							if err != nil {
								h.Toast(i18n.Tf("Couldn't delete /%s: %v", scName, err))
								return
							}
							loadItems()
							render()
							h.Toast(i18n.Tf("Deleted /%s", scName))
						})
						return
					}
					items = append(items[:idx], items[idx+1:]...)
					_ = saveBizQuickReplies(items)
					render()
				}
				if h != nil && h.u != nil {
					showConfirm(h, confirmSpec{
						Title:       i18n.Tf("Delete /%s?", scName),
						Body:        i18n.T("This removes the quick reply everywhere it is synced."),
						Confirm:     i18n.T("Delete"),
						Danger:      true,
						SafeDefault: true,
					}, func(ok, _ bool) {
						if ok {
							confirmDelete()
						}
					})
				} else {
					confirmDelete()
				}
			})
			row.Append(delBtn)

			listBody.Append(row)
		}
	}

	saveBtn.ConnectClicked(func() {
		sc := strings.TrimSpace(strings.TrimPrefix(shortcutEntry.Text(), "/"))
		msg := strings.TrimSpace(msgEntry.Text())
		if sc == "" || msg == "" {
			if h != nil {
				h.Toast(i18n.T("Enter both a shortcut and a message template."))
			}
			return
		}
		if qrSvc != nil {
			saveBtn.SetSensitive(false)
			bizAsyncCall(h, func(ctx context.Context) error {
				return qrSvc.SaveQuickReply(ctx, model.QuickReply{Shortcut: sc, Message: msg})
			}, func(err error) {
				saveBtn.SetSensitive(true)
				if err != nil {
					h.Toast(i18n.Tf("Couldn't save /%s: %v", sc, err))
					return
				}
				shortcutEntry.SetText("")
				msgEntry.SetText("")
				loadItems()
				render()
				h.Toast(i18n.Tf("Saved /%s", sc))
			})
			return
		}
		items = append(items, bizQuickReply{Shortcut: sc, Message: msg})
		if err := saveBizQuickReplies(items); err != nil {
			if h != nil {
				h.Toast(i18n.Tf("Couldn't save quick reply: %v", err))
			}
			return
		}
		shortcutEntry.SetText("")
		msgEntry.SetText("")
		render()
		if h != nil {
			h.Toast(i18n.Tf("Saved /%s", sc))
		}
	})

	render()
	return scroll
}

// newBizListsPage is backed by model.ChatFolderEditor (WhatsApp appstate
// WAPatchRegular) allowing users to create, rename, and delete real lists.
func newBizListsPage(h *Host) gtk.Widgetter {
	scroll, col := newBizPageShell(
		"biz-lists-page",
		i18n.T("Lists"),
		i18n.T("Manage people and groups"),
	)

	var editor model.ChatFolderEditor
	var reader interface{ ChatFolders() model.ChatFolders }
	if h != nil {
		editor, _ = h.Backend().(model.ChatFolderEditor)
		reader, _ = h.Backend().(interface{ ChatFolders() model.ChatFolders })
	}

	// Create list card (when backend supports editing).
	if editor != nil {
		createCard := gtk.NewBox(gtk.OrientationVertical, 10)
		createCard.AddCSSClass("biz-card")

		cTitle := gtk.NewLabel(i18n.T("Create a new list"))
		cTitle.AddCSSClass("biz-card-title")
		cTitle.SetXAlign(0)
		createCard.Append(cTitle)

		createRow := gtk.NewBox(gtk.OrientationHorizontal, 10)
		nameEntry := gtk.NewEntry()
		nameEntry.AddCSSClass("biz-entry")
		nameEntry.SetPlaceholderText(i18n.T("List name (e.g. Customers, Leads)"))
		nameEntry.SetHExpand(true)
		createRow.Append(nameEntry)

		createBtn := gtk.NewButtonWithLabel(i18n.T("Create list"))
		createBtn.AddCSSClass("biz-btn-primary")
		createBtn.SetCursorFromName("pointer")
		createRow.Append(createBtn)
		createCard.Append(createRow)
		col.Append(createCard)

		// Populated below via renderLists.
		var renderLists func()
		createBtn.ConnectClicked(func() {
			name := strings.TrimSpace(nameEntry.Text())
			if name == "" {
				if h != nil {
					h.Toast(i18n.T("Enter a list name."))
				}
				return
			}
			createBtn.SetSensitive(false)
			bizAsyncCall(h, func(ctx context.Context) error {
				_, err := editor.CreateChatFolder(ctx, name)
				return err
			}, func(err error) {
				createBtn.SetSensitive(true)
				if err != nil {
					h.Toast(i18n.Tf("Couldn't create list: %v", err))
					return
				}
				nameEntry.SetText("")
				if renderLists != nil {
					renderLists()
				}
				h.Toast(i18n.Tf("Created list “%s”", name))
			})
		})
		nameEntry.ConnectActivate(func() { createBtn.Emit("clicked") })

		listCard := gtk.NewBox(gtk.OrientationVertical, 10)
		listCard.AddCSSClass("biz-card")
		heading := gtk.NewLabel(i18n.T("Your lists"))
		heading.AddCSSClass("biz-card-title")
		heading.SetXAlign(0)
		listCard.Append(heading)
		listBody := gtk.NewBox(gtk.OrientationVertical, 8)
		listCard.Append(listBody)
		col.Append(listCard)

		renderLists = func() {
			for c := listBody.FirstChild(); c != nil; c = listBody.FirstChild() {
				releaseGoHandlers(c)
				listBody.Remove(c)
			}
			var custom []model.ChatFolder
			if reader != nil {
				custom = reader.ChatFolders().Custom
			}
			heading.SetText(i18n.Tf("Your lists (%d)", len(custom)))
			if len(custom) == 0 {
				empty := gtk.NewLabel(i18n.T("No custom lists yet. Create one above to organise chats and filter them at the top of your chat list."))
				empty.AddCSSClass("biz-muted")
				empty.SetXAlign(0)
				empty.SetWrap(true)
				listBody.Append(empty)
				return
			}
			for _, f := range custom {
				folder := f
				row := gtk.NewBox(gtk.OrientationHorizontal, 10)
				row.AddCSSClass("biz-list-row")

				row.Append(newIcon(iconSettingsChat, 18, "biz-muted-icon"))

				nameLbl := gtk.NewLabel(folder.Name)
				nameLbl.AddCSSClass("settings-row-title")
				nameLbl.SetXAlign(0)
				nameLbl.SetHExpand(true)
				nameLbl.SetEllipsize(pango.EllipsizeEnd)
				row.Append(nameLbl)

				countLbl := gtk.NewLabel(i18n.Tf("%d chats", len(folder.Chats)))
				countLbl.AddCSSClass("settings-row-desc")
				row.Append(countLbl)

				renameBtn := gtk.NewButtonWithLabel(i18n.T("Rename"))
				renameBtn.AddCSSClass("biz-btn-secondary")
				renameBtn.SetCursorFromName("pointer")
				renameBtn.ConnectClicked(func() {
					pop := gtk.NewPopover()
					pop.SetParent(renameBtn)
					box := gtk.NewBox(gtk.OrientationVertical, 8)
					box.SetMarginTop(10)
					box.SetMarginBottom(10)
					box.SetMarginStart(10)
					box.SetMarginEnd(10)
					reEntry := gtk.NewEntry()
					reEntry.AddCSSClass("biz-entry")
					reEntry.SetText(folder.Name)
					box.Append(reEntry)
					saveBtn := gtk.NewButtonWithLabel(i18n.T("Save"))
					reEntry.ConnectActivate(func() { saveBtn.Emit("clicked") })
					saveBtn.AddCSSClass("biz-btn-primary")
					saveBtn.ConnectClicked(func() {
						newName := strings.TrimSpace(reEntry.Text())
						if newName == "" {
							return
						}
						pop.Popdown()
						bizAsyncCall(h, func(ctx context.Context) error {
							return editor.RenameChatFolder(ctx, folder.ID, newName)
						}, func(err error) {
							if err != nil {
								h.Toast(i18n.Tf("Couldn't rename list: %v", err))
								return
							}
							renderLists()
						})
					})
					box.Append(saveBtn)
					pop.SetChild(box)
					pop.Popup()
				})
				row.Append(renameBtn)

				delBtn := gtk.NewButtonWithLabel(i18n.T("Delete"))
				delBtn.AddCSSClass("biz-btn-secondary")
				delBtn.SetCursorFromName("pointer")
				delBtn.ConnectClicked(func() {
					doDelete := func() {
						bizAsyncCall(h, func(ctx context.Context) error {
							return editor.DeleteChatFolder(ctx, folder.ID)
						}, func(err error) {
							if err != nil {
								h.Toast(i18n.Tf("Couldn't delete list: %v", err))
								return
							}
							renderLists()
							h.Toast(i18n.Tf("Deleted list “%s”", folder.Name))
						})
					}
					if h != nil && h.u != nil {
						showConfirm(h, confirmSpec{
							Title:       i18n.Tf("Delete list “%s”?", folder.Name),
							Body:        i18n.T("Chats in this list will no longer be grouped. This cannot be undone."),
							Confirm:     i18n.T("Delete"),
							Danger:      true,
							SafeDefault: true,
						}, func(ok, _ bool) {
							if ok {
								doDelete()
							}
						})
					} else {
						doDelete()
					}
				})
				row.Append(delBtn)

				listBody.Append(row)
			}
		}
		renderLists()
	}

	col.Append(newBizLinkCard(
		iconSettingsChat,
		i18n.T("Filter chats by list"),
		i18n.T("Switch back to Chats to view your All, Unread, Favourites, Groups, and custom list filters."),
		i18n.T("Go to Chats"),
		func() {
			if h != nil {
				h.ShowTab(tabChats)
			}
		},
	))

	return scroll
}

// newBizAudiencePage lets the user pick a CSV or VCF file and previews the
// parsed recipient count.
func newBizAudiencePage(h *Host) gtk.Widgetter {
	scroll, col := newBizPageShell(
		"biz-audience-page",
		i18n.T("Broadcast audience"),
		i18n.T("Upload a list of broadcast recipients"),
	)

	card := gtk.NewBox(gtk.OrientationVertical, 14)
	card.AddCSSClass("biz-card")
	card.AddCSSClass("biz-audience-card")

	hero := gtk.NewBox(gtk.OrientationHorizontal, 0)
	hero.AddCSSClass("biz-empty-icon")
	hero.SetHAlign(gtk.AlignCenter)
	hero.Append(newIcon(iconSettingsAccount, 28, "biz-hero-svg"))
	card.Append(hero)

	hTitle := gtk.NewLabel(i18n.T("Import a CSV or VCF contact list"))
	hTitle.AddCSSClass("settings-row-title")
	hTitle.SetJustify(gtk.JustifyCenter)
	hTitle.SetWrap(true)
	card.Append(hTitle)

	hDesc := gtk.NewLabel(i18n.T("Preview how many recipients are in your file before creating a broadcast on WhatsApp Business. Files are read locally on your computer and are not uploaded."))
	hDesc.AddCSSClass("settings-row-desc")
	hDesc.SetJustify(gtk.JustifyCenter)
	hDesc.SetWrap(true)
	hDesc.SetMaxWidthChars(56)
	card.Append(hDesc)

	pickBtn := gtk.NewButtonWithLabel(i18n.T("Choose CSV or VCF file"))
	pickBtn.AddCSSClass("biz-btn-primary")
	pickBtn.SetHAlign(gtk.AlignCenter)
	pickBtn.SetCursorFromName("pointer")
	card.Append(pickBtn)

	resultBox := gtk.NewBox(gtk.OrientationVertical, 6)
	resultBox.AddCSSClass("biz-audience-result")
	resultBox.SetVisible(false)

	resultTitle := gtk.NewLabel("")
	resultTitle.AddCSSClass("settings-row-title")
	resultTitle.SetXAlign(0)
	resultTitle.SetWrap(true)
	resultBox.Append(resultTitle)

	resultDetail := gtk.NewLabel("")
	resultDetail.AddCSSClass("settings-row-desc")
	resultDetail.SetXAlign(0)
	resultDetail.SetWrap(true)
	mouseSelectable(resultDetail)
	resultBox.Append(resultDetail)

	card.Append(resultBox)
	col.Append(card)

	pickBtn.ConnectClicked(func() {
		chooseBizAudienceFile(h, func(path string) {
			if path == "" {
				return
			}
			go func() {
				count, samples, err := parseBroadcastAudience(path)
				h.Context().Post(func() {
					if err != nil {
						resultTitle.SetText(i18n.T("Couldn't read contact file"))
						resultDetail.SetText(i18n.T("The contact file could not be read."))
						resultBox.SetVisible(true)
						return
					}
					name := filepath.Base(path)
					resultTitle.SetText(i18n.Tf("%s — %d contacts found", name, count))
					if len(samples) > 0 {
						resultDetail.SetText(i18n.Tf("Preview: %s", strings.Join(samples, ", ")))
					} else if count == 0 {
						resultDetail.SetText(i18n.T("No contact entries were detected in this file."))
					} else {
						resultDetail.SetText(i18n.T("Contacts parsed locally. Create your broadcast on WhatsApp Business to send."))
					}
					resultBox.SetVisible(true)
				})
			}()
		})
	})

	col.Append(newBizInfoCard(
		iconSettingsLock,
		i18n.T("Local preview only"),
		i18n.T("CSV files should have one contact per row (optional header row). VCF files count each BEGIN:VCARD entry."),
	))

	return scroll
}

func chooseBizAudienceFile(h *Host, cb func(path string)) {
	d := gtk.NewFileDialog()
	d.SetModal(true)
	d.SetTitle(i18n.T("Choose CSV or VCF file"))

	f := gtk.NewFileFilter()
	f.SetName(i18n.T("Contact lists (*.csv, *.vcf)"))
	f.AddPattern("*.csv")
	f.AddPattern("*.vcf")
	f.AddMIMEType("text/csv")
	f.AddMIMEType("text/vcard")
	f.AddMIMEType("text/x-vcard")
	store := gio.NewListStore(gtk.GTypeFileFilter)
	store.Append(f.Object)
	d.SetFilters(store)
	d.SetDefaultFilter(f)

	var parent *gtk.Window
	if h != nil {
		parent = h.Window()
	}
	d.OpenMultiple(context.Background(), parent, func(res gio.AsyncResulter) {
		list, err := d.OpenMultipleFinish(res)
		if err != nil || list == nil || list.NItems() == 0 {
			cb("")
			return
		}
		obj := list.Item(0)
		if obj == nil {
			cb("")
			return
		}
		gf := &gio.File{Object: obj}
		cb(gf.Path())
	})
}

// bizAudienceMaxBytes caps the contact file read so a huge local file
// cannot exhaust memory on the parsing goroutine.
const bizAudienceMaxBytes = 32 << 20

// readCappedFile reads at most limit bytes; a file larger than that is
// an error rather than an unbounded allocation.
func readCappedFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("contact file is too large")
	}
	return data, nil
}

// parseBroadcastAudience reads a CSV or VCF file locally and returns the
// number of contacts detected plus a small list of sample labels/numbers.
func parseBroadcastAudience(path string) (int, []string, error) {
	data, err := readCappedFile(path, bizAudienceMaxBytes)
	if err != nil {
		return 0, nil, err
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".vcf" || bytes.Contains(bytes.ToUpper(data), []byte("BEGIN:VCARD")) {
		count := 0
		var samples []string
		sc := bufio.NewScanner(bytes.NewReader(data))
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			upper := strings.ToUpper(line)
			if upper == "BEGIN:VCARD" {
				count++
			} else if strings.HasPrefix(upper, "FN:") && len(samples) < bizAudienceMaxShown {
				name := strings.TrimSpace(line[3:])
				if name != "" {
					samples = append(samples, name)
				}
			}
		}
		return count, samples, sc.Err()
	}

	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	rows, err := r.ReadAll()
	if err != nil {
		return 0, nil, err
	}
	count := 0
	var samples []string
	for i, rec := range rows {
		joined := strings.TrimSpace(strings.Join(rec, ""))
		if joined == "" {
			continue
		}
		if i == 0 && looksLikeCSVHeader(rec) {
			continue
		}
		count++
		if len(samples) < bizAudienceMaxShown {
			first := strings.TrimSpace(rec[0])
			if first != "" {
				samples = append(samples, first)
			}
		}
	}
	return count, samples, nil
}

func looksLikeCSVHeader(rec []string) bool {
	if len(rec) == 0 {
		return false
	}
	first := strings.ToLower(strings.TrimSpace(rec[0]))
	for _, h := range []string{"name", "phone", "number", "mobile", "contact", "email", "first name"} {
		if first == h || strings.Contains(first, h) {
			return true
		}
	}
	return false
}

// newBizHelpPage builds the Business help centre screen with links to WhatsApp
// Business documentation and the app's Settings → Help screen.
func newBizHelpPage(h *Host) gtk.Widgetter {
	scroll, col := newBizPageShell(
		"biz-help-page",
		i18n.T("Business help centre"),
		i18n.T("Get help, contact us"),
	)

	col.Append(newBizLinkCard(
		iconSettingsHelp,
		i18n.T("WhatsApp Help Centre"),
		i18n.T("Browse FAQs about WhatsApp Business tools, broadcasts, and catalogues."),
		i18n.T("Open"),
		func() { openLinkFn(bizHelpCentreURL) },
	))

	col.Append(newBizLinkCard(
		iconSettingsGear,
		i18n.T("WhatsApp Business guides"),
		i18n.T("Learn how to grow your business account, ads, and AI agent."),
		i18n.T("Visit"),
		func() { openLinkFn(bizHelpBusinessURL) },
	))

	col.Append(newBizLinkCard(
		iconSettingsChat,
		i18n.T("Contact WhatsApp support"),
		i18n.T("Reach out to WhatsApp Business support directly in your browser."),
		i18n.T("Contact"),
		func() { openLinkFn(bizHelpSupportURL) },
	))

	col.Append(newBizLinkCard(
		iconSettingsDots,
		i18n.T("App help & feedback"),
		i18n.T("View Whats4Linux version info, report a problem, or check the privacy policy."),
		i18n.T("Open Settings"),
		func() {
			if h == nil {
				return
			}
			if p := openSettings(h); p != nil {
				p.Select("help")
			}
		},
	))

	note := gtk.NewLabel(i18n.T("External links open in your default web browser."))
	note.AddCSSClass("biz-muted")
	note.SetXAlign(0)
	note.SetWrap(true)
	col.Append(note)

	return scroll
}

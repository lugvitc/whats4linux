package gtkui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

type stickerFilter int

// A rounded sticker with the bottom-right corner peeled up.
var iconPickerSticker = iconDef{24, "M8 2h8a6 6 0 0 1 6 6v5a4 4 0 0 1-1.17 2.83l-5 5A4 4 0 0 1 13 22H8a6 6 0 0 1-6-6V8a6 6 0 0 1 6-6zM8 4a4 4 0 0 0-4 4v8a4 4 0 0 0 4 4h4v-3a5 5 0 0 1 5-5h3V8a4 4 0 0 0-4-4zM14 17v2.17L19.17 14H17a3 3 0 0 0-3 3z"}

const (
	stickersAll stickerFilter = iota
	stickersRecent
	stickersFavorites
)

// Only the current page owns preview widgets, loader tickets and downloads.
type stickerTray struct {
	owner                       *emojiButton
	lib                         model.StickerLibrary
	root, panel, tabs           *gtk.Box
	pages, empty                *gtk.Box
	emoji, stickers, prev, next *gtk.Button
	filters                     [3]*gtk.Button
	grid                        *gtk.Grid
	status, counter             *gtk.Label
	all                         []model.Sticker
	tiles                       []*stickerTile
	filter                      stickerFilter
	page, cols                  int
	cancel                      context.CancelFunc
}

type stickerTile struct {
	st         model.Sticker
	send, star *gtk.Button
	picture    *gtk.Picture
	path       string
	cancel     func()
}

func pickerButton(class, label string, click func()) *gtk.Button {
	b := gtk.NewButtonWithLabel(label)
	b.AddCSSClass("flat")
	b.AddCSSClass(class)
	b.ConnectClicked(click)
	return b
}

func pickerMode(icon iconDef, label string, click func()) *gtk.Button {
	b := pickerButton("folder-chip", "", click)
	b.AddCSSClass("picker-mode")
	line := gtk.NewBox(gtk.OrientationHorizontal, 7)
	line.SetHAlign(gtk.AlignCenter)
	line.Append(newIcon(icon, 20, ""))
	line.Append(gtk.NewLabel(label))
	b.SetChild(line)
	setAccessibleLabel(b, label)
	return b
}

func newStickerTray(owner *emojiButton, lib model.StickerLibrary) *stickerTray {
	t := &stickerTray{owner: owner, lib: lib}
	t.root = gtk.NewBox(gtk.OrientationVertical, 0)
	t.root.AddCSSClass("picker-shell")
	t.tabs = gtk.NewBox(gtk.OrientationHorizontal, 0)
	t.tabs.AddCSSClass("picker-tabs")
	modes := gtk.NewBox(gtk.OrientationHorizontal, 8)
	modes.SetHExpand(true)
	modes.SetHAlign(gtk.AlignCenter)
	modes.SetHomogeneous(true)
	t.emoji = pickerMode(iconChatEmoji, i18n.T("Emoji"), func() { t.selectTab(false) })
	t.stickers = pickerMode(iconPickerSticker, i18n.T("Stickers"), func() { t.selectTab(true) })
	modes.Append(t.emoji)
	modes.Append(t.stickers)
	t.tabs.Append(modes)
	t.panel = gtk.NewBox(gtk.OrientationVertical, 0)
	t.panel.AddCSSClass("sticker-tray")
	t.panel.SetVisible(false)
	bar := gtk.NewBox(gtk.OrientationHorizontal, 6)
	bar.AddCSSClass("sticker-tools")
	for i, label := range []string{i18n.T("All"), i18n.T("Recent"), i18n.T("Favorites")} {
		t.filters[i] = pickerButton("folder-chip", label, func() {
			t.filter = stickerFilter(i)
			t.page = 0
			t.render()
		})
		bar.Append(t.filters[i])
	}
	space := gtk.NewBox(gtk.OrientationHorizontal, 0)
	space.SetHExpand(true)
	bar.Append(space)
	add := pickerButton("picker-tab", "", func() {
		h, id := owner.h, owner.chatID
		owner.close()
		attachPick(h, id, false)
	})
	add.SetChild(newIcon(iconEmojiMore, 20, ""))
	add.AddCSSClass("sticker-add")
	add.SetTooltipText(i18n.T("Choose a WebP image and select Send as sticker"))
	setAccessibleLabel(add, i18n.T("Add sticker from file"))
	bar.Append(add)
	t.panel.Append(bar)
	t.grid = gtk.NewGrid()
	t.grid.SetColumnHomogeneous(true)
	t.grid.SetRowHomogeneous(true)
	t.grid.SetVExpand(true)
	t.grid.SetColumnSpacing(4)
	t.grid.SetRowSpacing(4)
	t.grid.SetMarginStart(8)
	t.grid.SetMarginEnd(8)
	t.panel.Append(t.grid)
	t.status = gtk.NewLabel("")
	t.status.AddCSSClass("sticker-status")
	t.status.SetMaxWidthChars(30)
	t.status.SetWrap(true)
	t.status.SetJustify(gtk.JustifyCenter)
	t.empty = gtk.NewBox(gtk.OrientationVertical, 12)
	t.empty.AddCSSClass("sticker-empty")
	t.empty.SetVExpand(true)
	t.empty.SetVAlign(gtk.AlignCenter)
	t.empty.Append(newIcon(iconPickerSticker, 42, ""))
	t.empty.Append(t.status)
	t.panel.Append(t.empty)
	t.pages = gtk.NewBox(gtk.OrientationHorizontal, 10)
	t.pages.AddCSSClass("sticker-pages")
	t.pages.SetHAlign(gtk.AlignCenter)
	t.prev = pickerButton("picker-tab", "", func() {
		if t.page > 0 {
			t.page--
			t.render()
		}
	})
	t.next = pickerButton("picker-tab", "", func() { t.page++; t.render() })
	t.prev.SetChild(newIcon(iconLightboxPrev, 20, ""))
	t.next.SetChild(newIcon(iconLightboxNext, 20, ""))
	t.prev.SetTooltipText(i18n.T("Previous sticker page"))
	setAccessibleLabel(t.prev, t.prev.TooltipText())
	t.next.SetTooltipText(i18n.T("Next sticker page"))
	setAccessibleLabel(t.next, t.next.TooltipText())
	t.counter = gtk.NewLabel("")
	t.pages.Append(t.prev)
	t.pages.Append(t.counter)
	t.pages.Append(t.next)
	t.panel.Append(t.pages)
	t.root.Append(owner.tray.Root())
	t.root.Append(t.panel)
	t.root.Append(t.tabs)
	return t
}

func (t *stickerTray) prepare(width int) {
	t.panel.SetSizeRequest(width, emojiTrayHeight)
	setClass(&t.root.Widget, "compact", width < 340)
	t.cols = max(2, (width-16)/78)
	enabled := attachMenuVisible(t.owner.h, t.owner.chatID)
	t.tabs.SetVisible(enabled)
	t.selectTab(enabled && t.panel.Visible())
}

func (t *stickerTray) selectTab(stickers bool) {
	t.stop()
	t.owner.tray.root.SetVisible(!stickers)
	t.panel.SetVisible(stickers)
	setClass(&t.emoji.Widget, "active", !stickers)
	setClass(&t.stickers.Widget, "active", stickers)
	if !stickers {
		return
	}
	for _, filter := range t.filters {
		filter.SetSensitive(false)
	}
	t.message(i18n.T("Loading stickers…"))
	ctx, cancel := context.WithCancel(ctxOf(t.owner.h.Context()))
	t.cancel = cancel
	post := hostPost(t.owner.h)
	go func() {
		all, err := t.lib.Stickers(ctx)
		post(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				t.message(i18n.T("Could not load stickers"))
				return
			}
			for _, filter := range t.filters {
				filter.SetSensitive(true)
			}
			t.all = all
			t.render()
		})
	}()
}

func (t *stickerTray) clearPage() {
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	for _, tile := range t.tiles {
		if tile.cancel != nil {
			tile.cancel()
		}
	}
	t.tiles = nil
	for child := t.grid.FirstChild(); child != nil; child = t.grid.FirstChild() {
		t.grid.Remove(child)
		releaseGoHandlers(child)
	}
}

func (t *stickerTray) stop() {
	t.clearPage()
	t.all = nil
}

func (t *stickerTray) message(text string) {
	t.status.SetText(text)
	t.empty.SetVisible(true)
	t.grid.SetVisible(false)
	t.pages.SetVisible(false)
}

func (t *stickerTray) render() {
	t.clearPage()
	for i, b := range t.filters {
		setClass(&b.Widget, "active", stickerFilter(i) == t.filter)
	}
	filtered := make([]model.Sticker, 0, len(t.all))
	for _, s := range t.all {
		if t.filter == stickersRecent && s.LastSent == 0 || t.filter == stickersFavorites && !s.Favorite {
			continue
		}
		filtered = append(filtered, s)
	}
	if t.filter == stickersRecent {
		slices.SortStableFunc(filtered, func(a, b model.Sticker) int { return cmp.Compare(b.LastSent, a.LastSent) })
	}
	if len(filtered) == 0 {
		switch t.filter {
		case stickersRecent:
			t.message(i18n.T("Stickers you send will appear here"))
		case stickersFavorites:
			t.message(i18n.T("Star a sticker to save it here"))
		default:
			t.message(i18n.T("No stickers yet. Use + to choose a WebP image."))
		}
		return
	}
	t.empty.SetVisible(false)
	t.grid.SetVisible(true)
	size := t.cols * 3
	pages := (len(filtered) + size - 1) / size
	t.pages.SetVisible(pages > 1)
	t.page = min(t.page, pages-1)
	t.prev.SetSensitive(t.page > 0)
	t.next.SetSensitive(t.page+1 < pages)
	t.counter.SetText(fmt.Sprintf("%d / %d", t.page+1, pages))
	start := t.page * size
	ctx, cancel := context.WithCancel(ctxOf(t.owner.h.Context()))
	t.cancel = cancel
	for i, st := range filtered[start:min(start+size, len(filtered))] {
		t.addTile(ctx, st, i)
	}
	// Reserve the remaining cells on short pages so the last sticker
	// keeps the same size as on a full page.
	for i := len(t.tiles); i < size; i++ {
		t.grid.Attach(gtk.NewBox(gtk.OrientationHorizontal, 0), i%t.cols, i/t.cols, 1, 1)
	}
	// Bound network work even when most files aren't in the local cache.
	tiles := t.tiles
	post := hostPost(t.owner.h)
	workers := min(3, len(tiles))
	for worker := range workers {
		go func() {
			for i := worker; i < len(tiles) && ctx.Err() == nil; i += workers {
				tile := tiles[i]
				request, done := context.WithTimeout(ctx, 15*time.Second)
				path, err := t.lib.StickerPath(request, tile.st.ID)
				done()
				post(func() {
					if ctx.Err() != nil {
						return
					}
					if err != nil || path == "" {
						tile.failed()
						return
					}
					r := imageRequest{Path: path, W: 64, H: 64, Scale: max(1, t.grid.ScaleFactor()), Fit: fitContain}
					tile.cancel = mediaLoaderFor(t.owner.h).Load(r, func(img cachedTexture, err error) {
						if ctx.Err() != nil {
							return
						}
						if err != nil || img.Tex == nil {
							tile.failed()
							return
						}
						tile.picture.SetPaintable(texPaintable(img.Tex))
						tile.path = path
						tile.send.SetLabel("")
						tile.send.SetSensitive(true)
					})
				})
			}
		}()
	}
}

func (t *stickerTray) addTile(ctx context.Context, st model.Sticker, i int) {
	tile := &stickerTile{st: st, picture: gtk.NewPicture()}
	tile.picture.SetCanShrink(true)
	tile.picture.SetContentFit(gtk.ContentFitContain)
	tile.picture.SetCanTarget(false)
	tile.picture.AddCSSClass("sticker-preview")
	tile.send = pickerButton("picker-tab", "…", func() {
		if ctx.Err() == nil && tile.path != "" {
			t.send(tile.path)
		}
	})
	tile.send.AddCSSClass("sticker-tile")
	tile.send.SetSensitive(false)
	setAccessibleLabel(tile.send, i18n.Tf("Send sticker %d", i+1))
	tile.star = pickerButton("picker-tab", "", func() {
		if ctx.Err() != nil {
			return
		}
		tile.star.SetSensitive(false)
		h := t.owner.h
		post := hostPost(h)
		parent := ctxOf(h.Context())
		go func() {
			err := t.lib.SetStickerFavorite(parent, st.ID, !st.Favorite)
			post(func() {
				if ctx.Err() != nil {
					return
				}
				tile.star.SetSensitive(true)
				if err != nil {
					h.Toast(i18n.T("Could not update favorite sticker"))
					return
				}
				for j := range t.all {
					if t.all[j].ID == st.ID {
						t.all[j].Favorite = !st.Favorite
						break
					}
				}
				t.render()
			})
		}()
	})
	tile.star.SetHAlign(gtk.AlignEnd)
	tile.star.SetVAlign(gtk.AlignStart)
	tile.star.AddCSSClass("sticker-star")
	if st.Favorite {
		tile.star.SetChild(newIcon(iconMsgStar, 16, ""))
		tile.star.SetTooltipText(i18n.T("Remove from desktop favorites"))
		tile.star.AddCSSClass("active")
	} else {
		tile.star.SetChild(newIcon(iconMsgUnstar, 16, ""))
		tile.star.SetTooltipText(i18n.T("Add to desktop favorites"))
	}
	setAccessibleLabel(tile.star, tile.star.TooltipText())
	wrap := gtk.NewOverlay()
	wrap.AddCSSClass("sticker-cell")
	wrap.SetChild(tile.send)
	// Let the grid size each cell. A loaded image's aspect ratio must
	// never resize the popover or move the button under the pointer.
	wrap.AddOverlay(tile.picture)
	wrap.AddOverlay(tile.star)
	t.grid.Attach(wrap, i%t.cols, i/t.cols, 1, 1)
	t.tiles = append(t.tiles, tile)
}

func (tile *stickerTile) failed() {
	tile.send.AddCSSClass("sticker-unavailable")
	tile.send.SetChild(gtk.NewImageFromIconName("image-missing-symbolic"))
	setAccessibleLabel(tile.send, i18n.T("Sticker unavailable"))
	tile.send.SetTooltipText(i18n.T("Sticker unavailable"))
}

func (t *stickerTray) send(path string) {
	b := t.owner
	h, id := b.h, b.chatID
	v, c := h.chat, attachCtlOf(h)
	if v == nil || id == "" || v.ChatID() != id || c == nil || !c.CanStage(id) || !attachMenuVisible(h, id) || !v.input.view.Editable() {
		return
	}
	opts := v.sendOptionsOf(id)
	b.close()
	it := stagedItem{Name: i18n.T("Sticker"), Att: model.Attachment{Kind: model.KindSticker, Mime: "image/webp", Path: path}}
	v.ctl.queueUploads(c, []batchFile{{item: it}}, opts)
	if !opts.IsZero() {
		for _, source := range v.input.acc.sources {
			source.Sent(id)
		}
	}
}

package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// A content slot discriminator only. The actual messages keep their own
// kinds, IDs, download controls, viewer actions and context menus.
const kindAlbum model.MessageKind = -2

type albumPart struct {
	root  *gtk.Box
	tiles []BubblePart
	sizes [][2]int
}

func newAlbumPart(*Host) BubblePart {
	return &albumPart{root: gtk.NewBox(gtk.OrientationVertical, 3)}
}
func (a *albumPart) Root() gtk.Widgetter { return a.root }

// Pairs stack two wide tiles. Three items have a wide tile over two squares. Longer albums
// use rows of two or three, with no empty cells.
func albumColumns(n int) []int {
	if n < 2 {
		return nil
	}
	switch n {
	case 2:
		return []int{1, 1}
	case 3:
		return []int{1, 2}
	case 4:
		return []int{2, 2}
	}
	var cols []int
	for n > 0 {
		c := 3
		if n%3 != 0 {
			c = 2
		}
		cols = append(cols, c)
		n -= c
	}
	return cols
}

func (a *albumPart) Bind(b BubbleBinding) bool {
	if len(b.Album) < 2 {
		return false
	}
	const width = view.MediaMaxW
	setDesignWidth(a.root, width) // the tiles get narrower together in a narrow chat
	for _, cols := range albumColumns(len(b.Album)) {
		row := gtk.NewBox(gtk.OrientationHorizontal, 3)
		a.root.Append(row)
		w := (width - 3*(cols-1)) / cols
		h := min(w, 180)
		if len(b.Album) == 2 {
			h = width / 2
		}
		for col := 0; col < cols; col++ {
			item := b.Album[len(a.tiles)]
			var tile BubblePart
			if item.Kind == model.KindImage {
				tile = newImagePart(b.Host)
			} else {
				tile = newVideoPart(b.Host)
			}
			a.tiles = append(a.tiles, tile)
			row.Append(tile.Root())
			size := [2]int{w, h}
			if col == cols-1 {
				size[0] = width - (w+3)*col
			}
			a.sizes = append(a.sizes, size)
			a.bindTile(b, len(a.tiles)-1)
		}
	}
	return true
}

func (a *albumPart) bindTile(b BubbleBinding, i int) {
	b.Msg, b.Album = b.Album[i], nil
	b.tileW, b.tileH = a.sizes[i][0], a.sizes[i][1]
	a.tiles[i].Bind(b)
}

// Keep decoded textures and active transfers for unaffected tiles. Receipt
// changes only affect the common footer, never the tile itself.
func (a *albumPart) update(old, b BubbleBinding) bool {
	if len(b.Album) < 2 || len(b.Album) != len(a.tiles) || len(old.Album) != len(a.tiles) ||
		old.Host != b.Host || old.Chat.ID != b.Chat.ID || old.Dark != b.Dark {
		return false
	}
	for i, m := range b.Album {
		if stableID(b.Host, m.ID) != stableID(b.Host, old.Album[i].ID) || m.Kind != old.Album[i].Kind {
			return false
		}
	}
	for i, m := range b.Album {
		m.Status = old.Album[i].Status
		if !timelineMsgEqual(m, old.Album[i]) {
			a.bindTile(b, i)
		}
	}
	return true
}

func (a *albumPart) Unbind() {
	for _, tile := range a.tiles {
		tile.Unbind()
	}
	a.tiles = nil
	a.sizes = nil
	for row := a.root.FirstChild(); row != nil; row = a.root.FirstChild() {
		a.root.Remove(row)
		releaseGoHandlers(row)
	}
}

// albumItemAt maps a secondary click to the file under the pointer.
func (w *timelineRow) albumItemAt(x, y float64) *model.Message {
	if w.parts == nil || w.parts.last == nil || len(w.parts.last.Album) == 0 {
		return nil
	}
	slot := w.parts.slots[SlotContent]
	if slot == nil {
		return nil
	}
	a, _ := slot.parts["media.album"].(*albumPart)
	if a == nil {
		return nil
	}
	for i, tile := range a.tiles {
		u, v, ok := pointIn(w.bubble, tile.Root(), x, y)
		if ok && gtk.BaseWidget(tile.Root()).Contains(u, v) {
			return &w.parts.last.Album[i]
		}
	}
	return nil
}

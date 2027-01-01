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
	root   *gtk.Box
	tiles  []BubblePart
	sizes  [][2]int
	stamps []albumStamp
}

// Keep the time and receipt on their own file. A caption, a retry action
// or a three-column grid needs the full-width footer below the album.
func albumTileStamps(items []model.Message) bool {
	if len(items) > 4 {
		return false
	}
	for _, m := range items {
		if m.Text != "" || m.Starred || m.Edited || m.Status == model.StatusUnconfirmed {
			return false
		}
	}
	return true
}

type albumStamp struct {
	time   *gtk.Label
	ticks  *gtk.DrawingArea
	status model.MessageStatus
}

func (s *albumStamp) bind(meta *gtk.Box, m model.Message) {
	if s.time == nil {
		s.time = gtk.NewLabel("")
		s.time.AddCSSClass("bubble-meta")
		meta.Append(s.time)
	}
	s.time.SetText(view.MessageTime(m.At))
	if m.FromMe && s.ticks == nil {
		s.ticks = newStatusTicks(&s.status)
		s.ticks.SetMarginStart(3)
		meta.Append(s.ticks)
	}
	if s.ticks != nil {
		s.ticks.SetVisible(m.FromMe)
		s.status = m.Status
		setClass(&s.ticks.Widget, "read", m.Status == model.StatusRead || m.Status == model.StatusPlayed)
		s.ticks.QueueDraw()
	}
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
	width := view.MediaMaxW
	if b.mediaW > 0 {
		width = b.mediaW
	}
	if albumTileStamps(b.Album) {
		a.stamps = make([]albumStamp, len(b.Album))
	}
	setDesignWidth(a.root, width) // the tiles get narrower together in a narrow chat
	for _, cols := range albumColumns(len(b.Album)) {
		row := gtk.NewBox(gtk.OrientationHorizontal, 3)
		a.root.Append(row)
		w := (width - 3*(cols-1)) / cols
		h := min(w, 180*width/view.MediaMaxW)
		if len(b.Album) == 2 {
			h = width / 2
		} else if len(b.Album) == 4 {
			h = 168 * width / view.MediaMaxW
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
	a.updateStamp(i, b.Msg)
}

func (a *albumPart) updateStamp(i int, m model.Message) {
	if len(a.stamps) == 0 {
		return
	}
	switch tile := a.tiles[i].(type) {
	case *mediaPart:
		a.stamps[i].bind(tile.photoFooter(), m)
	case *videoPart:
		a.stamps[i].bind(tile.videoFooter(), m)
	}
}

// Keep decoded textures and active transfers for unaffected tiles. Receipt
// changes only affect the timestamps, never the decoded pictures.
func (a *albumPart) update(old, b BubbleBinding) bool {
	if len(b.Album) < 2 || len(b.Album) != len(a.tiles) || len(old.Album) != len(a.tiles) ||
		old.Host != b.Host || old.Chat.ID != b.Chat.ID || old.Dark != b.Dark || old.mediaW != b.mediaW ||
		(len(a.stamps) != 0) != albumTileStamps(b.Album) {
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
		} else if b.Album[i].Status != old.Album[i].Status {
			a.updateStamp(i, b.Album[i])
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
	a.stamps = nil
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

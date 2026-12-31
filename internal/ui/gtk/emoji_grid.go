package gtkui

import (
	"sort"
	"strconv"
	"strings"

	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	"github.com/diamondburned/gotk4/pkg/pangocairo"

	"github.com/lugvitc/whats4linux/internal/emoji"
	"github.com/lugvitc/whats4linux/internal/i18n"
)

// The emoji grid: a virtualised gtk.ListView whose items are the rows of
// emoji.Layout (a category label or up to cols emoji buttons). Only the
// rows on screen have widgets; scrolling binds recycled rows. Nothing
// runs while the grid is idle.

// Emoji grid geometry (emoji-picker-react, WhatsApp recipe).
const (
	emojiCellSize    = 40 // one emoji button (30 px glyph + padding)
	emojiLabelHeight = 28 // category label row
	emojiMinCols     = 6
	emojiMaxCols     = 12
	emojiHPad        = 16 // grid side padding
)

// trayColumns is the number of emoji columns for a grid width in pixels.
func trayColumns(width int) int {
	return min(max(width/emojiCellSize, emojiMinCols), emojiMaxCols)
}

// gridMove is the cell reached from (pos, col) by a step of dr rows or dc
// columns in rows (label rows are skipped; a horizontal step wraps to the
// neighbouring emoji row). ok is false when there is no such cell.
func gridMove(rows []emoji.LayoutRow, pos, col, dr, dc int) (int, int, bool) {
	if pos < 0 || pos >= len(rows) || rows[pos].Kind != emoji.RowEmojis {
		return 0, 0, false
	}
	switch {
	case dc != 0:
		c := col + dc
		if c >= 0 && c < len(rows[pos].Emojis) {
			return pos, c, true
		}
		p, ok := nextEmojiRow(rows, pos, dc)
		if !ok {
			return 0, 0, false
		}
		if dc < 0 {
			return p, len(rows[p].Emojis) - 1, true
		}
		return p, 0, true
	case dr != 0:
		p, ok := nextEmojiRow(rows, pos, dr)
		if !ok {
			return 0, 0, false
		}
		return p, min(max(col, 0), len(rows[p].Emojis)-1), true
	}
	return 0, 0, false
}

// nextEmojiRow is the next non-empty emoji row from pos in direction dir.
func nextEmojiRow(rows []emoji.LayoutRow, pos, dir int) (int, bool) {
	step := 1
	if dir < 0 {
		step = -1
	}
	for p := pos + step; p >= 0 && p < len(rows); p += step {
		if rows[p].Kind == emoji.RowEmojis && len(rows[p].Emojis) > 0 {
			return p, true
		}
	}
	return 0, false
}

// gridKeyStep maps an arrow key to a (row, column) step.
func gridKeyStep(keyval uint) (dr, dc int, ok bool) {
	switch keyval {
	case gdk.KEY_Up, gdk.KEY_KP_Up:
		return -1, 0, true
	case gdk.KEY_Down, gdk.KEY_KP_Down:
		return 1, 0, true
	case gdk.KEY_Left, gdk.KEY_KP_Left:
		return 0, -1, true
	case gdk.KEY_Right, gdk.KEY_KP_Right:
		return 0, 1, true
	}
	return 0, 0, false
}

// rowBlank is a trailing model item past the current rows (the model
// never shrinks: removing items would make the list view destroy and
// later recreate row widgets).
const rowBlank emoji.RowKind = 255

// emojiCellAt is the column under x (row coordinates) in a row of n
// emojis, -1 when x is outside every cell.
func emojiCellAt(x float64, n int) int {
	if x < emojiHPad {
		return -1
	}
	col := int((x - emojiHPad) / emojiCellSize)
	if col >= n {
		return -1
	}
	return col
}

// glyphTabs centres the n-th tab-separated glyph of a row label on cell
// n (created once, main thread).
var glyphTabStops *pango.TabArray

func glyphTabs() *pango.TabArray {
	if glyphTabStops == nil {
		glyphTabStops = pango.NewTabArray(emojiMaxCols, true)
		for i := 0; i < emojiMaxCols; i++ {
			glyphTabStops.SetTab(i, pango.TabCenter, emojiHPad+i*emojiCellSize+emojiCellSize/2)
		}
	}
	return glyphTabStops
}

// glyphText is the label text of a row: each emoji after a tab, so the
// tab stops (glyphTabs) centre it in its cell.
func glyphText(emojis []string) string {
	var b strings.Builder
	for _, e := range emojis {
		b.WriteByte('\t')
		b.WriteString(e)
	}
	return b.String()
}

// emojiGrid is the virtualised grid. Each row is one label of glyphs over
// a drawing area for the label text and the hover / cursor discs (a
// gtk.ListView keeps up to ~200 row widgets around the viewport, so a
// button per emoji would cost thousands of widgets); hover, click and the
// keyboard cursor are handled per row. Main thread only.
type emojiGrid struct {
	list   *gtk.ListView
	scroll *gtk.ScrolledWindow
	keys   *gtk.StringList
	rows   []emoji.LayoutRow
	// rowPrefix[i] = sum of base row heights for rows [0,i); rebuilt in
	// setRows so scroll lookups binary-search instead of scanning all rows.
	rowPrefix []int

	items    map[uintptr]*gridRow // list item → its row widget
	byWidget map[uintptr]*gridRow // row widget → row
	bound    map[int]*gridRow     // position → row showing it

	onPick func(seq string)
	onTop  func(c emoji.Category) // the category at the top changed (scroll)
	onUp   func() bool            // Up from the first emoji row (back to the search field)
	top    emoji.Category
	topOK  bool

	near      int   // a row on or next to the screen (glyphs bind eagerly around it)
	nearQueue []int // drawn rows whose neighbours need glyphs (idle)

	cursorPos, cursorCol int      // keyboard cursor (shown while its row has focus)
	hovered              *gridRow // row with the hover disc
	hand                 bool     // the list shows the hand (pointer over an emoji)

	created int // row widgets created (setup); stays ≪ the emoji count
}

// gridRow is one recycled row widget.
type gridRow struct {
	g      *emojiGrid
	da     *gtk.DrawingArea
	pos    int // bound position, -1 = none
	kind   emoji.RowKind
	label  string
	emojis []string
	root   *gtk.Overlay
	glyphs *gtk.Label // the emojis (GTK renders colour glyphs; cairo misses some)
	want   string     // glyph text of the bound row (set lazily, applyGlyphs)
	hover  int        // hovered column, -1 = none

	a11yLabel string // accessible label last set (the emoji under the cursor)
}

func newEmojiGrid(onPick func(string)) *emojiGrid {
	g := &emojiGrid{
		items:     map[uintptr]*gridRow{},
		byWidget:  map[uintptr]*gridRow{},
		bound:     map[int]*gridRow{},
		onPick:    onPick,
		cursorPos: -1,
	}
	g.keys = gtk.NewStringList(nil)
	factory := gtk.NewSignalListItemFactory()
	factory.ConnectSetup(g.setupRow)
	factory.ConnectBind(g.bindRow)
	factory.ConnectUnbind(g.unbindRow)
	factory.ConnectTeardown(g.teardownRow)
	g.list = gtk.NewListView(gtk.NewNoSelection(g.keys), &factory.ListItemFactory)
	g.list.AddCSSClass("emoji-grid")

	g.scroll = gtk.NewScrolledWindow()
	g.scroll.AddCSSClass("emoji-viewport")
	g.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	g.scroll.SetVExpand(true)
	g.scroll.SetChild(g.list)
	g.scroll.VAdjustment().ConnectValueChanged(g.scrolled)

	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		if state&(gdk.ShiftMask|gdk.ControlMask|gdk.AltMask) != 0 {
			return false
		}
		if isEnterKey(keyval) || keyval == gdk.KEY_space || keyval == gdk.KEY_KP_Space {
			return g.activateCursor()
		}
		dr, dc, ok := gridKeyStep(keyval)
		return ok && g.moveFocus(dr, dc)
	})
	g.list.AddController(keys)

	// Pointer handling lives on the list (one controller each, not per
	// row): hover disc and click on the row under the pointer.
	motion := gtk.NewEventControllerMotion()
	motion.ConnectMotion(g.pointerAt)
	motion.ConnectLeave(func() { g.pointerAt(-1, -1) })
	g.list.AddController(motion)
	click := gtk.NewGestureClick()
	click.ConnectReleased(func(_ int, x, y float64) {
		if r, rx := g.rowAt(x, y); r != nil {
			r.clickAt(rx)
		}
	})
	g.list.AddController(click)
	return g
}

// rowAt is the bound row under (x, y) in list coordinates and x in that
// row's coordinates.
func (g *emojiGrid) rowAt(x, y float64) (*gridRow, float64) {
	if x < 0 || y < 0 {
		return nil, 0
	}
	for cur := g.list.Pick(x, y, gtk.PickDefault); cur != nil; cur = gtk.BaseWidget(cur).Parent() {
		r := g.byWidget[coreglib.InternObject(cur).Native()]
		if r == nil { // the list item around our row (its padding)
			if c := gtk.BaseWidget(cur).FirstChild(); c != nil {
				r = g.byWidget[coreglib.InternObject(c).Native()]
			}
		}
		if r != nil {
			if r.pos < 0 {
				return nil, 0
			}
			if b, ok := gtk.BaseWidget(r.root).ComputeBounds(g.list); ok {
				x -= float64(b.X())
			}
			return r, x
		}
		if coreglib.InternObject(cur).Native() == coreglib.InternObject(g.list).Native() {
			break
		}
	}
	return nil, 0
}

// pointerAt moves the hover disc to the cell under (x, y) (-1: none) and
// shows the hand over an emoji only (not over a category title, the side
// padding or the empty cells after a short row).
func (g *emojiGrid) pointerAt(x, y float64) {
	r, rx := g.rowAt(x, y)
	if g.hovered != nil && g.hovered != r {
		g.hovered.setHover(-1)
	}
	g.hovered = r
	col := -1
	if r != nil {
		col = emojiCellAt(rx, len(r.emojis))
		r.setHover(col)
	}
	if on := col >= 0; on != g.hand {
		g.hand = on
		setPointerCursor(g.list, on)
	}
}

// setRows replaces the rows. The list model only ever grows, at its end
// (replacing or removing items makes the list view destroy row widgets
// and later recreate them): items past len(rows) are zero-height blanks,
// and the rows on screen are refilled in place.
func (g *emojiGrid) setRows(rows []emoji.LayoutRow) {
	g.rows = rows
	g.rowPrefix = make([]int, len(rows)+1)
	for i, r := range rows {
		g.rowPrefix[i+1] = g.rowPrefix[i] + rowHeight(r.Kind)
	}
	g.near = 0 // callers scroll to the top
	old, n := int(g.keys.NItems()), len(rows)
	if n > old {
		ids := make([]string, 0, n-old)
		for i := old; i < n; i++ {
			ids = append(ids, strconv.Itoa(i))
		}
		g.keys.Splice(uint(old), 0, ids)
	}
	for pos, r := range g.bound {
		g.fill(r, pos)
	}
	g.topOK = false
	g.cursorPos = -1
}

func (g *emojiGrid) setupRow(obj *coreglib.Object) {
	li := listItem(obj)
	if li == nil {
		return
	}
	li.SetActivatable(false)
	li.SetFocusable(false)
	li.SetSelectable(false)
	r := &gridRow{g: g, pos: -1, hover: -1, kind: emoji.RowEmojis}
	r.da = gtk.NewDrawingArea()
	r.da.AddCSSClass("emoji-row")
	r.da.SetContentHeight(emojiCellSize)
	r.da.SetFocusable(true)
	r.da.SetHExpand(true)
	r.da.SetDrawFunc(r.draw)
	r.glyphs = gtk.NewLabel("")
	r.glyphs.AddCSSClass("emoji-row-glyphs")
	r.glyphs.SetTabs(glyphTabs())
	r.glyphs.SetXAlign(0)
	r.glyphs.SetHAlign(gtk.AlignFill)
	r.glyphs.SetVAlign(gtk.AlignCenter)
	r.glyphs.SetCanTarget(false)
	r.root = gtk.NewOverlay()
	r.root.SetChild(r.da)
	r.root.AddOverlay(r.glyphs)
	r.root.SetClipOverlay(r.glyphs, true)

	focus := gtk.NewEventControllerFocus()
	focus.ConnectEnter(func() {
		if g.cursorPos != r.pos {
			g.cursorPos, g.cursorCol = r.pos, 0
		}
		r.announce(g.cursorCol)
		r.da.QueueDraw()
	})
	focus.ConnectLeave(r.da.QueueDraw)
	r.da.AddController(focus)

	li.SetChild(r.root)
	g.items[obj.Native()] = r
	g.byWidget[coreglib.InternObject(r.da).Native()] = r
	g.byWidget[coreglib.InternObject(r.root).Native()] = r
	g.created++
}

func (g *emojiGrid) bindRow(obj *coreglib.Object) {
	r := g.items[obj.Native()]
	li := listItem(obj)
	if r == nil || li == nil {
		return
	}
	pos := int(li.Position())
	if pos < 0 {
		return
	}
	g.fill(r, pos)
}

// fill shows row pos in r.
func (g *emojiGrid) fill(r *gridRow, pos int) {
	row := emoji.LayoutRow{Kind: rowBlank}
	if pos < len(g.rows) {
		row = g.rows[pos]
	}
	if row.Kind != r.kind { // restyle only when the row changes kind
		h := emojiCellSize
		switch row.Kind {
		case emoji.RowLabel:
			h = emojiLabelHeight
		case rowBlank:
			h = 0
		}
		r.da.SetContentHeight(h)
		r.da.SetFocusable(row.Kind == emoji.RowEmojis)
		setClass(&r.da.Widget, "emoji-label-row", row.Kind == emoji.RowLabel)
	}
	r.pos, r.kind, r.hover = pos, row.Kind, -1
	g.bound[pos] = r
	if row.Kind == emoji.RowLabel {
		r.emojis = nil
		r.label = categoryTitle(row.Category)
	} else {
		r.emojis, r.label = row.Emojis, ""
	}
	if pos == g.cursorPos {
		r.announce(g.cursorCol) // a recycled row now under the cursor
	}
	r.want = glyphText(r.emojis)
	if r.want == "" || g.eager(pos) {
		r.applyGlyphs()
	}
	r.da.QueueDraw()
}

// glyphAhead is how many rows around a drawn row get their glyphs.
const glyphAhead = 6

// eager reports whether row pos is near the rows on screen (its glyphs
// are set at bind; farther rows get them when drawn, see draw).
func (g *emojiGrid) eager(pos int) bool {
	return pos >= g.near-glyphAhead && pos <= g.near+2*glyphAhead+8
}

// applyGlyphs sets the row's glyph label (shaping it): rows the list keeps
// off screen skip this until they come near the viewport.
func (r *gridRow) applyGlyphs() {
	if r.glyphs.Text() != r.want {
		r.glyphs.SetText(r.want)
	}
}

// glyphsNear fills the glyphs of the bound rows around pos (from draw, in
// an idle callback: labels must not change during a snapshot).
func (g *emojiGrid) glyphsNear(pos int) {
	g.nearQueue = append(g.nearQueue, pos)
	if len(g.nearQueue) > 1 {
		return
	}
	coreglib.IdleAdd(func() {
		for _, p := range g.nearQueue {
			for q := p - glyphAhead; q <= p+glyphAhead; q++ {
				if r := g.bound[q]; r != nil {
					r.applyGlyphs()
				}
			}
		}
		g.nearQueue = g.nearQueue[:0]
	})
}

func (g *emojiGrid) unbindRow(obj *coreglib.Object) {
	if r := g.items[obj.Native()]; r != nil {
		if g.bound[r.pos] == r {
			delete(g.bound, r.pos)
		}
		if g.hovered == r {
			g.hovered = nil
		}
		r.pos, r.emojis, r.hover = -1, nil, -1
	}
}

func (g *emojiGrid) teardownRow(obj *coreglib.Object) {
	if r := g.items[obj.Native()]; r != nil {
		g.unbindRow(obj)
		delete(g.byWidget, coreglib.InternObject(r.da).Native())
		delete(g.byWidget, coreglib.InternObject(r.root).Native())
	}
	delete(g.items, obj.Native())
}

// setHover highlights column col (-1 = none).
func (r *gridRow) setHover(col int) {
	if col != r.hover {
		r.hover = col
		r.da.QueueDraw()
	}
}

// clickAt picks the emoji under x.
func (r *gridRow) clickAt(x float64) {
	if col := emojiCellAt(x, len(r.emojis)); col >= 0 && r.g.onPick != nil {
		r.g.onPick(r.emojis[col])
	}
}

// draw paints the category label, or the hover and cursor discs under
// the glyphs.
func (r *gridRow) draw(da *gtk.DrawingArea, cr *cairo.Context, w, h int) {
	if r.glyphs.Text() != r.want {
		r.g.glyphsNear(r.pos)
	}
	fg := da.Color()
	rgba := [4]float64{float64(fg.Red()), float64(fg.Green()), float64(fg.Blue()), float64(fg.Alpha())}
	if r.kind == emoji.RowLabel {
		l := da.CreatePangoLayout(r.label)
		_, lh := l.PixelSize()
		cr.SetSourceRGBA(rgba[0], rgba[1], rgba[2], rgba[3])
		cr.MoveTo(emojiHPad, float64(h-lh)/2+2)
		pangocairo.ShowLayout(cr, l)
		return
	}
	cursor := -1
	if da.IsFocus() && r.g.cursorPos == r.pos {
		cursor = r.g.cursorCol
	}
	for _, i := range []int{r.hover, cursor} {
		if i < 0 || i >= len(r.emojis) {
			continue
		}
		alpha := 0.10
		if i == cursor {
			alpha = 0.20
		}
		x := float64(emojiHPad + i*emojiCellSize)
		cr.SetSourceRGBA(rgba[0], rgba[1], rgba[2], alpha)
		cr.Arc(x+emojiCellSize/2, float64(h)/2, emojiCellSize/2, 0, 2*3.141592653589793)
		cr.Fill()
	}
}

// categoryLabel is the msgid of c (emoji.Categories order).
func categoryLabel(c emoji.Category) string { return categoryInfo(c).Label }

// categoryTitle is c's label, translated.
func categoryTitle(c emoji.Category) string {
	if info := categoryInfo(c); info.Label != "" {
		return i18n.T(info.Label)
	}
	return ""
}

func categoryInfo(c emoji.Category) emoji.CategoryInfo {
	for _, ci := range emoji.Categories() {
		if ci.ID == c {
			return ci
		}
	}
	return emoji.CategoryInfo{}
}

// scrollToTop shows the first row.
func (g *emojiGrid) scrollToTop() {
	g.scroll.VAdjustment().SetValue(0)
	if len(g.rows) > 0 {
		g.list.ScrollTo(0, gtk.ListScrollNone, nil)
	}
}

// scrollToRow scrolls so row pos sits at the top of the viewport. The
// list view scrolls the row into view; one frame later, with the row
// laid out, the remaining offset is applied (one-shot, no idle work).
func (g *emojiGrid) scrollToRow(pos int) {
	if pos < 0 || pos >= len(g.rows) {
		return
	}
	g.setNear(pos)
	g.list.ScrollTo(uint(pos), gtk.ListScrollNone, nil)
	frames := 0
	g.list.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		frames++
		r := g.bound[pos]
		if r == nil {
			return frames < 4
		}
		if b, ok := gtk.BaseWidget(r.root).ComputeBounds(g.list); ok {
			adj := g.scroll.VAdjustment()
			adj.SetValue(adj.Value() + float64(b.Y()))
		}
		return false
	})
}

// setNear moves the eager-glyph window to pos and fills the bound rows
// there (jumps: the target is shaped before it is drawn).
func (g *emojiGrid) setNear(pos int) {
	g.near = pos
	for q := pos - glyphAhead; q <= pos+2*glyphAhead+8; q++ {
		if r := g.bound[q]; r != nil {
			r.applyGlyphs()
		}
	}
}

// topRow is the position of the row at the top of the viewport (-1 when
// none is bound).
func (g *emojiGrid) topRow() int {
	if r, _ := g.rowAt(float64(emojiHPad+4), 1); r != nil {
		return r.pos
	}
	// Fallback: the first bound row whose bottom is below the top edge.
	best, bestY := -1, float32(0)
	for pos, r := range g.bound {
		if r.kind == rowBlank {
			continue
		}
		if b, ok := gtk.BaseWidget(r.root).ComputeBounds(g.list); ok && b.Y()+b.Height() > 1 && (best < 0 || b.Y() < bestY) {
			best, bestY = pos, b.Y()
		}
	}
	return best
}

// rowHeight is the content height of a row of kind k.
func rowHeight(k emoji.RowKind) int {
	switch k {
	case emoji.RowLabel:
		return emojiLabelHeight
	case emoji.RowEmojis:
		return emojiCellSize
	}
	return 0
}

// rowAtOffset is the row covering scroll offset y when every list item
// adds pad pixels to its row (-1 for no rows). Row heights are fixed, so
// this needs no layout pass. It builds the base-height prefix sum; callers
// on the scroll hot path should cache that prefix and use rowAtOffsetPrefix.
func rowAtOffset(rows []emoji.LayoutRow, pad int, y float64) int {
	if len(rows) == 0 {
		return -1
	}
	base := make([]int, len(rows)+1)
	for i, r := range rows {
		base[i+1] = base[i] + rowHeight(r.Kind)
	}
	return rowAtOffsetPrefix(base, pad, y)
}

// rowAtOffsetPrefix is rowAtOffset using a precomputed prefix sum of base
// row heights (rowPrefix[i] = sum of rowHeight for rows [0,i)). Each row
// adds pad pixels, so the cumulative bottom of row i is
// base[i+1] + (i+1)*pad. The first row whose bottom passes y is found with
// binary search, making a scroll lookup O(log n) instead of O(rows).
func rowAtOffsetPrefix(base []int, pad int, y float64) int {
	n := len(base) - 1
	if n <= 0 {
		return -1
	}
	i := sort.Search(n, func(i int) bool {
		return float64(base[i+1]+(i+1)*pad) > y
	})
	if i == n {
		return n - 1
	}
	return i
}

// itemPad is the list item chrome around a row (theme padding), measured
// on a laid-out row.
func (g *emojiGrid) itemPad() int {
	for _, r := range g.bound {
		if r.kind == rowBlank || r.root.Height() <= 0 {
			continue
		}
		if p := gtk.BaseWidget(r.root).Parent(); p != nil {
			return max(gtk.BaseWidget(p).Height()-r.root.Height(), 0)
		}
	}
	return 0
}

// scrolled follows the scroll position with the active category.
func (g *emojiGrid) scrolled() {
	y := g.scroll.VAdjustment().Value() + 1
	pad := g.itemPad()
	var pos int
	if len(g.rowPrefix) == len(g.rows)+1 {
		pos = rowAtOffsetPrefix(g.rowPrefix, pad, y)
	} else {
		pos = rowAtOffset(g.rows, pad, y)
	}
	if pos >= 0 {
		g.setNear(pos)
	}
	g.updateTop(pos)
}

// updateTop reports the category of the top row pos when it changes.
func (g *emojiGrid) updateTop(pos int) {
	if pos < 0 || len(g.rows) == 0 {
		return
	}
	c := emoji.CategoryAt(g.rows, pos)
	if g.topOK && c == g.top {
		return
	}
	g.top, g.topOK = c, true
	if g.onTop != nil {
		g.onTop(c)
	}
}

// focusedCell is the keyboard cursor while its row holds the focus.
func (g *emojiGrid) focusedCell() (pos, col int, ok bool) {
	r := g.bound[g.cursorPos]
	if r == nil || !r.da.IsFocus() {
		// Focus moved by Tab or a click: adopt the focused row.
		r = nil
		for p, b := range g.bound {
			if b.da.IsFocus() {
				r, g.cursorPos, g.cursorCol = b, p, 0
				break
			}
		}
	}
	if r == nil || len(r.emojis) == 0 {
		return 0, 0, false
	}
	return g.cursorPos, min(g.cursorCol, len(r.emojis)-1), true
}

// moveFocus moves the keyboard cursor by (dr, dc) cells; it reports
// whether the key was used (the grid has the cursor).
func (g *emojiGrid) moveFocus(dr, dc int) bool {
	pos, col, ok := g.focusedCell()
	if !ok {
		return false
	}
	p, c, ok := gridMove(g.rows, pos, col, dr, dc)
	if !ok {
		if dr < 0 && g.onUp != nil {
			return g.onUp() // first row: back to the search field
		}
		return true // at an edge: stay
	}
	g.focusCell(p, c)
	return true
}

// activateCursor picks the emoji under the keyboard cursor.
func (g *emojiGrid) activateCursor() bool {
	pos, col, ok := g.focusedCell()
	if !ok {
		return false
	}
	if g.onPick != nil {
		g.onPick(g.rows[pos].Emojis[col])
	}
	return true
}

// focusCell puts the keyboard cursor on (pos, col), scrolling it into
// view; a row not bound yet takes the focus once the list laid it out.
func (g *emojiGrid) focusCell(pos, col int) {
	if old := g.bound[g.cursorPos]; old != nil {
		old.da.QueueDraw()
	}
	g.cursorPos, g.cursorCol = pos, col
	g.list.ScrollTo(uint(pos), gtk.ListScrollNone, nil)
	if r := g.bound[pos]; r != nil {
		r.announce(col)
		r.da.GrabFocus()
		r.da.QueueDraw()
		return
	}
	frames := 0
	g.list.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		frames++
		if r := g.bound[pos]; r != nil && g.cursorPos == pos {
			r.announce(g.cursorCol)
			r.da.GrabFocus()
			r.da.QueueDraw()
			return false
		}
		return frames < 4
	})
}

// emojiA11yName is the accessible name of seq: its CLDR short name, or
// seq itself when the table does not know it.
func emojiA11yName(seq string) string {
	if e, ok := emoji.Lookup(seq); ok && e.Name != "" {
		return e.Name
	}
	return seq
}

// announce sets the row's accessible label to the emoji in column col
// (the cell under the keyboard cursor): the row is one focusable widget,
// so screen readers read the cell through it.
func (r *gridRow) announce(col int) {
	if r.kind != emoji.RowEmojis || col < 0 || col >= len(r.emojis) {
		return
	}
	name := emojiA11yName(r.emojis[col])
	if name == r.a11yLabel {
		return
	}
	r.a11yLabel = name
	r.da.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(name)})
}

// focusFirst puts the cursor on the first emoji row on screen.
func (g *emojiGrid) focusFirst() bool {
	start := max(g.topRow(), 0)
	if p, ok := nextEmojiRow(g.rows, start-1, 1); ok {
		g.focusCell(p, 0)
		return true
	}
	return false
}

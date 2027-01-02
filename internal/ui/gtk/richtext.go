package gtkui

import (
	"context"
	"fmt"
	"log"
	"strings"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/view"
)

// attrListCacheMax bounds retained Pango attribute lists. Each entry wraps
// native memory; the cache only avoids rebuilding a list when the same
// message row is rebound (scrolling/theme/receipts), so a small LRU working
// set is enough and prevents unbounded growth over a long session.
const attrListCacheMax = 256

// attrListCache caches Pango attribute lists keyed by the full span+style.
// It reuses the package's main-thread-only lru (entry-count bound; cost 0).
var attrListCache = newLRU[string, *pango.AttrList](attrListCacheMax, 0)

// Links have the same green in plain messages, previews and media captions.
const (
	linkColorLight    = "#087843"
	linkColorDark     = "#21c063"
	mentionColorLight = "#027eb5"
	mentionColorDark  = "#53bdeb"
)

// Placeholder lines ("📷 Photo") and quotes are drawn at reduced opacity.
const (
	placeholderAlpha = 0.6
	quoteAlpha       = 0.75
)

// textStyle is what the Pango attributes of a text need besides its spans.
type textStyle struct {
	dark      bool
	phLen     int  // leading placeholder bytes drawn italic and muted
	noHyphens bool // breaking inside long words (URLs) adds no hyphens
}

// rgb16 converts "#rrggbb" into Pango's 16-bit channels.
func rgb16(hex string) (r, g, b uint16) {
	fr, fg, fb := hexRGB(hex)
	return uint16(fr*65535 + 0.5), uint16(fg*65535 + 0.5), uint16(fb*65535 + 0.5)
}

func alpha16(a float64) uint16 { return uint16(a*65535 + 0.5) }

// attrSpec is one Pango attribute over a byte range, kept as plain data so
// the mapping from spans is testable without GTK.
type attrSpec struct {
	kind       attrKind
	start, end int
	color      string  // attrForeground
	alpha      float64 // attrAlpha
}

type attrKind int

const (
	attrBold attrKind = iota
	attrItalic
	attrStrike
	attrMono
	attrUnderline
	attrForeground
	attrAlpha
	attrNoHyphens
)

// attrSpecs maps styled spans onto Pango attributes.
func attrSpecs(spans []view.AttrSpan, st textStyle) []attrSpec {
	var out []attrSpec
	if st.noHyphens {
		out = append(out, attrSpec{kind: attrNoHyphens, start: 0, end: -1})
	}
	if st.phLen > 0 {
		out = append(out,
			attrSpec{kind: attrItalic, start: 0, end: st.phLen},
			attrSpec{kind: attrAlpha, start: 0, end: st.phLen, alpha: placeholderAlpha})
	}
	link, mention := linkColorLight, mentionColorLight
	if st.dark {
		link, mention = linkColorDark, mentionColorDark
	}
	for _, sp := range spans {
		add := func(k attrKind) { out = append(out, attrSpec{kind: k, start: sp.Start, end: sp.End}) }
		if sp.Bold {
			add(attrBold)
		}
		if sp.Italic {
			add(attrItalic)
		}
		if sp.Strike {
			add(attrStrike)
		}
		if sp.Mono {
			add(attrMono)
		}
		if sp.Link != "" {
			out = append(out, attrSpec{kind: attrForeground, start: sp.Start, end: sp.End, color: link})
			add(attrUnderline)
		} else if sp.Mention != "" {
			color := mention
			if view.MentionGroup(sp.Mention) {
				color = link // group mentions use the link green
			}
			out = append(out, attrSpec{kind: attrForeground, start: sp.Start, end: sp.End, color: color})
		}
		if sp.Quote {
			out = append(out, attrSpec{kind: attrAlpha, start: sp.Start, end: sp.End, alpha: quoteAlpha})
		}
	}
	return out
}

// newAttrList builds (or reuses from attrListCache) the Pango attribute list
// for spans. The returned list is shared and must be treated as immutable and
// used only on the GTK main thread.
func newAttrList(spans []view.AttrSpan, st textStyle) *pango.AttrList {
	key := spanStyleKey(spans, st)
	if cached, ok := attrListCache.Get(key); ok {
		return cached
	}
	list := pango.NewAttrList()
	for _, a := range attrSpecs(spans, st) {
		var attr *pango.Attribute
		switch a.kind {
		case attrBold:
			attr = pango.NewAttrWeight(pango.WeightBold)
		case attrItalic:
			attr = pango.NewAttrStyle(pango.StyleItalic)
		case attrStrike:
			attr = pango.NewAttrStrikethrough(true)
		case attrMono:
			attr = pango.NewAttrFamily("monospace")
		case attrUnderline:
			attr = pango.NewAttrUnderline(pango.UnderlineSingle)
		case attrForeground:
			attr = pango.NewAttrForeground(rgb16(a.color))
		case attrAlpha:
			attr = pango.NewAttrForegroundAlpha(alpha16(a.alpha))
		case attrNoHyphens:
			attr = pango.NewAttrInsertHyphens(false)
		}
		if a.end >= 0 { // -1: the whole text (Pango's default range)
			attr.SetStartIndex(uint(a.start))
			attr.SetEndIndex(uint(a.end))
		}
		list.Insert(attr)
	}
	attrListCache.Add(key, list, 0)
	return list
}

// spanStyleKey returns a string key covering every field that attrSpecs
// reads, so two spans that produce different attributes never share a cache
// entry. In particular Link/Mention presence and Quote change
// color/underline/alpha and must be part of the key.
func spanStyleKey(spans []view.AttrSpan, st textStyle) string {
	var b strings.Builder
	for _, s := range spans {
		fmt.Fprintf(&b, "%d,%d,%t,%t,%t,%t,%t,%t,%t;",
			s.Start, s.End, s.Bold, s.Italic, s.Strike, s.Mono, s.Link != "", s.Mention != "", s.Quote)
	}
	fmt.Fprintf(&b, "|%t,%t,%d", st.dark, st.noHyphens, st.phLen)
	return b.String()
}

// setRichText shows text with spans in label.
func setRichText(label *gtk.Label, text string, spans []view.AttrSpan, st textStyle) {
	label.SetText(text)
	label.SetAttributes(newAttrList(spans, st))
}

// A profile target is a WhatsApp identity, never a URL to open externally.
type textTarget struct{ url, jid string }

func targetAt(spans []view.AttrSpan, i int) textTarget {
	for _, sp := range spans {
		if i >= sp.Start && i < sp.End {
			if view.MentionUser(sp.Mention) != "" {
				return textTarget{jid: sp.Mention}
			}
			return textTarget{url: sp.Link}
		}
	}
	return textTarget{}
}

func linkAt(spans []view.AttrSpan, i int) string {
	return targetAt(spans, i).url
}

func labelIndexAt(label *gtk.Label, x, y float64) (int, bool) {
	ox, oy := label.LayoutOffsets()
	idx, _, inside := label.Layout().XYToIndex(int((x-float64(ox))*pango.SCALE), int((y-float64(oy))*pango.SCALE))
	return idx, inside
}

// linkLabel leaves ordinary text selectable and activates only the target
// under both the press and release. Rows may be recycled between events.
func linkLabel(h *Host, label *gtk.Label, spans func() []view.AttrSpan, profile func(string)) {
	linkKeys(h, label, spans, profile)
	under := func(x, y float64) textTarget {
		current := spans()
		if len(current) == 0 {
			return textTarget{}
		}
		idx, inside := labelIndexAt(label, x, y)
		if !inside {
			return textTarget{}
		}
		target := targetAt(current, idx)
		if target.jid != "" && profile == nil {
			return textTarget{}
		}
		return target
	}
	click := gtk.NewGestureClick()
	click.SetButton(1)
	// Capture phase: the press is claimed (taking it from the label's own
	// selection gesture) only when it lands on a link.
	click.SetPropagationPhase(gtk.PhaseCapture)
	var pressed textTarget
	var startX, startY float64
	click.ConnectCancel(func(*gdk.EventSequence) { pressed = textTarget{} })
	click.ConnectPressed(func(n int, x, y float64) {
		pressed = textTarget{}
		if n != 1 {
			return
		}
		if link := under(x, y); link != (textTarget{}) {
			pressed = link
			startX, startY = x, y
			click.SetState(gtk.EventSequenceClaimed)
		}
	})
	click.ConnectReleased(func(n int, x, y float64) {
		link := pressed
		pressed = textTarget{}
		if link == (textTarget{}) || label.DragCheckThreshold(int(startX), int(startY), int(x), int(y)) || under(x, y) != link {
			return
		}
		if link.jid != "" {
			profile(link.jid)
		} else {
			openChatLink(h, link.url, openLinkFn)
		}
	})
	label.AddController(click)

	// Use the I-beam for selectable text. Keep the hand over links and
	// mentions even when GtkLabel resets the cursor on focus or selection.
	// The blinking insertion caret is controlled separately by bubble CSS.
	cursor := "text"
	label.SetCursorFromName(cursor)
	label.NotifyProperty("cursor", func() {
		if c := label.Cursor(); c == nil || c.Name() != cursor {
			label.SetCursorFromName(cursor)
		}
	})
	setCursor := func(next string) {
		if next != cursor {
			cursor = next
			label.SetCursorFromName(next)
		}
	}
	motion := gtk.NewEventControllerMotion()
	update := func(x, y float64) {
		if under(x, y) != (textTarget{}) {
			setCursor("pointer")
		} else {
			setCursor("text")
		}
	}
	motion.ConnectEnter(update)
	motion.ConnectMotion(update)
	motion.ConnectLeave(func() { setCursor("text") })
	label.AddController(motion)
}

// openLinkFn opens a link; tests replace it.
var openLinkFn = openLink

// Keyboard access to links. A bubble's text label is focusable (it is
// selectable): Enter opens the link under the cursor, or the only link of
// the message; its context menu (Menu key, Shift+F10, right click) lists
// "Open link" entries for every link.
const (
	linkActionGroup = "bubble"
	linkAction      = "open-link"
	maxMenuLinks    = 5  // context menu entries per message
	menuLinkChars   = 48 // shown characters of a link in the menu
)

// linkKeys installs the open-link action and the Enter key on label. spans
// returns the label's current spans.
func linkKeys(h *Host, label *gtk.Label, spans func() []view.AttrSpan, profile func(string)) {
	act := gio.NewSimpleAction(linkAction, glib.NewVariantType("s"))
	act.ConnectActivate(func(p *glib.Variant) {
		if p != nil {
			openChatLink(h, p.String(), openLinkFn)
		}
	})
	group := gio.NewSimpleActionGroup()
	group.AddAction(act)
	label.InsertActionGroup(linkActionGroup, group)

	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		if keyval != gdk.KEY_Return && keyval != gdk.KEY_KP_Enter {
			return false
		}
		if state&(gdk.ControlMask|gdk.AltMask|gdk.ShiftMask) != 0 {
			return false
		}
		start, _, _ := label.SelectionBounds()
		if t := targetAt(spans(), charToByte(label.Text(), start)); t.jid != "" && profile != nil {
			profile(t.jid)
			return true
		}
		link := keyLink(label.Text(), spans(), start)
		if link == "" {
			return false
		}
		openChatLink(h, link, openLinkFn)
		return true
	})
	label.AddController(keys)
}

// keyLink is the link Enter opens: the one under the cursor (a character
// offset into text), else the message's only link, else "".
func keyLink(text string, spans []view.AttrSpan, cursorChars int) string {
	if link := linkAt(spans, charToByte(text, cursorChars)); link != "" {
		return link
	}
	links := uniqueLinks(spans)
	if len(links) == 1 {
		return links[0]
	}
	return ""
}

// charToByte converts a character offset into a byte offset of s (clamped).
func charToByte(s string, chars int) int {
	if chars <= 0 {
		return 0
	}
	n := 0
	for i := range s {
		if n == chars {
			return i
		}
		n++
	}
	return len(s)
}

// uniqueLinks lists the distinct links of spans in order.
func uniqueLinks(spans []view.AttrSpan) []string {
	var out []string
	seen := map[string]bool{}
	for _, sp := range spans {
		if sp.Link != "" && !seen[sp.Link] {
			seen[sp.Link] = true
			out = append(out, sp.Link)
		}
	}
	return out
}

// linkMenuItem is one "Open link" context-menu entry.
type linkMenuItem struct{ label, link string }

// linkMenuItems are the context-menu entries for spans: "Open link" for a
// single link, "Open <link>" (shortened) for each of several, at most
// maxMenuLinks.
func linkMenuItems(spans []view.AttrSpan) []linkMenuItem {
	links := uniqueLinks(spans)
	if len(links) == 1 {
		return []linkMenuItem{{"Open link", links[0]}}
	}
	var out []linkMenuItem
	for _, l := range links {
		if len(out) == maxMenuLinks {
			break
		}
		out = append(out, linkMenuItem{"Open " + shortLink(l), l})
	}
	return out
}

// shortLink drops the scheme and cuts a link to menuLinkChars characters.
func shortLink(link string) string {
	for _, p := range []string{"https://", "http://"} {
		if len(link) > len(p) && link[:len(p)] == p {
			link = link[len(p):]
			break
		}
	}
	if utf8.RuneCountInString(link) <= menuLinkChars {
		return link
	}
	return link[:charToByte(link, menuLinkChars-1)] + "…"
}

// setLinkMenu puts the "Open link" entries of spans into label's context
// menu (none when the text has no links).
func setLinkMenu(label *gtk.Label, spans []view.AttrSpan) {
	if menu := linkMenu(spans); menu != nil {
		label.SetExtraMenu(menu)
		return
	}
	label.SetExtraMenu(nil)
}

// linkMenu is the "Open link" entries of spans (nil when there are none).
func linkMenu(spans []view.AttrSpan) *gio.Menu {
	items := linkMenuItems(spans)
	if len(items) == 0 {
		return nil
	}
	menu := gio.NewMenu()
	for _, it := range items {
		mi := gio.NewMenuItem(it.label, "")
		mi.SetActionAndTargetValue(linkActionGroup+"."+linkAction, glib.NewVariantString(it.link))
		menu.AppendItem(mi)
	}
	return menu
}

// openLink hands an http(s) URL to the desktop (GtkUriLauncher, GTK 4.10).
func openLink(link string) {
	uri, ok := view.OpenableLink(link)
	if !ok {
		log.Printf("not opening link with an unsupported scheme")
		return
	}
	l := gtk.NewURILauncher(uri)
	l.Launch(context.Background(), nil, func(res gio.AsyncResulter) {
		if err := l.LaunchFinish(res); err != nil {
			log.Printf("open link: %v", err)
		}
	})
}

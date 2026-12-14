package gtkui

import (
	"strconv"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/emoji"
)

// Icons of the emoji tray's category nav (emoji-picker-react shows one
// glyph per category; these are drawn for a 24×24 viewBox, filled with
// the nonzero rule: holes run counter-clockwise).
var (
	iconEmojiRecent = iconDef{24, "M12 2a10 10 0 1 1 0 20a10 10 0 1 1 0-20zM12 4a8 8 0 1 0 0 16a8 8 0 1 0 0-16zM11 6h2v5.5l3.5 2-1 1.7L11 12.6z"}
	iconEmojiAnimal = iconDef{24, "M5 7.8a2.2 2.2 0 1 1 0 4.4a2.2 2.2 0 1 1 0-4.4zM9 3.3a2.2 2.2 0 1 1 0 4.4a2.2 2.2 0 1 1 0-4.4zM15 3.3a2.2 2.2 0 1 1 0 4.4a2.2 2.2 0 1 1 0-4.4zM19 7.8a2.2 2.2 0 1 1 0 4.4a2.2 2.2 0 1 1 0-4.4zM12 11.5a5 4.5 0 1 1 0 9a5 4.5 0 1 1 0-9z"}
	iconEmojiFood   = iconDef{24, "M4 7h13v6a5 5 0 0 1-5 5H9a5 5 0 0 1-5-5zM17 8h1.5a3 3 0 0 1 0 6H17v-2h1.5a1 1 0 0 0 0-2H17zM3 19.5h16V21H3z"}
	iconEmojiTravel = iconDef{24, "M5 11l1.5-4.5A2 2 0 0 1 8.4 5h7.2a2 2 0 0 1 1.9 1.5L19 11a2 2 0 0 1 2 2v4h-2v2h-3v-2H8v2H5v-2H3v-4a2 2 0 0 1 2-2zM8.5 7L7.2 11h9.6L15.5 7zM7.5 13a1.5 1.5 0 1 0 0 3a1.5 1.5 0 1 0 0-3zM16.5 13a1.5 1.5 0 1 0 0 3a1.5 1.5 0 1 0 0-3z"}
	iconEmojiSport  = iconDef{24, "M12 2a10 10 0 1 1 0 20a10 10 0 1 1 0-20zM12 4a8 8 0 1 0 0 16a8 8 0 1 0 0-16zM12 8l3.8 2.8-1.5 4.4h-4.6l-1.5-4.4z"}
	iconEmojiObject = iconDef{24, "M12 2a7 7 0 0 1 4 12.7V17H8v-2.3A7 7 0 0 1 12 2zM9 18h6v1.5H9zM10 20.5h4V22h-4z"}
	iconEmojiSymbol = iconDef{24, "M12 21l-1.5-1.3C5.4 15.1 2 12.1 2 8.4 2 5.4 4.4 3 7.4 3c1.7 0 3.4.8 4.6 2.1C13.2 3.8 14.9 3 16.6 3 19.6 3 22 5.4 22 8.4c0 3.7-3.4 6.7-8.5 11.3z"}
	iconEmojiFlag   = iconDef{24, "M14.4 6L14 4H5v17h2v-7h5.6l.4 2h7V6z"}
	// iconEmojiMore is the reaction bar's "+" (open the full picker).
	iconEmojiMore = iconDef{24, "M11 5h2v6h6v2h-6v6h-2v-6H5v-2h6z"}
)

// categoryIcon is the nav icon of c.
func categoryIcon(c emoji.Category) iconDef {
	switch c {
	case emoji.Recent:
		return iconEmojiRecent
	case emoji.AnimalsNature:
		return iconEmojiAnimal
	case emoji.FoodDrink:
		return iconEmojiFood
	case emoji.TravelPlaces:
		return iconEmojiTravel
	case emoji.Activities:
		return iconEmojiSport
	case emoji.Objects:
		return iconEmojiObject
	case emoji.Symbols:
		return iconEmojiSymbol
	case emoji.Flags:
		return iconEmojiFlag
	default:
		return iconChatEmoji
	}
}

// emojiCategoryMsgids lists the category labels of emoji.Categories as
// literals so catalogs can find them (the labels are msgids translated
// when the tray renders them; a test keeps both lists equal).
var emojiCategoryMsgids = []string{
	"Frequently Used", "Smileys & People", "Animals & Nature", "Food & Drink",
	"Travel & Places", "Activities", "Objects", "Symbols", "Flags",
}

// toneRGB parses an emoji.Tone swatch ("#rrggbb") into 0..1 components;
// anything else is a neutral grey.
func toneRGB(hex string) [3]float64 {
	grey := [3]float64{0.6, 0.6, 0.6}
	if len(hex) != 7 || hex[0] != '#' {
		return grey
	}
	var out [3]float64
	for i := range out {
		v, err := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		if err != nil {
			return grey
		}
		out[i] = float64(v) / 255
	}
	return out
}

// newToneSwatch is a size×size circle in t's colour.
func newToneSwatch(t emoji.Tone, size int) *gtk.DrawingArea {
	rgb := toneRGB(t.Color())
	da := gtk.NewDrawingArea()
	da.SetContentWidth(size)
	da.SetContentHeight(size)
	da.SetHAlign(gtk.AlignCenter)
	da.SetVAlign(gtk.AlignCenter)
	da.SetCanTarget(false)
	da.AddCSSClass("emoji-tone-swatch")
	da.SetDrawFunc(func(_ *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		r := float64(min(w, h)) / 2
		cr.Arc(float64(w)/2, float64(h)/2, r, 0, 2*3.141592653589793)
		cr.SetSourceRGB(rgb[0], rgb[1], rgb[2])
		cr.Fill()
	})
	return da
}

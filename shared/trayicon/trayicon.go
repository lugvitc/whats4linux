// Package trayicon has the looks of the tray icon. The app offers them in its
// settings; whatever draws the tray uses the pictures.
package trayicon

import _ "embed"

// The looks, as they are in the settings file and in the messages to the tray
// helper: a name there stays what it is.
const (
	Color = "color" // the app's own icon
	White = "white"
	Black = "black"
)

// Styles are all looks, the app's own icon first. Do not modify.
var Styles = []string{Color, White, Black}

// Both pictures are icon.svg at 64 pixels, filled with #ffffff and #000000
// (rsvg-convert -w 64 -h 64). They are embedded and not coloured at run time:
// the tray library reads the bytes later, when Go may have freed a picture made
// for it.
var (
	//go:embed white.png
	white []byte
	//go:embed black.png
	black []byte
)

// Image is the PNG picture of a look; nil for Color and for an unknown one: the
// app's own icon is then the one to show.
func Image(style string) []byte {
	switch style {
	case White:
		return white
	case Black:
		return black
	}
	return nil
}

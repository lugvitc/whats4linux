// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image/color"
	"testing"
)

// TestLoginQRBoxFramedEvenly: the white box around the login QR code
// looks the same on its four sides: no frame at all, or one all around.
// A drop shadow under it left a single grey line below the code on the
// white card of the light theme.
func TestLoginQRBoxFramedEvenly(t *testing.T) {
	testUI(t)
	dir := t.TempDir()
	for _, theme := range []string{"light", "dark"} {
		l := NewLoginView(&Context{})
		win := showInWindow(t, l.Root)
		win.AddCSSClass("main-window")
		if theme == "dark" {
			win.AddCSSClass("dark")
		}
		appCSS(t, win)
		sbIgnorePointer(l.Root)
		l.SetQR("2@code")
		pumpFrames(t, win, 3)
		box, ok := sbRectIn(l.qrBox, l.Root)
		if !ok || l.stack.VisibleChildName() != qrPagePicture {
			t.Fatalf("%s: QR box not shown (%+v)", theme, box)
		}
		img, err := sbPainted(l.Root, dir, "login-"+theme)
		if err != nil {
			t.Fatal(err)
		}
		// The four pixels next to the middle of each side, going outwards.
		band := func(x, y, dx, dy int) (out [4]color.NRGBA) {
			for i := range out {
				out[i] = sbPixel(img, x+dx*(i+1), y+dy*(i+1))
			}
			return out
		}
		sides := map[string][4]color.NRGBA{
			"above": band(box.x+box.w/2, box.y, 0, -1),
			"below": band(box.x+box.w/2, box.bottom()-1, 0, 1),
			"left":  band(box.x, box.y+box.h/2, -1, 0),
			"right": band(box.right()-1, box.y+box.h/2, 1, 0),
		}
		show := func(b [4]color.NRGBA) string {
			return fmt.Sprint(sbHex(b[0]), " ", sbHex(b[1]), " ", sbHex(b[2]), " ", sbHex(b[3]))
		}
		for name, b := range sides {
			if b != sides["above"] {
				t.Errorf("%s: the pixels %s the QR box are %s, above it %s", theme, name, show(b), show(sides["above"]))
			}
		}
		// The box itself stays white with its quiet zone (a QR code needs it).
		if c := sbPixel(img, box.x+3, box.y+box.h/2); c != (color.NRGBA{0xff, 0xff, 0xff, 0xff}) {
			t.Errorf("%s: QR box is %s, want white", theme, sbHex(c))
		}
		win.Destroy()
		pumpFor(0)
	}
}

// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"image/color"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// tooltipNodes has the CSS nodes of a GTK tooltip (tooltip.background >
// box > label). GTK shows a real one only under a resting pointer, so
// the test styles a look-alike: css-name is a construct property.
const tooltipNodes = `<interface>
  <object class="GtkBox" id="tip">
    <property name="css-name">tooltip</property>
    <property name="halign">center</property>
    <property name="valign">center</property>
    <style><class name="background"/></style>
    <child>
      <object class="GtkBox">
        <child><object class="GtkLabel" id="text"><property name="label">New chat</property></object></child>
      </object>
    </child>
  </object>
</interface>`

// Tooltips were GTK's stock ones in both themes: a black 80% box with
// white text and a white hairline. They take the surface of the app's
// notices instead.
func TestTooltipLook(t *testing.T) {
	testUI(t)
	for _, c := range []struct {
		theme    string
		bg, text color.NRGBA
	}{
		{"light", popHex("#3b4a54"), popHex("#ffffff")},
		{"dark", popHex("#2e2f2f"), popHex("#e9edef")},
	} {
		t.Run(c.theme, func(t *testing.T) {
			b := gtk.NewBuilderFromString(tooltipNodes)
			tip, _ := b.GetObject("tip").Cast().(*gtk.Box)
			text, _ := b.GetObject("text").Cast().(*gtk.Label)
			if tip == nil || text == nil {
				t.Fatal("no tooltip nodes")
			}
			if tip.CSSName() != "tooltip" {
				t.Fatalf("css name %q", tip.CSSName())
			}
			win := showInWindow(t, tip)
			win.AddCSSClass("main-window")
			if c.theme == "dark" {
				win.AddCSSClass("dark")
			}
			appCSS(t, win)
			pumpFrames(t, win, 3)
			img, err := popRender(tip, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			// The middle of the left padding: inside the border, beside the text.
			if got := img.NRGBAAt(5, img.Bounds().Dy()/2); !popNear(got, c.bg, 2) {
				t.Errorf("tooltip surface %v, want %v (stock: black at 80%%)", got, c.bg)
			}
			rgba := text.Color()
			got := color.NRGBA{uint8(rgba.Red()*255 + 0.5), uint8(rgba.Green()*255 + 0.5), uint8(rgba.Blue()*255 + 0.5), uint8(rgba.Alpha()*255 + 0.5)}
			if !popNear(got, c.text, 1) {
				t.Errorf("tooltip text %v, want %v", got, c.text)
			}
		})
	}
}

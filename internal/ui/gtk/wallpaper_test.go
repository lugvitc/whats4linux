package gtkui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"os"
	"testing"
)

func TestWallpaperTiles(t *testing.T) {
	read := func(fsys fs.FS, name string) *image.Paletted {
		t.Helper()
		f, err := fsys.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		img, err := png.Decode(f)
		if err != nil {
			t.Fatal(err)
		}
		return img.(*image.Paletted)
	}
	for name, bg := range map[string]color.RGBA{
		"bg-chat-tile.png":      {0xef, 0xea, 0xe2, 255},
		"bg-chat-tile-dark.png": {0x16, 0x17, 0x17, 255},
	} {
		src := read(os.DirFS("testdata/wallpaper"), name)
		tile := read(assetFS, "assets/"+name)
		if !tile.Opaque() || tile.Bounds() != image.Rect(0, 0, 550, 999) ||
			tile.Bounds() != src.Bounds() || !bytes.Equal(src.Pix, tile.Pix) {
			t.Fatalf("%s must preserve the original pattern and be opaque", name)
		}
		// RGBA returns premultiplied 16-bit channels. Compare the rendered
		// colors at 7.5% opacity, rounded to the nearest 8-bit value.
		for i, c := range src.Palette {
			r, g, b, a := c.RGBA()
			blend := func(f uint32, base uint8) uint8 {
				const scale = 40 * 65535
				return uint8((3*f*255 + (scale-3*a)*uint32(base) + scale/2) / scale)
			}
			want := color.RGBA{blend(r, bg.R), blend(g, bg.G), blend(b, bg.B), 255}
			if got := color.RGBAModel.Convert(tile.Palette[i]); got != want {
				t.Errorf("%s color %d = %v, want %v", name, i, got, want)
			}
		}
	}
}

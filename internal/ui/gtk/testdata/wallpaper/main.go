// Generate the opaque chat tiles from the original indexed PNGs.
// Run with go generate ./internal/ui/gtk from the repository root.
package main

import (
	"image"
	"image/color"
	"image/png"
	"log"
	"os"
	"path/filepath"
)

func main() {
	// Match @wallpaper and @wallpaper_dark in css/base.css.
	bake("bg-chat-tile.png", color.RGBA{0xef, 0xea, 0xe2, 255})
	bake("bg-chat-tile-dark.png", color.RGBA{0x16, 0x17, 0x17, 255})
}

func bake(name string, bg color.RGBA) {
	src, err := os.Open(filepath.Join("testdata", "wallpaper", name))
	if err != nil {
		log.Fatal(err)
	}
	defer src.Close()
	img, err := png.Decode(src)
	if err != nil {
		log.Fatal(err)
	}
	tile, ok := img.(*image.Paletted)
	if !ok {
		log.Fatalf("%s must be an indexed PNG", name)
	}
	// Blend just the palette. Keep the pattern and the original per-pixel
	// transparency within the 7.5% opacity previously applied by GTK.
	for i, c := range tile.Palette {
		fg := color.NRGBAModel.Convert(c).(color.NRGBA)
		a := 0.075 * float64(fg.A) / 255
		mix := func(f, b uint8) uint8 {
			return uint8(float64(f)*a + float64(b)*(1-a) + 0.5)
		}
		tile.Palette[i] = color.RGBA{mix(fg.R, bg.R), mix(fg.G, bg.G), mix(fg.B, bg.B), 255}
	}
	dst, err := os.Create(filepath.Join("assets", name))
	if err != nil {
		log.Fatal(err)
	}
	if err := png.Encode(dst, tile); err != nil {
		log.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		log.Fatal(err)
	}
}

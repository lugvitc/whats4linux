//go:build ignore

// Generate a multi-resolution Windows icon at build time:
// windows-icon.go OUT [STYLE]. The picture is the project's PNG, or the tray
// icon in STYLE (shared/trayicon). Vista and newer support PNG images inside an
// ICO directory.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"log"
	"os"

	"golang.org/x/image/draw"

	"github.com/lugvitc/whats4linux/shared/trayicon"
)

func main() {
	picture, err := os.ReadFile("build/appicon.png")
	if len(os.Args) > 2 {
		picture = trayicon.Image(os.Args[2])
	}
	if err != nil {
		log.Fatal(err)
	}
	src, err := png.Decode(bytes.NewReader(picture))
	if err != nil {
		log.Fatal(err)
	}

	sizes := []int{16, 20, 24, 32, 40, 48, 64, 96, 128, 256}
	dir := make([]byte, 6+16*len(sizes))
	binary.LittleEndian.PutUint16(dir[2:], 1)
	binary.LittleEndian.PutUint16(dir[4:], uint16(len(sizes)))
	var data bytes.Buffer
	for i, size := range sizes {
		img := image.NewRGBA(image.Rect(0, 0, size, size))
		draw.CatmullRom.Scale(img, img.Bounds(), src, src.Bounds(), draw.Src, nil)
		start := data.Len()
		if err := png.Encode(&data, img); err != nil {
			log.Fatal(err)
		}
		e := dir[6+i*16:]
		e[0], e[1] = byte(size), byte(size) // 0 denotes 256 pixels
		binary.LittleEndian.PutUint16(e[4:], 1)
		binary.LittleEndian.PutUint16(e[6:], 32)
		binary.LittleEndian.PutUint32(e[8:], uint32(data.Len()-start))
		binary.LittleEndian.PutUint32(e[12:], uint32(len(dir)+start))
	}
	if err := os.WriteFile(os.Args[1], append(dir, data.Bytes()...), 0644); err != nil {
		log.Fatal(err)
	}
}

//go:build ignore

// Generate the multi-resolution Windows icons at build time. Vista and newer
// support PNG images inside an ICO directory.
//
//	windows-icon.go APP.ico           the app icon, from the project's PNG
//	windows-icon.go APP.ico APP.rc    also the other looks of the tray icon, next
//	                                  to it, and the resource script that numbers
//	                                  them all from 1 in the order of trayicon.Styles
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"

	"github.com/lugvitc/whats4linux/shared/trayicon"
)

func main() {
	app, err := os.ReadFile("build/appicon.png")
	if err != nil {
		log.Fatal(err)
	}
	out := filepath.ToSlash(os.Args[1])
	if len(os.Args) == 2 {
		writeIcon(out, app)
		return
	}
	var rc strings.Builder
	for i, style := range trayicon.Styles {
		file, picture := path.Join(path.Dir(out), style+".ico"), trayicon.Image(style)
		if picture == nil { // the app's own icon
			file, picture = out, app
		}
		writeIcon(file, picture)
		fmt.Fprintf(&rc, "%d ICON \"%s\"\n", i+1, file)
	}
	if err := os.WriteFile(os.Args[2], []byte(rc.String()), 0o644); err != nil {
		log.Fatal(err)
	}
}

// writeIcon writes the PNG picture as an icon file.
func writeIcon(out string, picture []byte) {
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
	if err := os.WriteFile(out, append(dir, data.Bytes()...), 0644); err != nil {
		log.Fatal(err)
	}
}

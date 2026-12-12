// Command gen writes the Go-generated media test files into the current
// directory (see ../README):
//
//	cd internal/ui/gtk/testdata/media && go run ./gen
package main

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"log"
	"os"
)

func main() {
	write("exif6.jpg", exif6())
	write("alpha.png", alphaPNG())
	write("bomb.png", bombPNG())
}

func write(name string, data []byte) {
	if err := os.WriteFile(name, data, 0o644); err != nil {
		log.Fatal(err)
	}
}

// exif6 is a 64×32 JPEG, left half red and right half blue, tagged with
// EXIF orientation 6 (rotate 90° clockwise to display: 32×64, red on top).
func exif6() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 64; x++ {
			c := color.RGBA{0xFF, 0, 0, 0xFF}
			if x >= 32 {
				c = color.RGBA{0, 0, 0xFF, 0xFF}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		log.Fatal(err)
	}
	raw := buf.Bytes()
	// TIFF (little endian): header, IFD0 with one entry (Orientation=6).
	var tiff bytes.Buffer
	tiff.WriteString("II*\x00")
	le := binary.LittleEndian
	_ = binary.Write(&tiff, le, uint32(8))      // IFD0 offset
	_ = binary.Write(&tiff, le, uint16(1))      // entries
	_ = binary.Write(&tiff, le, uint16(0x0112)) // Orientation
	_ = binary.Write(&tiff, le, uint16(3))      // SHORT
	_ = binary.Write(&tiff, le, uint32(1))      // count
	_ = binary.Write(&tiff, le, uint16(6))      // value
	_ = binary.Write(&tiff, le, uint16(0))      // padding
	_ = binary.Write(&tiff, le, uint32(0))      // next IFD
	payload := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	app1 := []byte{0xFF, 0xE1, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}
	out := append([]byte{}, raw[:2]...) // SOI
	out = append(out, app1...)
	out = append(out, payload...)
	return append(out, raw[2:]...)
}

// alphaPNG is a 16×16 NRGBA PNG: (0,0) is red at alpha 128, the rest a
// horizontal alpha ramp of green.
func alphaPNG() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetNRGBA(x, y, color.NRGBA{0, 0xFF, 0, uint8(x * 17)})
		}
	}
	img.SetNRGBA(0, 0, color.NRGBA{0xFF, 0, 0, 128})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		log.Fatal(err)
	}
	return buf.Bytes()
}

// bombPNG is a PNG whose header claims 100000×100000 RGBA pixels (40 GB
// decoded) with a tiny, truncated IDAT: decoders must refuse it from the
// header alone.
func bombPNG() []byte {
	var buf bytes.Buffer
	buf.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], 100000)
	binary.BigEndian.PutUint32(ihdr[4:], 100000)
	ihdr[8], ihdr[9] = 8, 6 // 8-bit RGBA
	chunk(&buf, "IHDR", ihdr)
	chunk(&buf, "IDAT", []byte{0x78, 0x9c, 0x63, 0x00, 0x00, 0x00, 0x01, 0x00, 0x01})
	chunk(&buf, "IEND", nil)
	return buf.Bytes()
}

func chunk(buf *bytes.Buffer, typ string, data []byte) {
	_ = binary.Write(buf, binary.BigEndian, uint32(len(data)))
	crc := crc32.NewIEEE()
	crc.Write([]byte(typ))
	crc.Write(data)
	buf.WriteString(typ)
	buf.Write(data)
	_ = binary.Write(buf, binary.BigEndian, crc.Sum32())
}

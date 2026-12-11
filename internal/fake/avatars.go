package fake

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
)

const avatarSize = 96

var avatarPalette = []color.RGBA{
	{0x1F, 0x8A, 0x70, 0xFF},
	{0x3B, 0x6E, 0xD9, 0xFF},
	{0xC2, 0x4D, 0x7B, 0xFF},
	{0xD9, 0x82, 0x2B, 0xFF},
	{0x7A, 0x4F, 0xC9, 0xFF},
}

// writeAvatar renders a deterministic avatar (solid colour with a diagonal
// stripe) for id into dir and returns the file path.
func writeAvatar(dir, id string, variant int) (string, error) {
	base := avatarPalette[variant%len(avatarPalette)]
	stripe := color.RGBA{
		R: lighten(base.R), G: lighten(base.G), B: lighten(base.B), A: 0xFF,
	}
	img := image.NewRGBA(image.Rect(0, 0, avatarSize, avatarSize))
	for y := 0; y < avatarSize; y++ {
		for x := 0; x < avatarSize; x++ {
			d := x - y
			if d < 0 {
				d = -d
			}
			if d < 14 {
				img.SetRGBA(x, y, stripe)
			} else {
				img.SetRGBA(x, y, base)
			}
		}
	}
	name := strings.Map(func(r rune) rune {
		if r == '@' || r == '.' || r == '-' || r == '_' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return r
		}
		return '_'
	}, id)
	path := filepath.Join(dir, fmt.Sprintf("%s-%d.png", name, variant))
	f, err := os.CreateTemp(dir, ".avatar-*.tmp")
	if err != nil {
		return "", fmt.Errorf("fake: create avatar: %w", err)
	}
	tmp := f.Name()
	if err := png.Encode(f, img); err != nil {
		f.Close()
		os.Remove(tmp)
		return "", fmt.Errorf("fake: encode avatar: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("fake: close avatar: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("fake: rename avatar: %w", err)
	}
	return path, nil
}

func lighten(v uint8) uint8 { return v + (255-v)/2 }

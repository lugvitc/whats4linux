package gtkui

import (
	"errors"
	"fmt"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	qrMinSize = 128
	qrMaxSize = 1024
)

// qrPNG renders code as a square black-on-white QR PNG with a quiet zone.
// size is clamped to [qrMinSize, qrMaxSize].
func qrPNG(code string, size int) ([]byte, error) {
	if code == "" {
		return nil, errors.New("empty QR code")
	}
	size = min(max(size, qrMinSize), qrMaxSize)
	data, err := qrcode.Encode(code, qrcode.Medium, size)
	if err != nil {
		return nil, fmt.Errorf("encode QR: %w", err)
	}
	return data, nil
}

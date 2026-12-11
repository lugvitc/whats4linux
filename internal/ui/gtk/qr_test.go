package gtkui

import (
	"bytes"
	"image/png"
	"strings"
	"testing"
)

func TestQRPNG(t *testing.T) {
	cases := []struct {
		name     string
		code     string
		size     int
		wantSize int
		wantErr  bool
	}{
		{"normal", "2@abc,def,ghi", 264, 264, false},
		{"clamped low", "2@abc", 50, 128, false},
		{"clamped high", "2@abc", 5000, 1024, false},
		{"zero", "2@abc", 0, 128, false},
		{"negative", "2@abc", -10, 128, false},
		{"min boundary", "2@abc", 128, 128, false},
		{"max boundary", "2@abc", 1024, 1024, false},
		{"long code", strings.Repeat("x", 1000), 264, 264, false},
		{"empty", "", 264, 0, true},
		{"too long", strings.Repeat("x", 10000), 264, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := qrPNG(tc.code, tc.size)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("not a PNG: %v", err)
			}
			if b := img.Bounds(); b.Dx() != tc.wantSize || b.Dy() != tc.wantSize {
				t.Fatalf("size = %dx%d, want %d", b.Dx(), b.Dy(), tc.wantSize)
			}
		})
	}
}

func TestQRPNGQuietZoneIsWhite(t *testing.T) {
	data, err := qrPNG("2@abc", 264)
	if err != nil {
		t.Fatal(err)
	}
	img, _ := png.Decode(bytes.NewReader(data))
	r, g, b, _ := img.At(0, 0).RGBA()
	if r != 0xffff || g != 0xffff || b != 0xffff {
		t.Fatalf("corner pixel not white: %x %x %x", r, g, b)
	}
}

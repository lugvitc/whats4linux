package view

import (
	"crypto/sha1"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Palettes copied verbatim from frontend/src/lib/utils.ts.
var (
	avatarLight = [...]string{
		"#E5CDB0", "#A8E0B8", "#7EC4E8", "#F0B4B4", "#C9B8E8", "#F5D08A", "#9DD9D0", "#E8B8D0",
		"#B8D4A8", "#A8C8E8", "#E8C8A0", "#D0E8A8", "#D8B8E0", "#A8D8E8", "#E8D0B8", "#B8E0D0",
	}
	avatarDark = [...]string{
		"#C4A882", "#6FB88A", "#5A9EC4", "#C47A7A", "#9A88C4", "#C4A85A", "#6BB0A8", "#C488A8",
		"#88B078", "#7898C4", "#C4A878", "#A0B878", "#A888B8", "#78B0C4", "#C4B090", "#88B8A8",
	}
)

// colorIndex mirrors the TS colorIndex: SHA-1 over the low byte of each UTF-16
// code unit (charCodeAt & 0xff), first 4 bytes big-endian, modulo palette size.
func colorIndex(id string, n int) int {
	if id == "" {
		return 0
	}
	units := utf16.Encode([]rune(id))
	b := make([]byte, len(units))
	for i, u := range units {
		b[i] = byte(u & 0xff)
	}
	h := sha1.Sum(b)
	v := uint32(h[0])<<24 | uint32(h[1])<<16 | uint32(h[2])<<8 | uint32(h[3])
	return int(v % uint32(n))
}

// AvatarColor returns the "#rrggbb" placeholder colour for a JID.
func AvatarColor(id string, dark bool) string {
	if dark {
		return avatarDark[colorIndex(id, len(avatarDark))]
	}
	return avatarLight[colorIndex(id, len(avatarLight))]
}

// Initials returns the upper-cased first rune of the first two words of name,
// or "?" when name has no words.
func Initials(name string) string {
	var sb strings.Builder
	for i, w := range strings.Fields(name) {
		if i == 2 {
			break
		}
		r := []rune(w)[0]
		sb.WriteRune(unicode.ToUpper(r))
	}
	if sb.Len() == 0 {
		return "?"
	}
	return sb.String()
}

package view

import (
	"crypto/sha1"
	"encoding/binary"
)

// senderColors is copied verbatim from internal/misc/colorHash.go
// (profileColors), which the web UI uses for group sender names.
var senderColors = [...]string{
	"#D38F29", "#4CAF50", "#4A90E2",
	"#DF3D3E", "#FF5722", "#03A9F4",
	"#9C27B0", "#009688", "#E542A3",
	"#A9006E", "#D81B60", "#5E35B1",
	"#3949AB", "#1E88E5", "#039BE5",
	"#00ACC1", "#00897B", "#43A047",
	"#7CB342", "#C0CA33", "#FDD835",
	"#FFB300", "#FB8C00", "#F4511E",
	"#6D4C41", "#757575",
}

// SenderColor returns the "#RRGGBB" name color for a group sender JID, the
// same in both themes. It mirrors misc.GetProfileColor: SHA-1 of the raw
// JID bytes, first 4 bytes big-endian, modulo the palette size.
func SenderColor(jid string) string {
	h := sha1.Sum([]byte(jid))
	return senderColors[binary.BigEndian.Uint32(h[:4])%uint32(len(senderColors))]
}

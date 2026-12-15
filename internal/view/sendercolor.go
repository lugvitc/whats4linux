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
	return senderColors[senderColorIndex(jid)]
}

func senderColorIndex(jid string) uint32 {
	h := sha1.Sum([]byte(jid))
	return binary.BigEndian.Uint32(h[:4]) % uint32(len(senderColors))
}

// Keep each sender's hue stable across themes, using deeper inks on light
// bubbles and brighter tints on charcoal and green. Order follows senderColors.
var senderTextColors = [len(senderColors)]struct{ light, dark string }{
	{"#895000", "#ffc470"}, {"#236839", "#7ad895"}, {"#205a96", "#89bcff"},
	{"#a83140", "#ff989d"}, {"#a33c17", "#ffa17b"}, {"#00618c", "#70cfff"},
	{"#80369a", "#df9dff"}, {"#00695e", "#63ddc5"}, {"#a02e70", "#ff99d2"},
	{"#8d225e", "#f99fc5"}, {"#a02558", "#ff94b3"}, {"#623b9c", "#c6a4ff"},
	{"#404b9a", "#a6b4ff"}, {"#155694", "#84beff"}, {"#00618a", "#69ccfa"},
	{"#006479", "#60d7eb"}, {"#006555", "#68dbc4"}, {"#216538", "#75db9e"},
	{"#456516", "#a9dc76"}, {"#636013", "#d6df78"}, {"#755800", "#f4db78"},
	{"#805100", "#ffca69"}, {"#984500", "#ffb56c"}, {"#a03a23", "#ffa088"},
	{"#794539", "#eab69f"}, {"#4c5b65", "#c0cdd5"},
}

func SenderTextColor(jid string, dark bool) string {
	pair := senderTextColors[senderColorIndex(jid)]
	if dark {
		return pair.dark
	}
	return pair.light
}

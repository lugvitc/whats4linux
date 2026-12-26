package gtkui

import (
	"fmt"

	"github.com/lugvitc/whats4linux/internal/accounts"
	"github.com/lugvitc/whats4linux/internal/i18n"
)

// formatWindowTitle builds the window title reflecting account name and unread count.
func formatWindowTitle(accountID, accountName string, unread int) string {
	base := i18n.T("WhatsApp")
	if id := accounts.NormalizeID(accountID); id != accounts.DefaultID && accountName != "" {
		base = fmt.Sprintf("%s — %s", base, accountName)
	}
	if unread > 0 {
		label := fmt.Sprintf("%d", unread)
		if unread > 99 {
			label = "99+"
		}
		return fmt.Sprintf("(%s) %s", label, base)
	}
	return base
}

// formatTrayTip builds the tray tooltip reflecting account name and unread count.
func formatTrayTip(accountID, accountName string, unread int) string {
	base := "Whats4Linux"
	if id := accounts.NormalizeID(accountID); id != accounts.DefaultID && accountName != "" {
		base = fmt.Sprintf("Whats4Linux (%s)", accountName)
	}
	if unread > 0 {
		if unread > 99 {
			return fmt.Sprintf("%s — 99+ unread", base)
		}
		return fmt.Sprintf("%s — %d unread", base, unread)
	}
	return base
}

// badgeGlyphs are clean 5x7 bitmap glyphs for crisp icon badge digits (0-9, +).
var badgeGlyphs = map[rune][7]uint8{
	'0': {0b01110, 0b10001, 0b10011, 0b10101, 0b11001, 0b10001, 0b01110},
	'1': {0b00100, 0b01100, 0b00100, 0b00100, 0b00100, 0b00100, 0b01110},
	'2': {0b01110, 0b10001, 0b00001, 0b00110, 0b01000, 0b10000, 0b11111},
	'3': {0b11110, 0b00001, 0b00001, 0b01110, 0b00001, 0b00001, 0b11110},
	'4': {0b00010, 0b00110, 0b01010, 0b10010, 0b11111, 0b00010, 0b00010},
	'5': {0b11111, 0b10000, 0b11110, 0b00001, 0b00001, 0b10001, 0b01110},
	'6': {0b00110, 0b01000, 0b10000, 0b11110, 0b10001, 0b10001, 0b01110},
	'7': {0b11111, 0b00001, 0b00010, 0b00100, 0b01000, 0b01000, 0b01000},
	'8': {0b01110, 0b10001, 0b10001, 0b01110, 0b10001, 0b10001, 0b01110},
	'9': {0b01110, 0b10001, 0b10001, 0b01111, 0b00001, 0b00010, 0b01100},
	'+': {0b00000, 0b00100, 0b00100, 0b11111, 0b00100, 0b00100, 0b00000},
}

func appIconBadgeText(unread int) string {
	if unread <= 0 {
		return ""
	}
	if unread > 99 {
		return "99+"
	}
	return fmt.Sprintf("%d", unread)
}

func putBGRA(buf []byte, size, x, y int, r, g, b, a uint8) {
	if x < 0 || y < 0 || x >= size || y >= size || a == 0 {
		return
	}
	i := (y*size + x) * 4
	if a == 255 || buf[i+3] == 0 {
		buf[i+0] = b
		buf[i+1] = g
		buf[i+2] = r
		buf[i+3] = a
		return
	}
	af := float32(a) / 255.0
	da := float32(buf[i+3]) / 255.0
	oa := af + da*(1-af)
	buf[i+0] = uint8((float32(b)*af + float32(buf[i+0])*da*(1-af)) / oa)
	buf[i+1] = uint8((float32(g)*af + float32(buf[i+1])*da*(1-af)) / oa)
	buf[i+2] = uint8((float32(r)*af + float32(buf[i+2])*da*(1-af)) / oa)
	buf[i+3] = uint8(oa * 255.0)
}

func drawCircleBGRA(buf []byte, size int, cx, cy, radius float32, r, g, b uint8) {
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx := float32(x) + 0.5 - cx
			dy := float32(y) + 0.5 - cy
			d := sqrtf32(dx*dx + dy*dy)
			if d <= radius-0.5 {
				putBGRA(buf, size, x, y, r, g, b, 255)
			} else if d < radius+0.5 {
				cov := radius + 0.5 - d
				putBGRA(buf, size, x, y, r, g, b, uint8(cov*255))
			}
		}
	}
}

func drawGlyphTextBGRA(buf []byte, size int, cx, cy int, text string, scale int, r, g, b uint8) {
	if text == "" {
		return
	}
	charW := 5 * scale
	gap := scale
	totalW := len(text)*charW + (len(text)-1)*gap
	totalH := 7 * scale
	startX := cx - totalW/2
	startY := cy - totalH/2
	for idx, ch := range text {
		glyph, ok := badgeGlyphs[ch]
		if !ok {
			continue
		}
		ox := startX + idx*(charW+gap)
		for row := 0; row < 7; row++ {
			bits := glyph[row]
			for col := 0; col < 5; col++ {
				if (bits>>(4-col))&1 == 1 {
					for sy := 0; sy < scale; sy++ {
						for sx := 0; sx < scale; sx++ {
							putBGRA(buf, size, ox+col*scale+sx, startY+row*scale+sy, r, g, b, 255)
						}
					}
				}
			}
		}
	}
}

func sqrtf32(x float32) float32 {
	if x <= 0 {
		return 0
	}
	z := x
	for i := 0; i < 6; i++ {
		z = 0.5 * (z + x/z)
	}
	return z
}

// renderOverlayBadgeBGRA returns a size×size BGRA red circular badge with white unread count.
func renderOverlayBadgeBGRA(size, unread int) []byte {
	buf := make([]byte, size*size*4)
	if unread <= 0 {
		return buf
	}
	text := appIconBadgeText(unread)
	cx := float32(size) / 2
	cy := float32(size) / 2
	drawCircleBGRA(buf, size, cx, cy, cx-0.5, 0xFF, 0xFF, 0xFF)
	drawCircleBGRA(buf, size, cx, cy, cx-2.0, 0xE5, 0x39, 0x35)
	scale := 2
	if len(text) == 1 {
		scale = 3
	} else if len(text) >= 3 {
		scale = 1
	}
	drawGlyphTextBGRA(buf, size, size/2, size/2, text, scale, 0xFF, 0xFF, 0xFF)
	return buf
}

// renderTrayIconBGRA returns a size×size BGRA app icon tinted with the account's
// color and overlaid with a red notification count badge when unread > 0.
func renderTrayIconBGRA(size int, hexColor string, unread int) []byte {
	buf := make([]byte, size*size*4)
	r, g, b := accounts.ParseHexRGB(hexColor)
	cx := float32(size) / 2
	cy := float32(size) / 2
	drawCircleBGRA(buf, size, cx, cy, cx-1.0, r, g, b)
	// Crisp white inner chat bubble mark.
	drawCircleBGRA(buf, size, cx, cy, cx*0.52, 0xFF, 0xFF, 0xFF)
	drawCircleBGRA(buf, size, cx, cy, cx*0.38, r, g, b)
	if unread > 0 {
		text := appIconBadgeText(unread)
		br := float32(size) * 0.34
		bcx := float32(size) - br - 0.5
		bcy := br + 0.5
		drawCircleBGRA(buf, size, bcx, bcy, br+0.5, 0xFF, 0xFF, 0xFF)
		drawCircleBGRA(buf, size, bcx, bcy, br-0.8, 0xE5, 0x39, 0x35)
		scale := 1
		if len(text) == 1 && size >= 24 {
			scale = 2
		}
		drawGlyphTextBGRA(buf, size, int(bcx), int(bcy), text, scale, 0xFF, 0xFF, 0xFF)
	}
	return buf
}

// setUnreadBadge updates the window title, taskbar overlay badge, and tray icon.
func (u *ui) setUnreadBadge(unread int) {
	if u == nil {
		return
	}
	if u.window != nil {
		u.window.SetTitle(formatWindowTitle(u.opts.AccountID, u.opts.AccountName, unread))
	}
	applyAppIconBadge(u, unread)
}

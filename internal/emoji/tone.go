package emoji

import "strings"

// Tone is a Fitzpatrick skin tone; ToneNone is the default yellow.
type Tone uint8

const (
	ToneNone        Tone = iota
	ToneLight            // U+1F3FB
	ToneMediumLight      // U+1F3FC
	ToneMedium           // U+1F3FD
	ToneMediumDark       // U+1F3FE
	ToneDark             // U+1F3FF
)

// Tones lists every tone in picker order, ToneNone first.
func Tones() []Tone {
	return []Tone{ToneNone, ToneLight, ToneMediumLight, ToneMedium, ToneMediumDark, ToneDark}
}

// toneColors are emoji-picker-react's skin tone swatch colours.
var toneColors = [...]string{"#ffd225", "#ffdfbd", "#e9c197", "#c88e62", "#a86637", "#60463a"}

// Valid reports whether t is one of the six tones.
func (t Tone) Valid() bool { return t <= ToneDark }

// Color is the "#rrggbb" swatch of t for the skin-tone button; invalid tones
// use ToneNone's colour.
func (t Tone) Color() string {
	if !t.Valid() {
		t = ToneNone
	}
	return toneColors[t]
}

const (
	vs16        = '️'
	firstToneCP = 0x1F3FB
	lastToneCP  = 0x1F3FF
)

func isModifier(r rune) bool { return r >= firstToneCP && r <= lastToneCP }

// baseKey strips variation selector 16 and skin-tone modifiers: the key under
// which every variant of an emoji is indexed.
func baseKey(s string) string {
	if !strings.ContainsRune(s, vs16) && !strings.ContainsFunc(s, isModifier) {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		if r != vs16 && !isModifier(r) {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// Toneable reports whether e has skin-tone variants.
func (e Emoji) Toneable() bool { return e.toned[0] != "" }

// WithTone returns the exact fully-qualified sequence of e in tone t; Char for
// ToneNone, invalid tones and non-toneable emojis.
func (e Emoji) WithTone(t Tone) string {
	if t == ToneNone || !t.Valid() || !e.Toneable() {
		return e.Char
	}
	return e.toned[t-1]
}

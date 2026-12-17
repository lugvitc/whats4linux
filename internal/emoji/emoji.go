// Package emoji holds the embedded Unicode emoji dataset (Emoji 15.1 +
// CLDR 44 English annotations, Unicode License v3, see data/LICENSE-UNICODE.txt)
// and the pure logic behind the emoji tray: categories, search, skin tones,
// recents and the virtualised grid layout. It has no GTK or cgo dependency.
package emoji

//go:generate go run ./gen/main.go -out data/emoji.tsv

import (
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

//go:embed data/emoji.tsv
var rawData string

// Category is an emoji tray section; the numeric order is the picker order.
type Category int

const (
	Recent        Category = iota // "Frequently Used" (emoji-picker-react label)
	SmileysPeople                 // emoji-test groups "Smileys & Emotion" + "People & Body"
	AnimalsNature
	FoodDrink
	TravelPlaces
	Activities
	Objects
	Symbols
	Flags
)

// numCategories is the number of categories including Recent.
const numCategories = int(Flags) + 1

// CategoryInfo describes a category for the tray navigation. Label is the
// English msgid; the UI translates it with i18n.T.
type CategoryInfo struct {
	ID    Category
	Label string
}

var categoryLabels = [numCategories]string{
	Recent:        "Frequently Used",
	SmileysPeople: "Smileys & People",
	AnimalsNature: "Animals & Nature",
	FoodDrink:     "Food & Drink",
	TravelPlaces:  "Travel & Places",
	Activities:    "Activities",
	Objects:       "Objects",
	Symbols:       "Symbols",
	Flags:         "Flags",
}

// Categories returns every category in picker order, Recent first.
func Categories() []CategoryInfo {
	out := make([]CategoryInfo, numCategories)
	for i, l := range categoryLabels {
		out[i] = CategoryInfo{ID: Category(i), Label: l}
	}
	return out
}

func (c Category) valid() bool { return c >= Recent && c <= Flags }

// Emoji is one picker entry: a fully-qualified base sequence with its
// toned variants folded in.
type Emoji struct {
	Char     string   // fully-qualified base sequence
	Name     string   // CLDR short name, lower case
	Keywords []string // CLDR annotations, lower case; shared, do not modify
	Category Category
	toned    [5]string // exact fully-qualified toned sequences from emoji-test.txt; "" = not toneable
}

// QuickReactions are the six reactions of the quick bar (React WHATSAPP_REACTIONS).
var QuickReactions = []string{"👍", "❤️", "😂", "😮", "😢", "🙏"}

type dataset struct {
	all    []Emoji
	text   []string // folded "name\x00kw\x00kw…" per emoji, parallel to all
	byKey  map[string]int
	ranges [numCategories][2]int // [start, end) into all; data is grouped by category
}

var (
	loadOnce sync.Once
	data     *dataset
)

func get() *dataset {
	loadOnce.Do(func() { data = mustParse(rawData) })
	return data
}

func mustParse(s string) *dataset {
	d, err := parse(s)
	if err != nil {
		panic("emoji: embedded data: " + err.Error())
	}
	return d
}

var errData = errors.New("malformed emoji data")

// parse reads the generated TSV. Lines must be grouped by ascending category.
func parse(s string) (*dataset, error) {
	d := &dataset{byKey: make(map[string]int, 2048)}
	last := Recent
	for n, line := range strings.Split(s, "\n") {
		// Windows checkouts may embed CRLF. Keep the final tab, which
		// denotes an empty skin-tone field for most emoji.
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		e, err := parseLine(line)
		if err != nil {
			return nil, fmt.Errorf("%w: line %d: %v", errData, n+1, err)
		}
		if e.Category < last {
			return nil, fmt.Errorf("%w: line %d: category order", errData, n+1)
		}
		key := baseKey(e.Char)
		if _, dup := d.byKey[key]; dup || key == "" {
			return nil, fmt.Errorf("%w: line %d: duplicate %q", errData, n+1, e.Char)
		}
		if e.Category != last {
			d.ranges[e.Category][0] = len(d.all)
			last = e.Category
		}
		d.byKey[key] = len(d.all)
		d.all = append(d.all, e)
		d.ranges[e.Category][1] = len(d.all)
		d.text = append(d.text, fold(e.Name+"\x00"+strings.Join(e.Keywords, "\x00")))
	}
	if len(d.all) == 0 {
		return nil, fmt.Errorf("%w: empty", errData)
	}
	return d, nil
}

func parseLine(line string) (Emoji, error) {
	f := strings.Split(line, "\t")
	if len(f) != 5 {
		return Emoji{}, errors.New("want 5 fields")
	}
	c, err := strconv.Atoi(f[0])
	if err != nil || Category(c) <= Recent || !Category(c).valid() {
		return Emoji{}, fmt.Errorf("bad category %q", f[0])
	}
	if f[1] == "" || f[2] == "" || !utf8.ValidString(line) {
		return Emoji{}, errors.New("empty char/name or invalid UTF-8")
	}
	e := Emoji{Char: f[1], Name: f[2], Category: Category(c)}
	if f[3] != "" {
		e.Keywords = strings.Split(f[3], "|")
	}
	if f[4] != "" {
		t := strings.Split(f[4], "|")
		if len(t) != len(e.toned) {
			return Emoji{}, errors.New("want 5 toned variants")
		}
		copy(e.toned[:], t)
	}
	return e, nil
}

// All returns every emoji in picker order. The slice is a fresh copy; the
// dataset itself is never mutated.
func All() []Emoji { return slices.Clone(get().all) }

// ByCategory returns the emojis of c in picker order; Recent (whose content
// comes from State) and unknown categories return nil.
func ByCategory(c Category) []Emoji {
	if c == Recent || !c.valid() {
		return nil
	}
	d := get()
	r := d.ranges[c]
	return slices.Clone(d.all[r[0]:r[1]])
}

// maxSeqBytes bounds Lookup input; the longest RGI sequence is ~35 bytes.
const maxSeqBytes = 64

// Lookup maps any fully-qualified, minimally-qualified, unqualified or toned
// variant to its base emoji (FE0F and skin-tone modifiers are ignored).
func Lookup(s string) (Emoji, bool) {
	if s == "" || len(s) >= maxSeqBytes {
		return Emoji{}, false
	}
	d := get()
	i, ok := d.byKey[baseKey(s)]
	if !ok {
		return Emoji{}, false
	}
	return d.all[i], true
}

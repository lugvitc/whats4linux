package emoji

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDataIntegrity(t *testing.T) {
	all := All()
	if len(all) < 1800 {
		t.Fatalf("got %d emojis, want ≥ 1800", len(all))
	}
	seen := map[string]bool{}
	perCat := map[Category]int{}
	toneable := 0
	prev := Recent
	for _, e := range all {
		if !utf8.ValidString(e.Char) || !utf8.ValidString(e.Name) {
			t.Errorf("invalid UTF-8: %q %q", e.Char, e.Name)
		}
		if seen[e.Char] {
			t.Errorf("duplicate %q", e.Char)
		}
		seen[e.Char] = true
		if e.Category < prev {
			t.Errorf("%q: category %d after %d", e.Char, e.Category, prev)
		}
		prev = e.Category
		perCat[e.Category]++
		if e.Name != strings.ToLower(e.Name) {
			t.Errorf("%q: name %q not lower case", e.Char, e.Name)
		}
		for _, k := range e.Keywords {
			if k == "" || k != strings.ToLower(k) {
				t.Errorf("%q: keyword %q", e.Char, k)
			}
		}
		// No Component entries: lone skin tones or hair components.
		if r, n := utf8.DecodeRuneInString(e.Char); n == len(e.Char) && (isModifier(r) || (r >= 0x1F9B0 && r <= 0x1F9B3)) {
			t.Errorf("component %q present", e.Char)
		}
		if strings.ContainsFunc(e.Char, isModifier) {
			t.Errorf("base %q contains a skin modifier", e.Char)
		}
		if !e.Toneable() {
			continue
		}
		toneable++
		for i, s := range e.toned {
			want := rune(firstToneCP + i)
			for _, r := range s {
				if isModifier(r) && r != want {
					t.Errorf("%q tone %d contains %U", e.Char, i+1, r)
				}
			}
			if !strings.ContainsRune(s, want) || baseKey(s) != baseKey(e.Char) {
				t.Errorf("%q tone %d = %q", e.Char, i+1, s)
			}
		}
	}
	for _, c := range Categories() {
		if c.ID == Recent {
			if perCat[Recent] != 0 || ByCategory(Recent) != nil {
				t.Error("Recent must be empty in the dataset")
			}
			continue
		}
		if perCat[c.ID] == 0 || len(ByCategory(c.ID)) != perCat[c.ID] {
			t.Errorf("category %d: %d emojis, ByCategory %d", c.ID, perCat[c.ID], len(ByCategory(c.ID)))
		}
	}
	if toneable < 250 {
		t.Errorf("only %d toneable emojis", toneable)
	}
	for _, q := range QuickReactions {
		if e, ok := Lookup(q); !ok || e.Char != q {
			t.Errorf("quick reaction %q is not a base emoji", q)
		}
	}
}

func TestParseWindowsLineEndings(t *testing.T) {
	lf := strings.ReplaceAll(rawData, "\r\n", "\n")
	want, err := parse(lf)
	if err != nil {
		t.Fatal(err)
	}
	got, err := parse(strings.ReplaceAll(lf, "\n", "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("CRLF changed emoji, search or skin-tone data")
	}
}

func TestParse(t *testing.T) {
	good := "1\t😀\tgrinning face\tface|grin\t\n1\t👍\tthumbs up\tup\ta|b|c|d|e\n\n8\t🏁\tflag\t\t\n"
	d, err := parse(good)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.all) != 3 || d.ranges[SmileysPeople] != [2]int{0, 2} || d.ranges[Flags] != [2]int{2, 3} {
		t.Fatalf("parsed %+v", d.ranges)
	}
	if d.all[2].Keywords != nil || d.all[1].toned[4] != "e" {
		t.Fatalf("fields %+v", d.all)
	}
	bad := map[string]string{
		"empty":         "",
		"fields":        "1\t😀\tname\n",
		"category":      "x\t😀\tname\t\t\n",
		"recent":        "0\t😀\tname\t\t\n",
		"too big":       "9\t😀\tname\t\t\n",
		"no char":       "1\t\tname\t\t\n",
		"no name":       "1\t😀\t\t\t\n",
		"utf8":          "1\t\xff\tname\t\t\n",
		"tones":         "1\t😀\tname\t\ta|b\n",
		"order":         "2\t😀\ta\t\t\n1\t😁\tb\t\t\n",
		"duplicate":     "1\t❤️\ta\t\t\n1\t❤\tb\t\t\n",
		"only modifier": "1\t🏻\ta\t\t\n",
	}
	for name, s := range bad {
		if _, err := parse(s); !errors.Is(err, errData) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestMustParsePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("no panic")
		}
	}()
	mustParse("garbage")
}

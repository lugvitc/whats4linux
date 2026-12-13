package model

import (
	"strings"
	"sync"
	"testing"
)

func TestFoldSearch(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"Hello", "hello"},
		{"STRASSE", "strasse"},
		{"Straße", "strasse"},
		{"ẞ", "ss"},
		{"Ⱥ", "ⱥ"},
		{"K", "k"}, // KELVIN SIGN
		{"İ", "i\u0307"},
		{"Cafe\u0301", "caf\u00e9"},
		{"CAFÉ", "café"},
		{"ΣΑΣ", "σασ"},
		{"😀 ok", "😀 ok"},
		{"a\xffb", "a\xffb"}, // invalid bytes pass through
	}
	for _, c := range cases {
		if got := FoldSearch(c.in); got != c.want {
			t.Errorf("FoldSearch(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if strings.Contains(FoldSearch("café"), FoldSearch("cafe")) {
		t.Error("accents must still count")
	}
}

func TestFoldSearchConcurrent(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				if FoldSearch("STRAßE") != "strasse" {
					t.Error("concurrent fold differs")
					return
				}
			}
		}()
	}
	wg.Wait()
}

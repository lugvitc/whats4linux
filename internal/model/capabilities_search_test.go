package model

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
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

func TestSearchQueryEmpty(t *testing.T) {
	at := time.Unix(100, 0)
	empty := []SearchQuery{{}, {ChatID: "c"}, {Term: " \t\n"}, {Limit: 5}}
	for _, q := range empty {
		if !q.Empty() {
			t.Errorf("%+v: not empty", q)
		}
	}
	full := []SearchQuery{{Term: "x"}, {Sender: SenderSelf}, {Sender: "1@s.whatsapp.net"}, {From: at}, {Before: at}}
	for _, q := range full {
		if q.Empty() {
			t.Errorf("%+v: empty", q)
		}
	}
}

// searchStub proves the interfaces are implementable as documented.
type searchStub struct{}

func (searchStub) SearchMessages(context.Context, SearchQuery) ([]Message, error) { return nil, nil }
func (searchStub) SearchSenders(context.Context, string) ([]SearchSender, error)  { return nil, nil }
func (searchStub) MessagesAround(context.Context, string, string, int) ([]Message, bool, bool, error) {
	return nil, true, false, nil
}
func (searchStub) MessagesAfter(context.Context, string, int, Cursor) ([]Message, bool, error) {
	return nil, false, nil
}

var (
	_ MessageSearcher = searchStub{}
	_ MessageWindower = searchStub{}
)

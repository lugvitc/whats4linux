package emoji

import (
	"sync"
	"testing"
)

func TestByCategoryInvalid(t *testing.T) {
	for _, c := range []Category{-1, Flags + 1, 100} {
		if ByCategory(c) != nil {
			t.Errorf("ByCategory(%d) != nil", c)
		}
	}
}

func TestAllIsCopy(t *testing.T) {
	a := All()
	orig := a[0].Char
	a[0].Char = "x"
	ByCategory(SmileysPeople)[0].Char = "y"
	if All()[0].Char != orig || ByCategory(SmileysPeople)[0].Char != orig {
		t.Fatal("dataset mutated through a returned slice")
	}
}

func TestCategoriesOrder(t *testing.T) {
	cs := Categories()
	if len(cs) != 9 {
		t.Fatalf("got %d categories", len(cs))
	}
	want := []string{"Frequently Used", "Smileys & People", "Animals & Nature", "Food & Drink",
		"Travel & Places", "Activities", "Objects", "Symbols", "Flags"}
	for i, c := range cs {
		if c.ID != Category(i) || c.Label != want[i] {
			t.Errorf("%d: %+v", i, c)
		}
	}
	if cs[0].ID != Recent || cs[8].ID != Flags {
		t.Error("Recent must be first, Flags last")
	}
	cs[0].Label = "mutated"
	if Categories()[0].Label != want[0] {
		t.Error("Categories returned shared state")
	}
}

func TestConcurrentAccess(t *testing.T) {
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = All()
			_ = Search("face", 10)
			_, _ = Lookup("👍🏽")
			_ = Layout(Groups(State{Recents: []string{"😀"}}), 9, ToneDark)
		}()
	}
	wg.Wait()
}

package voip

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow/types"
)

// picturesCall is a group call of n people whose cameras are all on.
type picturesCall struct {
	*Manager
	d    *groupTestDecoders
	call *meowcaller.Call
	all  []string
	who  []string // for groupTestState
}

func newPicturesCall(t *testing.T, n int) *picturesCall {
	t.Helper()
	p := &picturesCall{d: groupTestDecoder(t)}
	for i := range n {
		j := types.NewJID(fmt.Sprintf("2000000000%04d", i), types.HiddenUserServer).String()
		p.all, p.who = append(p.all, j), append(p.who, j, "connected")
	}
	_, p.Manager, p.call = groupTestVideoCall(t, p.who...)
	p.send()
	return p
}

// send has one more picture of everybody arrive.
func (p *picturesCall) send() {
	for _, j := range p.all {
		p.onPersonVideo(p.call, groupTestUnit(j, keyUnit))
	}
}

// shown lists the people who have a place, the others wait.
func (p *picturesCall) shown() (out []int) {
	for i, x := range p.Info().Group.People {
		if x.Video && !x.VideoWaits {
			out = append(out, i)
		}
	}
	return out
}

func (p *picturesCall) set(t *testing.T, n int) {
	t.Helper()
	if err := p.SetPictures("", n); err != nil {
		t.Fatal(err)
	}
}

func (p *picturesCall) want(t *testing.T, started, running int, shown ...int) {
	t.Helper()
	if s, r := p.d.counts(); s != started || r != running {
		t.Fatalf("%d decoders started, %d run; want %d, %d", s, r, started, running)
	}
	if got := p.shown(); !slices.Equal(got, shown) {
		t.Fatalf("shown %v, want %v", got, shown)
	}
	if got := groupTestCameras(p.Manager); len(got) != len(p.all) {
		t.Fatalf("%d cameras reported, want %d", len(got), len(p.all))
	}
}

// More places go to the people who wait, fewer are taken from those who got
// theirs last. Whoever stays keeps their decoder, and so their picture.
func TestSetPictures(t *testing.T) {
	p := newPicturesCall(t, 12)
	p.want(t, 4, 4, 0, 1, 2, 3)
	first := p.d.at(0)
	first.onPicture(groupTestPicture(7))
	_, seq := p.PersonFrame(p.all[0])

	p.set(t, 9)
	p.want(t, 4, 4, 0, 1, 2, 3) // nobody without a picture yet
	p.send()
	p.want(t, 9, 9, 0, 1, 2, 3, 4, 5, 6, 7, 8)
	p.set(t, 9)
	p.send()
	p.want(t, 9, 9, 0, 1, 2, 3, 4, 5, 6, 7, 8)

	p.set(t, 4)
	p.want(t, 9, 4, 0, 1, 2, 3) // at once, not with the next picture
	if f, s := p.PersonFrame(p.all[0]); s != seq || f.Data[0] != 7 {
		t.Fatal("the picture of somebody who stayed is gone")
	}
	if _, s := p.PersonFrame(p.all[8]); s != 0 {
		t.Fatal("a picture without a place")
	}
	p.send()
	p.want(t, 9, 4, 0, 1, 2, 3)

	for ask, want := range map[int]int{0: 1, -5: 1, 1000: MaxPictures} {
		p.set(t, ask)
		p.send()
		if got := p.shown(); len(got) != want {
			t.Errorf("SetPictures(%d): %d shown, want %d", ask, len(got), want)
		}
	}
}

// Whose pictures cannot be decoded goes first, however long they were there.
func TestSetPicturesTakesFromTheBroken(t *testing.T) {
	p := newPicturesCall(t, 6)
	p.set(t, 6)
	p.send()
	p.mu.Lock()
	v := p.group.video[p.all[0]]
	g := p.group
	p.mu.Unlock()
	p.personVideoTrouble(g, v)
	p.set(t, 5)
	p.want(t, 6, 5, 1, 2, 3, 4, 5)
	if x := p.Info().Group.People[0]; !x.VideoError || !x.Video {
		t.Fatalf("%+v", x)
	}
	// With room again they are tried again.
	p.set(t, 6)
	p.send()
	p.want(t, 7, 6, 0, 1, 2, 3, 4, 5)
}

// The number is that of one call: it counts for a group call the call becomes,
// not for the next one.
func TestSetPicturesIsForOneCall(t *testing.T) {
	var none *Manager
	if none.SetPictures("", 9) == nil {
		t.Fatal("no manager")
	}
	groupTestInstall(t)
	m := groupTestManager()
	if err := m.SetPictures("", 9); !errors.Is(err, ErrNoActiveCall) {
		t.Fatalf("no call: %v", err)
	}
	one := &meowcaller.Call{}
	m.onIncoming(one)
	if err := m.SetPictures("", 9); err != nil {
		t.Fatalf("a call between two: %v", err)
	}
	m.mu.Lock()
	n := m.placesLocked()
	m.mu.Unlock()
	if n != 9 {
		t.Fatalf("%d places", n)
	}
	m.endCall(one)
	m.mu.Lock()
	n = m.placesLocked()
	m.mu.Unlock()
	if n != groupPictures {
		t.Fatalf("%d places in the next call", n)
	}
}

func TestSetPicturesTellsTheListener(t *testing.T) {
	p := newPicturesCall(t, 6)
	var mu sync.Mutex
	waiting := 0
	p.SetOnChange(func(i Info) {
		mu.Lock()
		defer mu.Unlock()
		waiting = 0
		for _, x := range i.Group.People {
			if x.VideoWaits {
				waiting++
			}
		}
	})
	p.set(t, 1)
	voipTestWait(t, "who waits now", func() bool { mu.Lock(); defer mu.Unlock(); return waiting == 5 })
}

func TestSetPicturesRace(t *testing.T) {
	p := newPicturesCall(t, 12)
	var wg sync.WaitGroup
	for _, n := range []int{1, 4, 9} {
		wg.Go(func() {
			for range 50 {
				_ = p.SetPictures("", n)
			}
		})
		wg.Go(func() {
			for range 50 {
				p.send()
				p.PersonFrame(p.all[0])
			}
		})
	}
	wg.Wait()
	p.set(t, 4)
	p.send()
	if got := p.shown(); len(got) != 4 {
		t.Fatalf("%d shown", len(got))
	}
	if _, running := p.d.counts(); running != 4 {
		t.Fatalf("%d decoders run", running)
	}
	p.endCall(p.call)
	if _, running := p.d.counts(); running != 0 {
		t.Fatalf("%d decoders left running", running)
	}
	if err := p.SetPictures("", 9); !errors.Is(err, ErrNoActiveCall) {
		t.Fatalf("after the call: %v", err)
	}
}

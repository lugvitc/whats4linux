// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// speakTestBackend is groupTestBackend that knows who speaks.
type speakTestBackend struct {
	*groupTestBackend
	who   []string
	asked int
}

func (b *speakTestBackend) CallSpeaking() []string {
	b.cmu.Lock()
	defer b.cmu.Unlock()
	b.asked++
	return b.who
}

func (b *speakTestBackend) speak(ids ...string) {
	b.cmu.Lock()
	defer b.cmu.Unlock()
	b.who = ids
}

func (b *speakTestBackend) askedFor() int {
	b.cmu.Lock()
	defer b.cmu.Unlock()
	return b.asked
}

// statusTestVoice says of a row or tile whether it is marked as speaking ("!")
// and as muted ("x").
func statusTestVoice(v *callVoice) string {
	out := v.id
	if v.ring.HasCSSClass("speaking") {
		out += "!"
	}
	if v.icon.Visible() {
		out += "x"
	}
	return out
}

// statusTestCard lists the marks of the card, its tiles and its open list.
func statusTestCard(o *callOverlay) []string {
	out := []string{statusTestVoice(o.voices.card)}
	for _, t := range o.people.tiles {
		out = append(out, "tile "+statusTestVoice(t.voice))
	}
	for _, r := range o.people.rows {
		out = append(out, "row "+statusTestVoice(r.voice))
	}
	return out
}

func statusTestPerson(id, state string, change func(*model.CallPerson)) model.CallPerson {
	p := model.CallPerson{ID: id, JID: id + "@s.whatsapp.net", Name: id, State: state}
	if change != nil {
		change(&p)
	}
	return p
}

func TestCallVoices(t *testing.T) {
	gb, s, said := groupTestSetup(t, 0)
	b := &speakTestBackend{groupTestBackend: gb}
	muted := func(p *model.CallPerson) { p.Muted = true }
	call := callTestWith(callTestRinging("c1", callTestAlice), model.CallStateActive)
	group := callTestWith(callTestRinging("c2", groupTestID), model.CallStateActive)
	group.Video, group.VideoActive = true, true
	group.Group = &model.CallGroup{JID: groupTestID, People: []model.CallPerson{
		statusTestPerson("ana", model.CallPersonJoined, func(p *model.CallPerson) { p.Video = true }),
		statusTestPerson("ben", model.CallPersonJoined, func(p *model.CallPerson) { p.Video, p.Muted = true, true }),
		statusTestPerson("cem", model.CallPersonJoined, nil),
		statusTestPerson("dov", model.CallPersonLeft, muted), // muted when they left
	}}
	var o *callOverlay
	emit := func(c model.Call) uiStep {
		return uiStep{"emit " + c.ID, func(u *ui) bool { o = callTestOverlay(u); b.emit(c); return true }}
	}
	want := func(name string, tick bool, marks ...string) uiStep {
		return uiStep{name, func(*ui) bool {
			if tick {
				s.every(callVoicePoll)
			}
			return slices.Equal(statusTestCard(o), marks)
		}}
	}
	with := func(c model.Call, change func(*model.Call)) model.Call { change(&c); return c }
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		emit(callTestRinging("c1", callTestAlice)),
		uiStep{"not while it rings", func(*ui) bool {
			if o.call.ID != "c1" {
				return false
			}
			if s.every(callVoicePoll) != 0 || b.askedFor() != 0 {
				failf("asked who speaks in a call that rings")
			}
			b.speak(callTestAlice)
			return true
		}},
		emit(call),
		want("the other side speaks", true, "c1!"),
		emit(with(call, func(c *model.Call) { c.PeerMuted = true })),
		want("they mute themselves", true, "c1x"),
		emit(with(call, func(c *model.Call) { c.Quality = model.CallQualityReconnecting })),
		uiStep{"the line", func(*ui) bool {
			if !slices.Contains(*said, "Reconnecting…") {
				return false
			}
			i := slices.IndexFunc(extensions.callLines, func(l CallLine) bool { return l.ID == "quality" })
			if l := o.extras.labels[i]; !l.Visible() || l.Text() != "Reconnecting…" || !l.HasCSSClass("warn") {
				failf("visible %v, %q", l.Visible(), l.Text())
			}
			return true
		}},
		want("and unmute", true, "c1!"),
		emit(with(call, func(c *model.Call) { c.PeerOnHold = true })),
		uiStep{"on hold", func(*ui) bool {
			if !slices.Contains(*said, "Alice is on hold") {
				return false
			}
			i := slices.IndexFunc(extensions.callLines, func(l CallLine) bool { return l.ID == "hold" })
			if l := o.extras.labels[i]; !l.Visible() || l.HasCSSClass("warn") {
				failf("visible %v, warns %v", l.Visible(), l.HasCSSClass("warn"))
			}
			return true
		}},
		uiStep{"covered", func(*ui) bool {
			o.root.SetVisible(false) // unmapped, like under a page
			if s.every(callVoicePoll) != 0 || o.voices.stopPoll != nil || o.voices.card.ring.HasCSSClass("speaking") {
				failf("still asks who speaks when nobody sees it")
			}
			o.root.SetVisible(true)
			return true
		}},
		want("in view again", true, "c1!"),
		emit(group),
		want("another call: nobody spoke in it yet", false, "c2", "tile ana", "tile benx"),
		camDo("speak", func(*ui) { b.speak("ana", "ben", "nobody") }),
		want("tiles", true, "c2!", "tile ana!", "tile benx"),
		camDo("open the list", func(*ui) { o.people.setOpen(true) }),
		want("rows know at once", false, "c2!", "tile ana!", "tile benx", "row ana!", "row benx", "row cem", "row dov"),
		camDo("change", func(*ui) { b.speak("cem") }),
		want("somebody else", true, "c2!", "tile ana", "tile benx", "row ana", "row benx", "row cem!", "row dov"),
		emit(with(group, func(c *model.Call) {
			g := *c.Group
			g.People = append([]model.CallPerson{statusTestPerson("aaa", model.CallPersonJoined, nil)}, g.People[1:]...)
			c.Group = &g
		})),
		want("the list moves on", false, "c2!", "tile benx", "row aaa", "row benx", "row cem!", "row dov"),
		emit(callTestWith(group, model.CallStateEnded)),
		uiStep{"over", func(*ui) bool {
			if o.call.State != model.CallStateEnded {
				return false
			}
			asked := b.askedFor()
			if s.every(callVoicePoll) != 0 || b.askedFor() != asked || !slices.Equal(statusTestCard(o), []string{"c2"}) {
				failf("%v", statusTestCard(o))
			}
			return true
		}},
	)...)
}

// A backend that does not know who speaks is not asked.
func TestCallVoicesWithoutService(t *testing.T) {
	b, s, _ := groupTestSetup(t, 0)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"active", func(*ui) bool {
			b.emit(callTestWith(callTestRinging("c1", callTestAlice), model.CallStateActive))
			return true
		}},
		uiStep{"no poll", func(u *ui) bool {
			o := callTestOverlay(u)
			if o.call.ID != "c1" || !o.root.Mapped() {
				return false
			}
			if s.every(callVoicePoll) != 0 {
				failf("polls")
			}
			return true
		}},
	)...)
}

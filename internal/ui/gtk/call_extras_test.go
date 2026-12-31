// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestCallExtraRegistration(t *testing.T) {
	isolateExtensions(t)
	yes := func(*Host, model.Call) bool { return true }
	run := func(*Host, model.Call, *gtk.Button) {}
	text := func(*Host, model.Call) (string, bool) { return "", false }
	registerCallAction(CallAction{ID: "b", Order: 2, Visible: yes, Activate: run})
	registerCallAction(CallAction{ID: "a", Order: 1, Visible: yes, Activate: run})
	registerCallLine(CallLine{ID: "y", Order: 2, Text: text})
	registerCallLine(CallLine{ID: "x", Order: 1, Text: text})
	if a := extensions.callActions; len(a) != 2 || a[0].ID != "a" || a[1].ID != "b" {
		t.Errorf("actions = %+v, want a then b", a)
	}
	if l := extensions.callLines; len(l) != 2 || l[0].ID != "x" || l[1].ID != "y" {
		t.Errorf("lines = %+v, want x then y", l)
	}
	for name, f := range map[string]func(){
		"no Visible":    func() { registerCallAction(CallAction{ID: "c", Activate: run}) },
		"no Activate":   func() { registerCallAction(CallAction{ID: "d", Visible: yes}) },
		"same action":   func() { registerCallAction(CallAction{ID: "a", Visible: yes, Activate: run}) },
		"line, no Text": func() { registerCallLine(CallLine{ID: "z"}) },
		"same line":     func() { registerCallLine(CallLine{ID: "x", Text: text}) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: registered", name)
				}
			}()
			f()
		}()
	}
}

func TestCallExtras(t *testing.T) {
	isolateExtensions(t)
	var clicked []string
	line := ""
	registerCallAction(CallAction{ID: "hand", Order: 1, Icon: iconCamera, Label: "Raise hand", OnLabel: "Lower hand",
		Visible:  func(_ *Host, c model.Call) bool { return c.Group != nil },
		On:       func(_ *Host, c model.Call) bool { return c.HandRaised },
		Activate: func(_ *Host, c model.Call, at *gtk.Button) { clicked = append(clicked, c.ID+" "+at.TooltipText()) }})
	registerCallAction(CallAction{ID: "breaks", Order: 2, Icon: iconCamera, Label: "Breaks",
		Visible:  func(*Host, model.Call) bool { panic("test") },
		Activate: func(*Host, model.Call, *gtk.Button) {}})
	registerCallLine(CallLine{ID: "trouble", Text: func(*Host, model.Call) (string, bool) { return line, true }})
	testUI(t)
	group := model.Call{ID: "1", State: model.CallStateActive, Group: &model.CallGroup{}}
	with := func(change func(*model.Call)) model.Call { c := group; change(&c); return c }

	x := newCallExtras(nil)
	if news := x.apply(model.Call{State: model.CallStateIdle}); len(news) != 0 || x.lines.Visible() || x.actions.Visible() {
		t.Errorf("no call: news %q, lines %v, actions %v", news, x.lines.Visible(), x.actions.Visible())
	}
	if x.btns[0].Emit("clicked"); len(clicked) != 0 {
		t.Errorf("clicked %q without a call", clicked)
	}

	line = "No sound"
	news := x.apply(group)
	b := x.button("hand")
	if !slices.Equal(news, []string{"No sound"}) || !x.labels[0].Visible() || !x.labels[0].HasCSSClass("warn") {
		t.Errorf("news %q, visible %v", news, x.labels[0].Visible())
	}
	if !b.Visible() || b.HasCSSClass("on") || b.TooltipText() != "Raise hand" {
		t.Errorf("hand: visible %v, on %v, %q", b.Visible(), b.HasCSSClass("on"), b.TooltipText())
	}
	if x.button("breaks").Visible() || x.button("none") != nil {
		t.Error("a button that breaks, or that nobody registered, shows")
	}
	if news := x.apply(group); len(news) != 0 {
		t.Errorf("the same text is news again: %q", news)
	}
	if news := x.apply(with(func(c *model.Call) { c.ID = "2" })); len(news) != 1 {
		t.Errorf("another call: news %q", news)
	}

	line = ""
	x.apply(with(func(c *model.Call) { c.HandRaised = true }))
	if !b.HasCSSClass("on") || b.TooltipText() != "Lower hand" || x.lines.Visible() {
		t.Errorf("on %v, %q, lines %v", b.HasCSSClass("on"), b.TooltipText(), x.lines.Visible())
	}
	b.Emit("clicked")
	x.apply(with(func(c *model.Call) { c.State = model.CallStateEnded }))
	b.Emit("clicked")
	if !slices.Equal(clicked, []string{"1 Lower hand"}) {
		t.Errorf("clicked %q", clicked)
	}
	if x.actions.Visible() {
		t.Error("the buttons outlive the call")
	}
}

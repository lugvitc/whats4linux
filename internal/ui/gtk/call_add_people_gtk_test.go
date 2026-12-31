// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// addTestBackend is groupTestBackend with contacts, people to be added and
// gestures.
type addTestBackend struct {
	*groupTestBackend
	contacts    []model.Contact
	contactsErr error
	added       []string // the last AddToCall's
}

var _ model.CallGestureService = (*addTestBackend)(nil)

func (b *addTestBackend) ShareableContacts(context.Context) ([]model.Contact, error) {
	return b.contacts, b.contactsErr
}

func (b *addTestBackend) SendContactCard(context.Context, string, model.Contact) (model.Message, error) {
	return model.Message{}, model.ErrUnsupported
}

func (b *addTestBackend) AddToCall(ctx context.Context, call string, jids []string) error {
	b.cmu.Lock()
	b.added = jids
	b.cmu.Unlock()
	return errors.Join(b.on(call, "add"), ctx.Err())
}

func (b *addTestBackend) addedTo() []string {
	b.cmu.Lock()
	defer b.cmu.Unlock()
	return b.added
}

func (b *addTestBackend) RingAgain(_ context.Context, call, id string) error {
	return b.on(call, "ring:"+id)
}
func (b *addTestBackend) SendCallReaction(call, emoji string) error {
	return b.on(call, "react:"+emoji)
}
func (b *addTestBackend) RaiseCallHand(call string, up bool) error {
	return b.on(call, fmt.Sprintf("hand:%v", up))
}

func addTestSetup(t *testing.T) (*addTestBackend, *callTestSeams, *[]string) {
	g, s, said := groupTestSetup(t, 0)
	b := &addTestBackend{groupTestBackend: g, contacts: []model.Contact{
		{JID: "9@s.whatsapp.net", FullName: "Ada", Phone: "+9"},
		{JID: callTestAlice, FullName: "Alice", Phone: "+10"},
		{JID: "3@s.whatsapp.net", FullName: "Ben", Phone: "+3"},
		{JID: "me@s.whatsapp.net", FullName: "Me"},
		{JID: "11@s.whatsapp.net", PushName: "Pia", Phone: "+11"},
		{JID: "12@s.whatsapp.net", Phone: "+12"},
	}}
	b.members = nil
	for _, p := range groupTestPeople() {
		b.members = append(b.members, model.Member{JID: p.JID, Name: p.Name, Phone: "+" + p.ID})
	}
	b.members = append(b.members, model.Member{JID: "6@s.whatsapp.net", Name: "Uwe", Phone: "+6"}, model.Member{JID: "me@s.whatsapp.net", Name: "Me"})
	return b, s, said
}

func addTestCall(c model.Call) model.Call {
	c.State = model.CallStateActive
	return c
}

// addTestOpen brings c up and presses "Add people" on its card.
func addTestOpen(b *addTestBackend, c model.Call) []uiStep {
	return []uiStep{
		camDo("call", func(u *ui) { b.emit(c) }),
		{"add people", func(u *ui) bool {
			btn := callTestOverlay(u).extras.button("add-people")
			if !btn.Visible() {
				return false
			}
			if btn.TooltipText() != "Add people" {
				failf("tooltip %q", btn.TooltipText())
			}
			btn.Emit("clicked")
			if groupTestDialog(u) == nil {
				failf("no dialog")
			}
			return true
		}},
		{"people", func(u *ui) bool { return groupTestDialog(u).loaded }},
	}
}

// addTestPick picks the person with this name.
func addTestPick(u *ui, name string) {
	d := groupTestDialog(u)
	i := slices.IndexFunc(d.shown, func(m model.Member) bool { return m.Name == name })
	if i < 0 {
		failf("no %s in %v", name, d.shown)
		return
	}
	d.list.Emit("activate", uint(i))
}

// addTestRows is what the list shows, in order.
func addTestRows(u *ui) string {
	d := groupTestDialog(u)
	out := make([]string, len(d.shown))
	for _, r := range d.rows {
		if r.pos < 0 || r.pos >= len(out) {
			continue
		}
		if r.head.Visible() {
			out[r.pos] = "# " + r.head.Text()
			continue
		}
		mark := " "
		if r.check.Active() {
			mark = "x"
		}
		if !r.check.Sensitive() {
			mark = "(" + mark + ")"
		}
		out[r.pos] = mark + " " + r.name.Text() + "/" + r.sub.Text()
	}
	return strings.Join(out, "\n")
}

func addTestWantRows(name string, want ...string) uiStep {
	return camWaitFor(name, func(u *ui) string { return addTestRows(u) }, strings.Join(want, "\n"))
}

// camWaitFor waits until get says want.
func camWaitFor(name string, get func(u *ui) string, want string) uiStep {
	var since time.Time
	return uiStep{name, func(u *ui) bool {
		got := get(u)
		if got == want {
			return true
		}
		if since.IsZero() {
			since = time.Now()
		}
		if time.Since(since) > 5*time.Second {
			failf("%s:\n%s\nwant\n%s", name, got, want)
			return true
		}
		return false
	}}
}

func TestAddPeopleToAGroupCall(t *testing.T) {
	b, _, _ := addTestSetup(t)
	gate := make(chan struct{})
	b.setGate("add", gate)
	runUISteps(t, b, Options{}, steps(
		stepLoaded, stepSelf,
		addTestOpen(b, groupTestCall(model.CallStateActive, nil)),
		addTestWantRows("members first, then contacts",
			"  Ana/+2", "(x) Ben/Ringing…", "(x) Eve/In the call", "  Uwe/+6", "(x) zoe/In the call", "(x) +5/Ringing…",
			"# Other contacts", "  Ada/+9", "  Alice/+10", "  Pia/+11", "  +12/"),
		groupTestWant("nobody yet", "list|||Add false"),
		camDo("those in the call and the heading cannot be picked", func(u *ui) {
			d := groupTestDialog(u)
			for _, i := range []int{1, 2, 6} {
				d.toggle(i)
			}
			if len(d.picked) != 0 {
				failf("picked %v", d.picked)
			}
			d.submit(false)
			if openCallAddDialog(u.c.host(), b.cur) != nil || b.count("add") != 0 {
				failf("a second dialog, or nobody added")
			}
			addTestPick(u, "Ana")
			addTestPick(u, "Pia")
			d.search.SetText("a")
		}),
		addTestWantRows("found in both", "x Ana/+2", "# Other contacts", "  Ada/+9", "  Alice/+10", "x Pia/+11"),
		camDo("contacts only", func(u *ui) { groupTestDialog(u).search.SetText("+11") }),
		addTestWantRows("one contact", "x Pia/+11"),
		camDo("nobody", func(u *ui) { groupTestDialog(u).search.SetText("nobody") }),
		groupTestWant("not found", "empty|No contacts found||2 people|Add true"),
		camDo("Ana comes back by herself", func(u *ui) {
			groupTestDialog(u).search.SetText("")
			b.emit(groupTestCall(model.CallStateActive, func(c *model.Call) { c.Group.People[1].State = model.CallPersonJoined }))
		}),
		camWaitFor("no longer picked", groupTestSays, "list||1 person|Add true"),
		camDo("add", func(u *ui) {
			addTestPick(u, "Uwe")
			groupTestDialog(u).call.Emit("clicked")
		}),
		groupTestWant("adding", "list||2 people|Calling… false"),
		uiStep{"asked", func(u *ui) bool { return b.count("add") == 1 }},
		camDo("they ring already", func(u *ui) {
			if got := b.addedTo(); !slices.Equal(got, []string{"6@s.whatsapp.net", "11@s.whatsapp.net"}) {
				failf("added %v", got)
			}
			b.emit(groupTestCall(model.CallStateActive, func(c *model.Call) {
				c.Group.People = append(c.Group.People, model.CallPerson{ID: "6", JID: "6@s.whatsapp.net", State: model.CallPersonRinging})
			}))
		}),
		uiStep{"known", func(u *ui) bool { return len(callCtlOf(u.c.host()).call.Group.People) == 6 }},
		groupTestWant("still those two", "list||2 people|Calling… false"),
		camDo("answered", func(u *ui) { close(gate) }),
		uiStep{"closed", func(u *ui) bool { return groupTestDialog(u) == nil }},
		camDo("the card shows them, no toast", func(u *ui) {
			if s := callTestToast(u); s != "" {
				failf("toast %q", s)
			}
		}),
	)...)
}

func TestAddPeopleToACallBetweenTwo(t *testing.T) {
	b, _, _ := addTestSetup(t)
	call := addTestCall(callTestRinging("c", callTestAlice))
	said := func(want string) uiStep {
		return camWaitFor("error "+want, func(u *ui) string {
			d := groupTestDialog(u)
			if !d.errLabel.Visible() || !d.call.Sensitive() {
				return ""
			}
			return d.errLabel.Text()
		}, want)
	}
	try := func(err error) uiStep {
		return camDo("add", func(u *ui) {
			b.setErr("add", err)
			d := groupTestDialog(u)
			d.errLabel.SetVisible(false)
			d.call.Emit("clicked")
		})
	}
	all := []string{"  Ada/+9", "(x) Alice/In the call", "  Ben/+3", "  Pia/+11", "  +12/"}
	toast := func(want string) uiStep { return camWaitFor("toast "+want, callTestToast, want) }
	runUISteps(t, b, Options{}, steps(
		stepLoaded, stepSelf,
		addTestOpen(b, call),
		addTestWantRows("contacts", all...),
		camDo("pick", func(u *ui) { addTestPick(u, "Ada") }),
		groupTestWant("one is enough", "list||1 person|Add true"),
		try(model.ErrOffline), said("You're offline"),
		try(fmt.Errorf("x: %w", model.ErrTooFewReachable)), said("None of them can be called right now"),
		try(model.ErrUnsupported), said("Calls aren't available"),
		try(model.ErrInvalid), said("A group call can have up to 31 other people"),
		try(errors.New("x")), said("Couldn't add them to the call"),
		try(nil), toast("Ringing: Ada"),
		uiStep{"closed", func(u *ui) bool { return groupTestDialog(u) == nil }},
		addTestOpen(b, call),
		camDo("three", func(u *ui) {
			for _, n := range []string{"Ada", "Ben", "Pia"} {
				addTestPick(u, n)
			}
		}),
		try(nil), toast("Ringing: 3 people"),
		addTestOpen(b, call),
		camDo("the call ends", func(u *ui) { b.emit(callTestWith(call, model.CallStateEnded)) }),
		uiStep{"the picker with it", func(u *ui) bool { return groupTestDialog(u) == nil }},
		uiStep{"no button", func(u *ui) bool { return !callTestOverlay(u).extras.button("add-people").Visible() }},
	)...)
}

// A picker that was closed while people were being added says nothing more.
func TestAddPeopleCalledOff(t *testing.T) {
	b, _, _ := addTestSetup(t)
	gate := make(chan struct{})
	b.setGate("add", gate)
	call := addTestCall(callTestRinging("c", callTestAlice))
	var d *groupCallDialog
	runUISteps(t, b, Options{}, steps(
		stepLoaded, stepSelf,
		addTestOpen(b, call),
		camDo("add and close", func(u *ui) {
			d = groupTestDialog(u)
			addTestPick(u, "Ada")
			d.call.Emit("clicked")
			d.close()
			close(gate)
		}),
		uiStep{"answered", func(u *ui) bool { return d.cancel == nil }},
		camDo("silent", func(u *ui) {
			if s := callTestToast(u); s != "" || d.errLabel.Visible() {
				failf("toast %q", s)
			}
		}),
		addTestOpen(b, call),
		camDo("another call takes over", func(u *ui) { b.emit(addTestCall(callTestRinging("d", callTestBob))) }),
		uiStep{"closed", func(u *ui) bool { return groupTestDialog(u) == nil }},
	)...)
}

func TestAddPeopleFullCall(t *testing.T) {
	b, _, _ := addTestSetup(t)
	full := groupTestCall(model.CallStateActive, func(c *model.Call) {
		c.Group.JID, c.Group.People = "", nil
		for i := range model.MaxGroupCall - 1 {
			c.Group.People = append(c.Group.People, model.CallPerson{ID: fmt.Sprint(100 + i), JID: fmt.Sprintf("%d@s.whatsapp.net", 100+i), State: model.CallPersonJoined})
		}
	})
	more := groupTestCall(model.CallStateActive, func(c *model.Call) {
		c.Group.JID, c.Group.People = "", append(slices.Clone(full.Group.People), model.CallPerson{ID: "199", State: model.CallPersonRinging})
	})
	runUISteps(t, b, Options{}, steps(
		stepLoaded, stepSelf,
		addTestOpen(b, full),
		camDo("two, but only one fits", func(u *ui) {
			addTestPick(u, "Ada")
			addTestPick(u, "Ben")
		}),
		groupTestWant("full", "list|A group call can have up to 31 other people|1 person|Add true"),
		camDo("the last place is taken", func(u *ui) { b.emit(more) }),
		camWaitFor("too many", groupTestSays, "list|A group call can have up to 31 other people|1 person|Add false"),
		camDo("not sent", func(u *ui) {
			groupTestDialog(u).submit(false)
			if n := b.count("add"); n != 0 {
				failf("sent %d", n)
			}
		}),
	)...)
}

func TestAddPeopleLoading(t *testing.T) {
	b, _, _ := addTestSetup(t)
	ctx, broken := context.Background(), errors.New("x")
	type want struct {
		n, members int
		err        error
	}
	for name, c := range map[string]struct {
		group     string
		gerr, err error
		gone      bool // no contacts
		want
	}{
		"group":                  {group: groupTestID, want: want{n: 10, members: 6}},
		"no group":               {want: want{n: 5}},
		"no contacts":            {group: groupTestID, err: broken, gone: true, want: want{n: 6, members: 6}},
		"no members":             {group: groupTestID, gerr: broken, want: want{n: 10, members: 6}},
		"nothing at all":         {err: model.ErrOffline, gone: true, want: want{err: model.ErrOffline}},
		"an empty address book":  {gone: true},
		"offline, but contacts ": {err: model.ErrOffline, want: want{n: 5}},
	} {
		x := *b
		if x.loadErr, x.contactsErr = c.gerr, c.err; c.gone {
			x.contacts = nil
		}
		people, members, err := callAddPeople(ctx, &x, c.group, "me@s.whatsapp.net")
		if len(people) != c.n || members != c.members || !errors.Is(err, c.want.err) {
			t.Errorf("%s: %d people, %d members, %v; want %+v", name, len(people), members, err, c.want)
		}
	}
	if people, _, err := callAddPeople(ctx, struct{}{}, groupTestID, ""); people != nil || err != nil {
		t.Errorf("a backend without any: %v, %v", people, err)
	}
	b.contacts, b.contactsErr = nil, broken
	runUISteps(t, b, Options{}, steps(
		stepLoaded, stepSelf,
		addTestOpen(b, addTestCall(callTestRinging("c", callTestAlice))),
		groupTestWant("failed", "empty|Failed to load contacts|||Add false"),
	)...)
}

func TestRingAgain(t *testing.T) {
	b, _, _ := addTestSetup(t)
	ana := func(u *ui) *callPersonRow {
		for _, r := range callTestOverlay(u).people.rows {
			if r.name.Text() == "Ana" {
				return r
			}
		}
		return nil
	}
	gate := make(chan struct{})
	b.setGate("ring:2", gate)
	press := camDo("ring", func(u *ui) { ana(u).again.btn.Emit("clicked") })
	active := groupTestCall(model.CallStateActive, nil)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("call", func(u *ui) { b.emit(groupTestCall(model.CallStateCalling, nil)) }),
		uiStep{"card", func(u *ui) bool { return callTestOverlay(u).people.root.Visible() }},
		camDo("list", func(u *ui) {
			callTestOverlay(u).people.toggle.Emit("clicked")
			if ana(u).again.btn.Visible() {
				failf("rings before the call runs")
			}
			b.emit(active)
		}),
		uiStep{"offered", func(u *ui) bool { return ana(u).again.btn.Visible() }},
		camDo("to who is absent only", func(u *ui) {
			for _, r := range callTestOverlay(u).people.rows {
				if r.again.btn.Visible() != (r.name.Text() == "Ana") {
					failf("%s: %v", r.name.Text(), r.again.btn.Visible())
				}
			}
		}),
		press, press,
		uiStep{"asked", func(u *ui) bool { return b.count("ring:2") == 1 }},
		camDo("not twice", func(u *ui) {
			if ana(u).again.btn.Sensitive() {
				failf("can be pressed again")
			}
			b.setErr("ring:2", model.ErrOffline)
			close(gate)
		}),
		uiStep{"free again", func(u *ui) bool { return ana(u).again.btn.Sensitive() }},
		camDo("rung", func(u *ui) {
			if n := b.count("ring:2"); n != 1 {
				failf("rang %d times", n)
			}
			b.setErr("ring:2", model.ErrOffline)
		}),
		press, camWaitFor("offline", callTestToast, "You're offline"),
		camDo("", func(u *ui) { b.setErr("ring:2", model.ErrUnsupported) }),
		press, camWaitFor("unsupported", callTestToast, "Calls aren't available"),
		camDo("", func(u *ui) { b.setErr("ring:2", errors.New("x")) }),
		press, camWaitFor("failed", callTestToast, "Couldn't ring Ana"),
		camDo("the call ends while she is asked", func(u *ui) {
			gate = make(chan struct{})
			b.setGate("ring:2", gate)
			u.c.toast("")
			ana(u).again.btn.Emit("clicked")
			b.emit(callTestWith(active, model.CallStateEnded))
		}),
		uiStep{"ended", func(u *ui) bool { return !callInProgress(callCtlOf(u.c.host()).call) }},
		camDo("", func(u *ui) { close(gate) }),
		stepSettle("nothing comes", 200*time.Millisecond),
		camDo("silent", func(u *ui) {
			if s := callTestToast(u); s != "" {
				failf("toast %q", s)
			}
		}),
	)...)
}

// A guest has no account, and so no phone that could ring.
func TestRingAgainNotGuests(t *testing.T) {
	b, _, _ := addTestSetup(t)
	call := linkTestCall(model.CallStateActive, func(c *model.Call) {
		c.Group.People = []model.CallPerson{
			{ID: "a@s.whatsapp.net", JID: "a@s.whatsapp.net", Name: "Ada", State: model.CallPersonLeft},
			{ID: "g@lid", Name: "Elin", Guest: true, State: model.CallPersonLeft},
			{ID: "g2@lid", Guest: true, State: model.CallPersonJoined},
		}
	})
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("call", func(u *ui) { b.emit(call) }),
		uiStep{"card", func(u *ui) bool { return callTestOverlay(u).people.root.Visible() }},
		camDo("list", func(u *ui) { callTestOverlay(u).people.setOpen(true) }),
		camWaitFor("offered", func(u *ui) string {
			var out []string
			for _, r := range callTestOverlay(u).people.rows {
				out = append(out, fmt.Sprint(r.name.Text(), " ", r.again.btn.Visible()))
			}
			slices.Sort(out)
			return strings.Join(out, ", ")
		}, "Ada true, Elin (guest) false, Guest false"),
	)...)
}

func TestAddPeopleUnsupported(t *testing.T) {
	b, _, _ := groupTestSetup(t, 3) // no model.CallPeopleService, no gestures
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("call", func(u *ui) { b.emit(groupTestCall(model.CallStateActive, nil)) }),
		uiStep{"card", func(u *ui) bool { return callTestOverlay(u).people.root.Visible() }},
		camDo("no buttons", func(u *ui) {
			o := callTestOverlay(u)
			o.people.toggle.Emit("clicked")
			if o.extras.actions.Visible() || slices.ContainsFunc(o.people.rows, func(r *callPersonRow) bool { return r.again.btn.Visible() }) {
				failf("offers what the backend lacks")
			}
			o.people.rows[0].again.ring()
			sendCallReaction(u.c.host(), "👍")
			raiseCallHand(u.c.host(), b.cur)
			d := openCallAddDialog(u.c.host(), b.cur)
			d.addPicked()
			if d.errLabel.Text() != "Calls aren't available" {
				failf("error %q", d.errLabel.Text())
			}
		}),
	)...)
}

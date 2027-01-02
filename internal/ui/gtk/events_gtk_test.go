//go:build !race

package gtkui

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

type calendarFake struct {
	*fake.Backend
	event     model.CalendarEvent
	changes   chan model.NewEvent
	responses chan model.EventRSVP
}

func (b *calendarFake) ListEvents(context.Context) ([]model.CalendarEvent, error) {
	return []model.CalendarEvent{b.event}, nil
}
func (b *calendarFake) EventGuests(context.Context, string, string) ([]model.EventGuest, error) {
	return []model.EventGuest{{JID: b.event.HostJID, Name: "Host", Self: b.event.FromMe, At: b.event.CreatedAt, Response: model.EventRSVPGoing}, {JID: "123@s.whatsapp.net", Name: "Alex"}, {JID: "124@s.whatsapp.net", Name: "Morgan"}}, nil
}
func (b *calendarFake) RespondToEvent(_ context.Context, _, _ string, r model.EventRSVP) (model.CalendarEvent, error) {
	ev := b.event
	ev.SelfRSVP = r
	b.responses <- r
	return ev, nil
}
func (b *calendarFake) SendEvent(_ context.Context, _ string, n model.NewEvent) (model.CalendarEvent, error) {
	b.changes <- n
	return b.event, nil
}
func (b *calendarFake) EditEvent(_ context.Context, _, _ string, n model.NewEvent) (model.CalendarEvent, error) {
	b.changes <- n
	return b.event, nil
}
func (b *calendarFake) FetchMessages(ctx context.Context, chat string, limit int, before *model.Cursor) ([]model.Message, error) {
	msgs, err := b.Backend.FetchMessages(ctx, chat, limit, before)
	if chat == b.event.ChatID && before == nil && len(msgs) > 0 {
		m := msgs[len(msgs)-1]
		msgs = append(msgs, model.Message{ID: b.event.ID, ChatID: chat, FromMe: b.event.FromMe, Kind: model.KindEvent, SenderID: b.event.HostJID, SenderName: "Morgan", Status: model.StatusSent, At: m.At.Add(time.Minute), Text: b.event.Title, Event: &b.event})
	}
	return msgs, err
}

func TestEventUI(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			isolateExtensions(t)
			registerEvents()
			b := &calendarFake{Backend: newM5(t), event: model.CalendarEvent{ID: "event1", ChatID: fake.M5GroupID, ChatName: "Design team", HostJID: "100@s.whatsapp.net", Title: "Design review", StartAt: defaultEventStart(time.Now()), CreatedAt: time.Now(), FromMe: true, Going: 1, SelfRSVP: model.EventRSVPGoing}, changes: make(chan model.NewEvent, 3)}
			dir := os.Getenv("W4L_EVENT_SHOTS")
			button := func(u *ui, class string) *gtk.Button {
				for _, w := range setTestFind(u.surface, class) {
					if w.Mapped() {
						return setTestAs[*gtk.Button](w)
					}
				}
				return nil
			}
			click := func(class string) uiStep {
				return uiStep{class, func(u *ui) bool {
					b := button(u, class)
					if b == nil {
						return false
					}
					b.Emit("clicked")
					return true
				}}
			}
			checkNameFocus := uiStep{"event name accepts keyboard input", func(u *ui) bool {
				name := setTestFind(u.surface, "event-name")[0]
				m := pollStateOf(u.c.host()).modal
				if m == nil || !m.focusInside() || !pollTestFocused(u, name) {
					failf("event name did not get focus on open")
				}
				return true
			}}
			runUISteps(t, b, Options{Theme: theme, Width: 1472, Height: 875}, steps(stepLoaded, stepOpen(fake.M5GroupID),
				sbStepPainted(8), stepShot(dir, "card-"+theme),
				click("event-summary"),
				sbStepPainted(16), stepShot(dir, "details-"+theme),
				uiStep{"side panel", func(u *ui) bool {
					h := u.c.host()
					if h.SidePanelID() == "" || u.chatView.ChatID() != fake.M5GroupID || eventTabs[h].panel == nil {
						failf("Event details should keep the selected chat open")
					}
					if len(setTestFind(u.surface, "event-guest")) != 3 {
						return false
					}
					h.CloseSidePanel("")
					return true
				}},
				sbStepPainted(16), click("event-action"),
				sbStepPainted(6), checkNameFocus, stepShot(dir, "edit-"+theme),
				uiStep{"description hint", func(u *ui) bool {
					hint := setTestAs[*gtk.Label](setTestFind(u.surface, "event-hint")[0])
					view := popWalk(hint.Parent(), func(w gtk.Widgetter) bool { _, ok := w.(*gtk.TextView); return ok })
					if err := checkHint(view.(*gtk.TextView), hint); err != nil {
						failf("%v", err)
					}
					return true
				}},
				click("event-cancel"), sbStepPainted(4), stepShot(dir, "cancel-"+theme), click("event-delete"),
				uiStep{"cancel confirmed", func(u *ui) bool {
					h := u.c.host()
					if pollStateOf(h).modal != nil {
						return false
					}
					if len(b.changes) != 1 || !(<-b.changes).Canceled {
						failf("expected one cancellation")
					}
					u.chatView.input.attach.Popup()
					return true
				}},
				sbStepPainted(4), uiStep{"create via attachment menu", func(u *ui) bool {
					for _, item := range u.chatView.input.attachItems {
						if item.item.ID == "event" && item.button.Mapped() {
							item.button.Emit("clicked")
							return true
						}
					}
					return false
				}},
				sbStepPainted(6), checkNameFocus, stepShot(dir, "create-"+theme),
				uiStep{"open time picker", func(u *ui) bool {
					setTestAs[*gtk.MenuButton](setTestFind(u.surface, "event-clock-picker")[0]).Popup()
					return true
				}}, sbStepPainted(5),
				uiStep{"select minute", func(u *ui) bool {
					picker := setTestAs[*gtk.MenuButton](setTestFind(u.surface, "event-clock-picker")[0])
					lists := setTestFind(gtk.BaseWidget(picker.Popover()), "event-time-list")
					if len(lists) < 2 {
						return false
					}
					setTestAs[*gtk.ListBox](lists[1]).RowAtIndex(17).Activate()
					picker.Popdown()
					return true
				}},
				uiStep{"enter name", func(u *ui) bool {
					if button(u, "event-submit").Sensitive() {
						failf("empty event can be sent")
					}
					name := setTestAs[*gtk.Entry](setTestFind(u.surface, "event-name")[0])
					if !name.GrabFocus() || !pollTestFocused(u, name) {
						failf("event name could not regain focus after the time picker")
						return true
					}
					name.Delegate().Emit("insert-at-cursor", "Test meeting")
					return true
				}}, click("event-end"), sbStepPainted(4), stepShot(dir, "end-"+theme), click("event-submit"),
				uiStep{"submitted", func(u *ui) bool {
					if pollStateOf(u.c.host()).modal != nil {
						return false
					}
					if len(b.changes) != 1 {
						failf("wrong number of submissions")
						return true
					}
					n := <-b.changes
					if n.Title != "Test meeting" || n.StartAt.Minute() != 17 || n.EndAt.Sub(n.StartAt) != 2*time.Hour || n.Canceled {
						failf("unexpected event %+v", n)
					}
					u.sidebar.ShowTab(eventsTabID)
					return true
				}},
				sbStepPainted(10), stepShot(dir, "tab-"+theme),
				uiStep{"events tab", func(u *ui) bool {
					t := eventTabs[u.c.host()]
					if t == nil || !t.shown || len(t.visible) != 1 {
						return false
					}
					t.list.RowAtIndex(0).Activate()
					return true
				}},
				sbStepPainted(8), stepShot(dir, "event-page-"+theme),
				uiStep{"return to chats", func(u *ui) bool { u.sidebar.ShowTab(tabChats); return true }},
				sbStepPainted(4),
			)...)
		})
	}
}

func TestEventIncoming(t *testing.T) {
	isolateExtensions(t)
	registerEvents()
	b := &calendarFake{Backend: newM5(t), event: model.CalendarEvent{ID: "incoming", ChatID: fake.M5GroupID, HostJID: "456@s.whatsapp.net", Title: "Team lunch", CoverPath: testPNG(), StartAt: defaultEventStart(time.Now()), CreatedAt: time.Now(), Going: 1}, responses: make(chan model.EventRSVP, 2)}
	dir := os.Getenv("W4L_EVENT_SHOTS")
	runUISteps(t, b, Options{Theme: "dark", Width: 1200, Height: 800}, steps(stepLoaded, stepOpen(fake.M5GroupID), sbStepPainted(10),
		uiStep{"cover", func(u *ui) bool {
			pics := setTestFind(u.surface, "event-cover")
			if len(pics) == 0 {
				return false
			}
			pic := setTestAs[*gtk.Picture](pics[0])
			return pic.Mapped() && pic.Paintable() != nil
		}},
		stepShot(dir, "incoming-dark"),
		uiStep{"view event", func(u *ui) bool {
			a := setTestAs[*gtk.Button](setTestFind(u.surface, "event-action")[0])
			if a.Label() != "View event" {
				failf("wrong action %s", a.Label())
			}
			a.Emit("clicked")
			return true
		}}, sbStepPainted(15), stepShot(dir, "respond-dark"),
		uiStep{"respond once", func(u *ui) bool {
			opts := setTestFind(u.surface, "event-response")
			if len(opts) != 3 {
				return false
			}
			btn := setTestAs[*gtk.Button](opts[1])
			btn.Emit("clicked")
			btn.Emit("clicked")
			return true
		}},
		uiStep{"accepted", func(u *ui) bool {
			tab := eventTabs[u.c.host()]
			if tab.panel == nil || tab.panel.ev.SelfRSVP != model.EventRSVPMaybe {
				return false
			}
			if len(b.responses) != 1 || <-b.responses != model.EventRSVPMaybe {
				failf("duplicate RSVP")
			}
			u.c.host().CloseSidePanel("")
			return true
		}}, sbStepPainted(8))...)
}

// One guest is a person, more are people.
func TestEventGuestCounts(t *testing.T) {
	isolateExtensions(t)
	registerEvents()
	guest := func(id string, r model.EventRSVP) model.EventGuest {
		return model.EventGuest{JID: id + "@s.whatsapp.net", Name: id, Response: r}
	}
	going, maybe := model.EventRSVPGoing, model.EventRSVPMaybe
	runUISteps(t, newM5(t), Options{}, steps(stepLoaded, uiStep{"counts", func(u *ui) bool {
		for _, c := range []struct {
			ev      model.CalendarEvent
			guests  []model.EventGuest
			summary string
			groups  []string
		}{
			{model.CalendarEvent{}, nil, "0 people responded", nil},
			{model.CalendarEvent{Going: 1}, nil, "1 person responded", nil},
			{model.CalendarEvent{Going: 1, Maybe: 1}, nil, "2 people responded", nil},
			{model.CalendarEvent{}, []model.EventGuest{guest("a", going)}, "1 person responded", []string{"1 person"}},
			{model.CalendarEvent{}, []model.EventGuest{guest("a", going), guest("b", going), guest("c", maybe), guest("d", model.EventRSVPNone)},
				"3 people responded", []string{"2 people", "1 person", "1 person"}},
		} {
			d := newEventDetails(u.c.host(), c.ev)
			d.list = gtk.NewBox(gtk.OrientationVertical, 0)
			d.renderGuests(c.guests)
			var groups []string
			for _, w := range setTestFind(d.list, "event-guest-heading") {
				groups = append(groups, w.LastChild().(*gtk.Label).Text())
			}
			if d.summary.Text() != c.summary || !slices.Equal(groups, c.groups) {
				t.Errorf("%+v %d guests: %q %q, want %q %q", c.ev, len(c.guests), d.summary.Text(), groups, c.summary, c.groups)
			}
			d.close()
		}
		return true
	}})...)
}

func TestEventInvite(t *testing.T) {
	for _, variant := range []string{"with-cover", "overnight", "legacy"} {
		t.Run(variant, func(t *testing.T) {
			isolateExtensions(t)
			registerEvents()
			start := time.Now().Local()
			start = time.Date(start.Year(), start.Month(), start.Day(), 22, 0, 0, 0, time.Local)
			ev := model.CalendarEvent{ID: "invite", ChatID: fake.M5GroupID, HostJID: "456@s.whatsapp.net", Title: "Team dinner", StartAt: start, CreatedAt: time.Now(), Invite: variant != "legacy", Legacy: variant == "legacy"}
			when := "Today, 10:00 PM"
			if variant == "with-cover" {
				ev.CoverPath = testPNG()
			}
			if variant == "overnight" {
				ev.EndAt = start.Add(2 * time.Hour)
				when += " - tomorrow, 12:00 AM"
			}
			b := &calendarFake{Backend: newM5(t), event: ev, responses: make(chan model.EventRSVP, 2)}
			dir := os.Getenv("W4L_EVENT_SHOTS")
			click := func(class string) uiStep {
				return uiStep{class, func(u *ui) bool {
					for _, w := range setTestFind(u.surface, class) {
						if w.Mapped() {
							setTestAs[*gtk.Button](w).Emit("clicked")
							return true
						}
					}
					return false
				}}
			}
			runUISteps(t, b, Options{Theme: "dark", Width: 1200, Height: 800}, steps(stepLoaded, stepOpen(fake.M5GroupID), sbStepPainted(12),
				uiStep{"invite summary", func(u *ui) bool {
					labels := setTestFind(u.surface, "event-when")
					if len(labels) == 0 {
						return false
					}
					if got := setTestAs[*gtk.Label](labels[0]).Text(); got != when {
						failf("date %q, want %q", got, when)
					}
					if len(labels) > 1 && labels[1].Mapped() {
						failf("fabricated attendance")
					}
					return true
				}}, stepShot(dir, "invite-"+variant), click("event-summary"), sbStepPainted(6), stepShot(dir, "primary-"+variant), click("event-phone-ok"), sbStepPainted(3),
				click("event-action"), sbStepPainted(3), click("event-phone-ok"), sbStepPainted(3),
				uiStep{"dismissed", func(u *ui) bool {
					if pollStateOf(u.c.host()).modal != nil || eventTabs[u.c.host()].panel != nil || len(b.responses) != 0 {
						failf("invitation opened native replies or failed to dismiss")
					}
					return true
				}})...)
		})
	}
}

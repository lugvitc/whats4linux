package gtkui

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Failure and outcome toasts of the info panel actions.
const (
	failBlock        = "Couldn't block %s. Try again."
	failUnblock      = "Couldn't unblock %s. Try again."
	doneBlock        = "Blocked %s"
	doneUnblock      = "Unblocked %s"
	failExit         = "Couldn't exit the group. Try again."
	doneExit         = "You left the group."
	failDisappearing = "Couldn't change disappearing messages. Try again."
	adminsOnly       = "Only admins can change this setting."
)

// runInfoCall runs f off the main thread with a bounded context and posts
// its result to done (main thread). Without a main loop poster done gets
// the zero value at once.
func runInfoCall[T any](h *Host, f func(ctx context.Context) T, done func(T)) {
	if h == nil || h.c == nil || h.c.Post == nil {
		var zero T
		done(zero)
		return
	}
	c := h.c
	go func() {
		ctx, cancel := context.WithTimeout(ctxOf(c), infoLoadTimeout)
		defer cancel()
		v := f(ctx)
		c.Post(func() { done(v) })
	}()
}

// --- mute and disappearing messages ---------------------------------

// muteSection is the "Mute notifications" switch and the "Disappearing
// messages" row (React ChatInfo.tsx; the timer row is real since the
// DisappearingSetter capability).
type muteSection struct {
	p       *chatInfoPanel
	root    *gtk.Box
	muteRow *gtk.Box
	sw      *gtk.Switch
	syncing bool // programmatic switch change
	busy    bool // a mute call is in flight

	timerRow   *gtk.Button
	timerValue *gtk.Label
	timerBusy  bool
	radios     map[time.Duration]*gtk.CheckButton // the open timer page
}

func newMuteSection(p *chatInfoPanel) *muteSection {
	s := &muteSection{p: p}
	s.root = infoBlock()
	s.root.AddCSSClass("info-settings")

	label := gtk.NewLabel(i18n.T("Mute notifications"))
	label.AddCSSClass("info-row-title")
	label.SetXAlign(0)
	label.SetHExpand(true)
	s.sw = gtk.NewSwitch()
	s.sw.AddCSSClass("info-mute-switch")
	s.sw.SetVAlign(gtk.AlignCenter)
	s.sw.ConnectStateSet(func(on bool) bool {
		s.toggled(on)
		return false
	})
	s.muteRow = gtk.NewBox(gtk.OrientationHorizontal, 12)
	s.muteRow.AddCSSClass("info-row")
	s.muteRow.AddCSSClass("info-mute")
	s.muteRow.Append(newIcon(iconInfoMute, 20, "info-icon"))
	s.muteRow.Append(label)
	s.muteRow.Append(s.sw)
	click := gtk.NewGestureClick()
	click.ConnectReleased(func(int, float64, float64) {
		if s.sw.Sensitive() {
			s.sw.SetActive(!s.sw.Active())
		}
	})
	s.muteRow.AddController(click)
	s.root.Append(s.muteRow)

	title := gtk.NewLabel(i18n.T("Disappearing messages"))
	title.AddCSSClass("info-row-title")
	title.SetXAlign(0)
	s.timerValue = gtk.NewLabel("")
	s.timerValue.AddCSSClass("info-muted")
	s.timerValue.SetXAlign(0)
	text := gtk.NewBox(gtk.OrientationVertical, 0)
	text.SetHExpand(true)
	text.Append(title)
	text.Append(s.timerValue)
	box := gtk.NewBox(gtk.OrientationHorizontal, 12)
	box.Append(newIcon(iconInfoTimer, 20, "info-icon"))
	box.Append(text)
	s.timerRow = gtk.NewButton()
	s.timerRow.AddCSSClass("info-row-button")
	s.timerRow.AddCSSClass("info-disappearing")
	s.timerRow.SetChild(box)
	s.timerRow.ConnectClicked(s.openTimerPage)
	s.root.Append(s.timerRow)

	s.Refresh()
	return s
}

func (s *muteSection) Root() gtk.Widgetter { return s.root }

func (s *muteSection) Refresh() {
	_, canMute := s.p.h.Backend().(chatActions)
	s.muteRow.SetVisible(canMute)
	s.syncMuted()

	d, known := s.timer()
	_, canSet := s.p.h.Backend().(model.DisappearingSetter)
	showTimer := canSet && known && (s.p.kind == infoContact || s.p.selfIsMember())
	s.timerRow.SetVisible(showTimer)
	s.timerValue.SetText(disappearingLabel(d))
	locked := s.p.group != nil && s.p.group.Locked && !s.p.group.SelfIsAdmin
	s.timerRow.SetSensitive(!locked && !s.timerBusy)
	if locked {
		s.timerRow.SetTooltipText(i18n.T(adminsOnly))
	} else {
		s.timerRow.SetTooltipText("")
	}
	s.root.SetVisible(canMute || showTimer)
	s.syncRadios()
}

func (s *muteSection) Close() { s.radios = nil }

// syncMuted shows the chat's mute state unless a change is in flight.
func (s *muteSection) syncMuted() {
	if s.busy {
		return
	}
	s.setSwitch(view.IsMuted(s.p.chat, s.p.now()))
}

func (s *muteSection) setSwitch(on bool) {
	if s.sw.Active() == on {
		return
	}
	s.syncing = true
	s.sw.SetActive(on)
	s.syncing = false
}

// toggled mutes forever or unmutes (optimistic; reverted with a toast on
// failure).
func (s *muteSection) toggled(on bool) {
	a, ok := s.p.h.Backend().(chatActions)
	if s.syncing || s.busy || !ok {
		return
	}
	prev := view.IsMuted(s.p.chat, s.p.now())
	if on == prev {
		return
	}
	s.busy = true
	s.sw.SetSensitive(false)
	id := s.p.chat.ID
	runInfoCall(s.p.h, func(ctx context.Context) error { return a.ToggleChatMute(ctx, id, on) }, func(err error) {
		s.busy = false
		s.sw.SetSensitive(true)
		if err != nil {
			log.Printf("chat info mute %s: %v", id, err)
			s.setSwitch(prev)
			s.p.h.Toast(i18n.T(failMute))
			return
		}
		s.p.chat.Muted, s.p.chat.MutedUntil = on, time.Time{}
		s.syncMuted()
	})
}

// timer is the chat's disappearing timer and whether it is known.
func (s *muteSection) timer() (time.Duration, bool) {
	switch {
	case s.p.group != nil:
		return s.p.group.DisappearingTimer, true
	case s.p.contact != nil:
		return s.p.contact.DisappearingTimer, true
	}
	return 0, false
}

// openTimerPage pushes the Off / 24 hours / 7 days / 90 days choice.
func (s *muteSection) openTimerPage() {
	if s.p.closed {
		return
	}
	note := infoLabel(i18n.T("For more privacy and storage, all new messages will disappear from this chat for everyone after the selected duration."), "info-muted")
	note.SetSelectable(false)
	box := gtk.NewBox(gtk.OrientationVertical, 4)
	box.AddCSSClass("info-timer-page")
	box.Append(note)
	s.radios = map[time.Duration]*gtk.CheckButton{}
	var first *gtk.CheckButton
	for _, d := range model.DisappearingTimers {
		cb := gtk.NewCheckButtonWithLabel(disappearingLabel(d))
		cb.AddCSSClass("info-timer-option")
		if first == nil {
			first = cb
		} else {
			cb.SetGroup(first)
		}
		d := d
		cb.ConnectToggled(func() {
			if cb.Active() && !s.syncing {
				s.setTimer(d)
			}
		})
		s.radios[d] = cb
		box.Append(cb)
	}
	s.syncRadios()
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetChild(box)
	s.p.nav.Push(i18n.T("Disappearing messages"), scroll, func() { s.radios = nil })
}

// syncRadios checks the current timer on the open timer page.
func (s *muteSection) syncRadios() {
	if s.radios == nil {
		return
	}
	d, _ := s.timer()
	s.syncing = true
	defer func() { s.syncing = false }()
	for v, cb := range s.radios {
		if v == d {
			cb.SetActive(true)
		}
		cb.SetSensitive(!s.timerBusy)
	}
}

// setTimer changes the disappearing timer off the main thread.
func (s *muteSection) setTimer(d time.Duration) {
	ds, ok := s.p.h.Backend().(model.DisappearingSetter)
	if cur, _ := s.timer(); !ok || s.timerBusy || d == cur {
		return
	}
	s.timerBusy = true
	s.Refresh()
	id := s.p.chat.ID
	runInfoCall(s.p.h, func(ctx context.Context) error { return ds.SetDisappearingTimer(ctx, id, d) }, func(err error) {
		s.timerBusy = false
		switch {
		case err != nil:
			log.Printf("chat info timer %s: %v", id, err)
			if errors.Is(err, model.ErrNotAllowed) {
				s.p.h.Toast(i18n.T(adminsOnly))
			} else {
				s.p.h.Toast(i18n.T(failDisappearing))
			}
		case s.p.group != nil:
			g := *s.p.group
			g.DisappearingTimer = d
			s.p.group = &g
		case s.p.contact != nil:
			c := *s.p.contact
			c.DisappearingTimer = d
			s.p.contact = &c
		}
		if !s.p.closed {
			s.Refresh()
		}
	})
}

// --- block, report, exit ---------------------------------------------

// actionsSection is the red action rows: Block/Unblock + Report contact,
// or Exit group + Report group.
type actionsSection struct {
	p          *chatInfoPanel
	root       *gtk.Box
	block      *gtk.Button
	blockLabel *gtk.Label
	exit       *gtk.Button
	report     *gtk.Button
	busy       bool // a dialog or call is running
}

func newActionsSection(p *chatInfoPanel) *actionsSection {
	s := &actionsSection{p: p}
	s.root = infoBlock()
	s.root.AddCSSClass("info-actions")
	s.block, s.blockLabel = infoRowButton(iconInfoBlock, "", true)
	s.block.AddCSSClass("info-block-contact")
	s.block.ConnectClicked(s.onBlock)
	s.exit, _ = infoRowButton(iconInfoExit, i18n.T("Exit group"), true)
	s.exit.AddCSSClass("info-exit")
	s.exit.ConnectClicked(s.onExit)
	s.report, _ = infoRowButton(iconInfoReport, reportLabel(p.kind), true)
	s.report.AddCSSClass("info-report")
	s.report.ConnectClicked(s.onReport)
	s.root.Append(s.block)
	s.root.Append(s.exit)
	s.root.Append(s.report)
	s.Refresh()
	return s
}

func (s *actionsSection) Root() gtk.Widgetter { return s.root }

func (s *actionsSection) Refresh() {
	b := s.p.h.Backend()
	_, blocker := b.(model.Blocker)
	_, groups := b.(model.GroupService)
	contact := s.p.kind == infoContact
	s.block.SetVisible(contact && blocker)
	s.blockLabel.SetText(blockLabel(s.p.actionName(), s.p.blocked()))
	s.exit.SetVisible(!contact && groups && s.p.group != nil && s.p.selfIsMember())
	s.report.SetVisible(blocker)
	s.root.SetVisible(s.block.Visible() || s.exit.Visible() || s.report.Visible())
}

func (s *actionsSection) Close() {}

func (s *actionsSection) onBlock() {
	if s.busy {
		return
	}
	blocked, name, id := s.p.blocked(), s.p.actionName(), s.p.chat.ID
	s.busy = true
	showConfirm(s.p.h, blockConfirm(name, blocked), func(ok, _ bool) {
		s.busy = false
		if ok {
			setChatBlocked(s.p.h, id, name, !blocked)
		}
	})
}

func (s *actionsSection) onExit() {
	if s.busy {
		return
	}
	id := s.p.chat.ID
	s.busy = true
	showConfirm(s.p.h, exitConfirm(s.p.displayName()), func(ok, _ bool) {
		s.busy = false
		if ok {
			leaveGroup(s.p.h, id)
		}
	})
}

func (s *actionsSection) onReport() {
	bl, ok := s.p.h.Backend().(model.Blocker)
	if s.busy || !ok {
		return
	}
	h, kind, id, name := s.p.h, s.p.kind, s.p.chat.ID, s.p.actionName()
	gs, canExit := h.Backend().(model.GroupService)
	canExit = canExit && kind == infoGroup && s.p.selfIsMember()
	s.busy = true
	showConfirm(h, reportConfirm(kind, name, canExit), func(ok, checked bool) {
		s.busy = false
		if !ok {
			return
		}
		extra := ""
		switch {
		case checked && kind == infoContact:
			extra = extraBlock
		case checked && canExit:
			extra = extraExit
		}
		type outcome struct{ report, extra error }
		runInfoCall(h, func(ctx context.Context) outcome {
			var o outcome
			o.report = bl.ReportChat(ctx, id)
			switch extra {
			case extraBlock:
				o.extra = bl.SetBlocked(ctx, id, true)
			case extraExit:
				o.extra = gs.LeaveGroup(ctx, id)
			}
			return o
		}, func(o outcome) {
			if o.report != nil && !errors.Is(o.report, model.ErrUnsupported) {
				log.Printf("chat info report %s: %v", id, o.report)
			}
			h.Toast(reportOutcome(o.report, extra, o.extra))
			if o.extra == nil {
				switch extra {
				case extraBlock:
					infoStateChanged(h, id, infoStateOf(h).setBlocked(id, true))
				case extraExit:
					markLeft(h, id)
				}
			}
		})
	})
}

// setChatBlocked blocks or unblocks jid off the main thread, with a toast
// either way.
func setChatBlocked(h *Host, jid, name string, block bool) {
	bl, ok := h.Backend().(model.Blocker)
	if !ok {
		return
	}
	runInfoCall(h, func(ctx context.Context) error { return bl.SetBlocked(ctx, jid, block) }, func(err error) {
		if err != nil {
			log.Printf("chat info block %s: %v", jid, err)
			if block {
				h.Toast(i18n.Tf(failBlock, name))
			} else {
				h.Toast(i18n.Tf(failUnblock, name))
			}
			return
		}
		infoStateChanged(h, jid, infoStateOf(h).setBlocked(jid, block))
		if block {
			h.Toast(i18n.Tf(doneBlock, name))
		} else {
			h.Toast(i18n.Tf(doneUnblock, name))
		}
	})
}

// leaveGroup exits chatID off the main thread.
func leaveGroup(h *Host, chatID string) {
	gs, ok := h.Backend().(model.GroupService)
	if !ok {
		return
	}
	runInfoCall(h, func(ctx context.Context) error { return gs.LeaveGroup(ctx, chatID) }, func(err error) {
		if err != nil {
			log.Printf("chat info leave %s: %v", chatID, err)
			h.Toast(i18n.T(failExit))
			return
		}
		markLeft(h, chatID)
		h.Toast(i18n.T(doneExit))
	})
}

// markLeft records that we left chatID and updates the panel and banner.
func markLeft(h *Host, chatID string) {
	changed := infoStateOf(h).setLeft(chatID, true)
	if p := hubOf(h).panel; p != nil && p.chat.ID == chatID && p.group != nil {
		g := *p.group
		g.SelfIsMember, g.SelfIsAdmin = false, false
		p.group = &g
	}
	infoStateChanged(h, chatID, changed)
}

// infoStateChanged re-renders the banners and the open panel of id after
// its block or membership state changed.
func infoStateChanged(h *Host, id string, changed bool) {
	if changed {
		refreshBanners(h, id)
	}
	if p := hubOf(h).panel; p != nil && !p.closed && p.chat.ID == id {
		p.refresh()
	}
}

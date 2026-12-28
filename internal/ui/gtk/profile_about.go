package gtkui

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func aboutUntil(until time.Time) string {
	if until.IsZero() {
		return i18n.T("Until I change it")
	}
	day := view.Date(until)
	if time.Until(until) <= 7*24*time.Hour {
		day = until.Weekday().String()
	}
	return i18n.Tf("Until %s at %s", day, view.Clock(until))
}

func aboutExpiry(d time.Duration) time.Time {
	if d == 0 {
		return time.Time{}
	}
	return time.Now().Add(d)
}

// Keep the draft separate from the displayed About. Closing with Escape,
// navigating away or simply opening the dialog never submits a change.
func (p *selfProfilePage) openAbout() {
	if p.modal != nil || p.svc == nil || p.busy || p.ctx.Err() != nil {
		return
	}
	h := p.h
	card := gtk.NewBox(gtk.OrientationVertical, 0)
	card.AddCSSClass("about-card")
	card.SetSizeRequest(min(500, max(260, h.Window().Width()-32)), -1)
	ctx, cancel := context.WithCancel(p.ctx)
	modal := pollShowModal(h, "about-overlay", card, func() { cancel(); p.modal = nil })
	if modal == nil {
		cancel()
		return
	}
	p.modal = modal
	header := gtk.NewBox(gtk.OrientationHorizontal, 4)
	header.AddCSSClass("about-heading")
	header.Append(callsButton(iconQuoteClose, i18n.T("Close"), "header-button", modal.close))
	header.Append(callsLabel(i18n.T("About"), "profile-value"))
	card.Append(header)
	body := gtk.NewBox(gtk.OrientationVertical, 0)
	body.AddCSSClass("about-body")
	card.Append(body)
	line := gtk.NewBox(gtk.OrientationHorizontal, 6)
	input := gtk.NewEntry()
	input.SetMaxLength(50)
	input.SetWidthChars(1)
	input.SetMaxWidthChars(1)
	input.SetHExpand(true)
	input.SetPlaceholderText(i18n.T("Share a thought"))
	input.AddCSSClass("about-input")
	setAccessibleLabel(input, i18n.T("About"))
	emoji := ""
	var picker *gtk.Button
	setEmoji := func(s string) {
		emoji = s
		if s == "" {
			picker.SetChild(newIcon(iconPollEmoji, 22, "profile-camera"))
		} else {
			picker.SetChild(gtk.NewLabel(s))
		}
	}
	picker = emojiPopoverButton(h, "about-emoji", setEmoji)
	setEmoji("")
	input.SetIconFromIconName(gtk.EntryIconSecondary, "window-close-symbolic")
	input.SetIconTooltipText(gtk.EntryIconSecondary, i18n.T("Clear"))
	input.ConnectIconRelease(func(_ gtk.EntryIconPosition) {
		setEmoji("")
		input.SetText("")
		input.GrabFocus()
	})
	line.Append(picker)
	line.Append(input)
	body.Append(line)
	count := callsLabel("0/50", "about-note")
	count.SetHAlign(gtk.AlignEnd)
	count.SetMarginEnd(12)
	body.Append(count)
	privacy := gtk.NewBox(gtk.OrientationHorizontal, 4)
	privacy.AddCSSClass("about-privacy")
	lock := newIcon(iconSettingsLock, 20, "profile-muted")
	lock.SetMarginEnd(20)
	privacy.Append(lock)
	privacy.Append(callsLabel(i18n.T("Visible in chats to:"), "about-note"))
	visibility := profileAction(i18n.T("Privacy"), "about-audience", func() {
		modal.close()
		openSettings(h).Select("privacy")
	})
	privacy.Append(visibility)
	body.Append(privacy)
	if svc, ok := h.Backend().(model.AccountPrivacy); ok {
		profileWork(h, ctx, func(w context.Context) string { v, _ := svc.PrivacyChoices(w); return v[model.PrivacyAbout] }, func(v string) {
			if v != "" {
				visibility.SetLabel(privacyValueText(v) + "  ›")
			}
		})
	}
	timed, supportsDuration := p.svc.(model.AboutEditor)
	durations := []time.Duration{time.Hour, 8 * time.Hour, 24 * time.Hour, 48 * time.Hour, 7 * 24 * time.Hour}
	choices := []string{i18n.T("1 hour"), i18n.T("8 hours"), i18n.T("1 day"), i18n.T("2 days"), i18n.T("1 week"), i18n.T("Custom"), i18n.T("Until I change it")}
	duration := gtk.NewDropDownFromStrings(choices)
	duration.SetSelected(2)
	duration.SetHExpand(true)
	duration.AddCSSClass("about-duration")
	setAccessibleLabel(duration, i18n.T("Duration"))
	custom := gtk.NewSpinButtonWithRange(1, 24*30, 1)
	custom.SetValue(24)
	setAccessibleLabel(custom, i18n.T("Duration in hours"))
	customRow := gtk.NewBox(gtk.OrientationHorizontal, 8)
	customRow.Append(custom)
	customRow.Append(gtk.NewLabel(i18n.T("hours")))
	hint := callsLabel("", "about-note")
	getDuration := func() time.Duration {
		i := int(duration.Selected())
		if !supportsDuration || i > len(durations) {
			return 0
		}
		if i == len(durations) {
			return time.Duration(custom.ValueAsInt()) * time.Hour
		}
		return durations[i]
	}
	if supportsDuration {
		row := gtk.NewBox(gtk.OrientationHorizontal, 12)
		row.SetMarginStart(10)
		timer := newIcon(iconInfoTimer, 22, "profile-muted")
		row.Append(timer)
		fields := gtk.NewBox(gtk.OrientationVertical, 3)
		selector := gtk.NewOverlay()
		selector.SetChild(duration)
		caption := callsLabel(i18n.T("Duration"), "about-note")
		caption.AddCSSClass("about-legend")
		caption.SetHAlign(gtk.AlignStart)
		caption.SetVAlign(gtk.AlignStart)
		caption.SetCanTarget(false)
		selector.AddOverlay(caption)
		fields.Append(selector)
		fields.Append(customRow)
		hint.SetMarginStart(12)
		fields.Append(hint)
		row.Append(fields)
		body.Append(row)
		changed := func() {
			customRow.SetVisible(int(duration.Selected()) == len(durations))
			hint.SetText(aboutUntil(aboutExpiry(getDuration())))
		}
		duration.NotifyProperty("selected", changed)
		custom.ConnectValueChanged(changed)
		changed()
	}
	presets := gtk.NewBox(gtk.OrientationVertical, 0)
	presets.AddCSSClass("about-presets")
	for _, item := range []struct{ icon, text string }{
		{"🟢", i18n.T("Free to chat")}, {"⏰", i18n.T("Slow to respond")}, {"🥳", i18n.T("Hanging with friends")}, {"✈️", i18n.T("Travelling")}, {"🔥", i18n.T("Excited!")},
	} {
		button := profileAction(item.icon+"    "+item.text, "about-preset", func() { setEmoji(item.icon); input.SetText(item.text); input.GrabFocus(); input.SetPosition(-1) })
		gtk.BaseWidget(button.Child()).SetHAlign(gtk.AlignStart)
		presets.Append(button)
	}
	card.Append(presets)
	footer := gtk.NewBox(gtk.OrientationHorizontal, 8)
	footer.AddCSSClass("about-footer")
	status := callsLabel("", "about-note")
	status.SetHExpand(true)
	status.SetWrap(true)
	footer.Append(status)
	busy := false
	apply := func() {
		text, icon, d := strings.TrimSpace(input.Text()), emoji, getDuration()
		if text == "" || busy || ctx.Err() != nil {
			return
		}
		busy = true
		card.SetSensitive(false)
		svc := p.svc
		profileWork(h, ctx, func(w context.Context) error {
			if supportsDuration {
				return timed.SetTimedAbout(w, text, icon, d)
			}
			return svc.SetProfileAbout(w, strings.TrimSpace(icon+" "+text))
		}, func(err error) {
			busy = false
			card.SetSensitive(true)
			if err != nil {
				status.SetText(i18n.T("Couldn’t save your profile. Please try again."))
				return
			}
			p.about.SetText(strings.TrimSpace(icon + " " + text))
			p.until.SetText(aboutUntil(aboutExpiry(d)))
			modal.close()
		})
	}
	submit := callsButton(iconProfileCheck, i18n.T("Save"), "about-submit", apply)
	submit.SetSensitive(false)
	input.ConnectChanged(func() {
		count.SetText(fmt.Sprintf("%d/50", utf8.RuneCountInString(input.Text())))
		submit.SetSensitive(strings.TrimSpace(input.Text()) != "")
	})
	input.ConnectActivate(apply)
	footer.Append(submit)
	card.Append(footer)
	input.GrabFocus()
}

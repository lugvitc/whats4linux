package gtkui

import (
	"context"
	"strings"
	"time"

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
		day = view.WeekdayName(until.Weekday())
	}
	return i18n.Tf("Until %s at %s", day, view.Clock(until))
}

func aboutExpiry(d time.Duration) time.Time {
	if d == 0 {
		return time.Time{}
	}
	return time.Now().Add(d)
}

// Draw the normal About row until the pencil is clicked. The duration,
// presets and audience controls only live for the current edit.
func (f *profileForm) addAbout(page *settingsPage) {
	field := f.addField(i18n.T("About"), i18n.T("Share a thought"), 139)
	until := newSettingsParagraph("")
	until.AddCSSClass("settings-row-desc")
	field.row.Append(until)
	var expiry time.Time
	update := func(v model.ProfileAbout) {
		field.set(v.Text)
		expiry = v.ExpiresAt
		until.SetText(aboutUntil(expiry))
	}
	var loaded bool
	load := func() {
		field.edit.SetSensitive(false)
		f.loadAbout(func(v model.ProfileAbout, err error) {
			if err != nil {
				field.value.SetText(i18n.T("Couldn’t load your About"))
				field.edit.SetTooltipText(i18n.T("Retry"))
				field.edit.SetSensitive(true)
				return
			}
			loaded = true
			field.edit.SetTooltipText(i18n.T("Edit About"))
			update(v)
		})
	}
	load()

	var emoji, savedEmoji string
	var picker *gtk.Button
	setEmoji := func(s string) {
		emoji = s
		if s == "" {
			picker.SetChild(newIcon(iconPollEmoji, 22, "profile-camera"))
		} else {
			picker.SetChild(gtk.NewLabel(s))
		}
	}
	picker = emojiPopoverButton(f.h, "header-button", setEmoji)
	field.line.Prepend(picker)
	field.input.SetIconFromIconName(gtk.EntryIconSecondary, "window-close-symbolic")
	field.input.SetIconTooltipText(gtk.EntryIconSecondary, i18n.T("Clear"))
	field.input.ConnectIconRelease(func(_ gtk.EntryIconPosition) {
		setEmoji("")
		field.input.SetText("")
		field.input.GrabFocus()
	})
	timed, canTime := f.svc.(model.AboutEditor)
	var duration func() (time.Duration, bool)
	field.begin = func() bool {
		if !loaded {
			load()
			return false
		}
		until.SetVisible(false)
		setEmoji(savedEmoji)
		if savedEmoji != "" {
			field.input.SetText(strings.TrimPrefix(field.current, savedEmoji+" "))
		}
		options := gtk.NewBox(gtk.OrientationVertical, 12)
		field.editor.InsertChildAfter(options, field.line)
		ctx, cancel := context.WithCancel(f.ctx)
		field.reset = func() {
			cancel()
			field.editor.Remove(options)
			field.reset = nil
			duration = nil
			until.SetVisible(true)
		}
		presets := []struct{ icon, text string }{
			{"🟢", i18n.T("Free to chat")}, {"⏰", i18n.T("Slow to respond")}, {"🥳", i18n.T("Hanging with friends")}, {"✈️", i18n.T("Travelling")}, {"🔥", i18n.T("Excited!")},
		}
		labels := []string{i18n.T("Choose a preset")}
		for _, p := range presets {
			labels = append(labels, p.icon+"  "+p.text)
		}
		preset := newSettingsDropdown(i18n.T("Suggestions"), labels, 0, func(i int) {
			if i == 0 {
				return
			}
			p := presets[i-1]
			setEmoji(p.icon)
			field.input.SetText(p.text)
			field.input.GrabFocus()
			field.input.SetPosition(-1)
		})
		preset.dd.AddCSSClass("about-presets")
		options.Append(preset.Widget())
		if canTime {
			duration = addAboutDuration(options, expiry, field.current == "")
		}
		privacy, audience := newSettingsDetailLink(i18n.T("Visible in chats to"), i18n.T("Privacy"), func() { page.Select("privacy") })
		options.Append(privacy)
		if svc, ok := f.h.Backend().(model.AccountPrivacy); ok {
			profileWork(f.h, ctx, func(ctx context.Context) string {
				choices, _ := svc.PrivacyChoices(ctx)
				return choices[model.PrivacyAbout]
			}, func(v string) {
				if v != "" {
					audience.SetText(privacyValueText(v))
				}
			})
		}
		return true
	}
	field.save = func(text string) {
		icon := emoji
		if text == "" {
			icon = ""
		}
		value := strings.TrimSpace(icon + " " + text)
		var d time.Duration
		var changed bool
		if duration != nil && value != "" {
			d, changed = duration()
		}
		if value == field.current && !changed {
			field.finish()
			return
		}
		svc := f.svc
		f.run(func(ctx context.Context) error {
			if canTime {
				return timed.SetTimedAbout(ctx, text, icon, d)
			}
			return svc.SetProfileAbout(ctx, value)
		}, func() {
			savedEmoji = icon
			update(model.ProfileAbout{Text: value, ExpiresAt: aboutExpiry(d)})
			field.finish()
		})
	}
}

// Keep the previous expiry unless the user picks a new duration.
func addAboutDuration(options *gtk.Box, expiry time.Time, empty bool) func() (time.Duration, bool) {
	durations := []time.Duration{time.Hour, 8 * time.Hour, 24 * time.Hour, 48 * time.Hour, 7 * 24 * time.Hour}
	labels := []string{i18n.T("1 hour"), i18n.T("8 hours"), i18n.T("1 day"), i18n.T("2 days"), i18n.T("1 week"), i18n.T("Custom"), i18n.T("Until I change it")}
	initial := len(labels) - 1
	if empty {
		initial = 2
	} else if !expiry.IsZero() {
		initial = len(labels)
		labels = append(labels, aboutUntil(expiry))
	}
	customRow := gtk.NewBox(gtk.OrientationHorizontal, 8)
	custom := gtk.NewSpinButtonWithRange(1, 24*30, 1)
	custom.SetValue(24)
	setAccessibleLabel(custom, i18n.T("Duration in hours"))
	customRow.Append(custom)
	customRow.Append(gtk.NewLabel(i18n.T("hours")))
	customRow.SetVisible(false)
	duration := newSettingsDropdown(i18n.T("Duration"), labels, initial, func(i int) { customRow.SetVisible(i == len(durations)) })
	duration.dd.AddCSSClass("about-duration")
	options.Append(duration.Widget())
	options.Append(customRow)
	return func() (time.Duration, bool) {
		i := duration.Selected()
		switch {
		case i >= 0 && i < len(durations):
			return durations[i], i != initial
		case i == len(durations):
			return time.Duration(custom.ValueAsInt()) * time.Hour, true
		case i == len(durations)+2:
			return max(0, time.Until(expiry).Round(time.Second)), false
		default:
			return 0, i != initial
		}
	}
}

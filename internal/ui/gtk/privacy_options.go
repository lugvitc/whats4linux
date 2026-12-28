package gtkui

import (
	"context"
	"strconv"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

type privacyPage struct {
	sc       *settingsCtx
	svc      model.AccountPrivacy
	labels   map[string]*gtk.Label
	values   model.PrivacyChoices
	audience model.StatusAudience
	ids      []string
	closed   bool
}

func privacyValueText(value string) string {
	switch value {
	case "all":
		return i18n.T("Everyone")
	case "contacts":
		return i18n.T("My contacts")
	case "none":
		return i18n.T("Nobody")
	case "known":
		return i18n.T("Silence unknown callers")
	case "match_last_seen":
		return i18n.T("Same as last seen")
	case "contact_blacklist":
		return i18n.T("My contacts except…")
	}
	return i18n.T("Unavailable")
}

func (p *privacyPage) load() {
	p.sc.OnLeave(func() { p.closed = true })
	h := p.sc.Host
	p.svc, _ = h.Backend().(model.AccountPrivacy)
	p.labels["app-lock"].SetText(i18n.T("Unavailable on this device"))
	p.labels["default-timer"].SetText(i18n.T("Set a timer for new chats"))
	if p.svc == nil {
		for _, l := range p.labels {
			l.SetText(i18n.T("Unavailable on this device"))
		}
		return
	}
	runInfoCall(h, func(ctx context.Context) model.PrivacyChoices {
		s, _ := p.svc.PrivacyChoices(ctx)
		return s
	}, func(v model.PrivacyChoices) {
		if p.closed {
			return
		}
		p.values = v
		p.syncLabels()
	})
	runInfoCall(h, func(ctx context.Context) model.StatusAudience {
		if svc, ok := h.Backend().(interface {
			StatusPrivacy(context.Context) (model.StatusAudience, error)
		}); ok {
			a, _ := svc.StatusPrivacy(ctx)
			return a
		}
		return model.StatusAudience{}
	}, func(a model.StatusAudience) {
		if p.closed {
			return
		}
		p.audience = a
		p.labels["status"].SetText(statusAudienceLabel(a))
	})
	runInfoCall(h, func(ctx context.Context) []string {
		ids, err := p.svc.BlockedContacts(ctx)
		if err != nil {
			return nil
		}
		if ids == nil {
			return []string{}
		}
		return ids
	}, func(ids []string) {
		if p.closed {
			return
		}
		p.ids = ids
		count := i18n.T("Unavailable")
		if ids != nil {
			count = strconv.Itoa(len(ids))
		}
		p.labels["blocked"].SetText(count)
	})
}

func (p *privacyPage) syncLabels() {
	for id, key := range map[string]model.PrivacyKey{"last-seen": model.PrivacyLastSeen, "profile-picture": model.PrivacyPhoto, "about": model.PrivacyAbout, "groups": model.PrivacyGroups, "calls": model.PrivacyCalls} {
		p.labels[id].SetText(privacyValueText(p.values[key]))
	}
}
func (p *privacyPage) ready(id string) bool {
	if p.labels[id].Text() == i18n.T("Loading…") {
		p.sc.Host.Toast(i18n.T("Privacy settings are loading"))
		return false
	}
	if p.svc == nil {
		p.sc.Host.Toast(i18n.T("Unavailable on this device"))
		return false
	}
	return true
}

func (p *privacyPage) choices(title string, keys ...model.PrivacyKey) {
	if !p.ready("last-seen") {
		return
	}
	if len(p.values) == 0 {
		p.sc.Host.Toast(i18n.T("Couldn’t load privacy settings. Check your connection and reopen Privacy."))
		return
	}
	col := newSettingsColumn("privacy-options")
	col.SetSpacing(4)
	for _, key := range keys {
		opts := []string{"all", "contacts", "none"}
		question := title
		switch key {
		case model.PrivacyLastSeen:
			question = i18n.T("Who can see my last seen")
		case model.PrivacyOnline:
			question = i18n.T("Who can see when I’m online")
			opts = []string{"all", "match_last_seen"}
		case model.PrivacyPhoto:
			question = i18n.T("Who can see my profile picture")
		case model.PrivacyAbout:
			question = i18n.T("Who can see my About")
		case model.PrivacyGroups:
			question = i18n.T("Who can add me to groups")
			opts = []string{"all", "contacts"}
		case model.PrivacyCalls:
			question = i18n.T("Incoming calls")
			opts = []string{"all", "known"}
		}
		col.Append(newSettingsHeading(question))
		if p.values[key] == "" {
			col.Append(newSettingsParagraph(i18n.T("Unavailable")))
			continue
		}
		if p.values[key] == "contact_blacklist" {
			opts = append(opts, "contact_blacklist")
		}
		buttons := map[string]*gtk.CheckButton{}
		var first *gtk.CheckButton
		for _, value := range opts {
			b := gtk.NewCheckButtonWithLabel(privacyValueText(value))
			if first == nil {
				first = b
			} else {
				b.SetGroup(first)
			}
			b.AddCSSClass("privacy-choice")
			buttons[value] = b
			b.SetActive(value == p.values[key])
			col.Append(b)
		}
		for value, b := range buttons {
			if value == "contact_blacklist" {
				b.SetSensitive(false)
				continue
			}
			b.ConnectToggled(func() {
				if !b.Active() || p.closed || value == p.values[key] {
					return
				}
				previous := p.values[key]
				reset := func() {
					if old := buttons[previous]; old != nil {
						old.SetActive(true)
					} else {
						b.SetActive(false)
					}
				}
				save := func() {
					col.SetSensitive(false)
					runInfoCall(p.sc.Host, func(ctx context.Context) error { return p.svc.SetPrivacyChoice(ctx, key, value) }, func(err error) {
						if p.closed {
							return
						}
						col.SetSensitive(true)
						if err != nil {
							reset()
							p.sc.Host.Toast(i18n.T("Couldn’t update privacy settings"))
							return
						}
						p.values[key] = value
						p.syncLabels()
					})
				}
				if previous == "contact_blacklist" {
					showConfirm(p.sc.Host, confirmSpec{Title: i18n.T("Change who can see this?"), Body: i18n.T("This replaces your current exceptions. You can edit individual exceptions on your phone."), Confirm: i18n.T("Change"), SafeDefault: true}, func(ok, _ bool) {
						if p.closed {
							return
						}
						if ok {
							save()
						} else {
							reset()
						}
					})
				} else {
					save()
				}
			})
		}
	}
	if keys[0] != model.PrivacyCalls {
		col.Append(newSettingsParagraph(i18n.T("Manage individual contact exceptions on your phone.")))
	}
	p.sc.Push(title, col)
}

func (p *privacyPage) timer() {
	if !p.ready("default-timer") {
		return
	}
	col := newSettingsColumn("privacy-options")
	col.Append(newSettingsHeading(i18n.T("Default message timer")))
	col.Append(newSettingsParagraph(i18n.T("Choose how long messages stay in new chats. Check the current timer on your phone.")))
	for _, opt := range []struct {
		title string
		days  int
	}{{i18n.T("24 hours"), 1}, {i18n.T("7 days"), 7}, {i18n.T("90 days"), 90}, {i18n.T("Off"), 0}} {
		button := gtk.NewButtonWithLabel(opt.title)
		button.AddCSSClass("settings-link")
		button.AddCSSClass("flat")
		button.ConnectClicked(func() {
			col.SetSensitive(false)
			runInfoCall(p.sc.Host, func(ctx context.Context) error {
				return p.svc.SetDefaultMessageTimer(ctx, time.Duration(opt.days)*24*time.Hour)
			}, func(err error) {
				if p.closed {
					return
				}
				col.SetSensitive(true)
				if err != nil {
					p.sc.Host.Toast(i18n.T("Couldn’t update the timer"))
					return
				}
				p.labels["default-timer"].SetText(opt.title)
				p.sc.Host.Toast(i18n.Tf("Default message timer set to %s", opt.title))
			})
		})
		col.Append(button)
	}
	p.sc.Push(i18n.T("Default message timer"), col)
}

func (p *privacyPage) status() {
	if !p.ready("status") {
		return
	}
	col := newSettingsColumn("privacy-options")
	col.Append(newSettingsHeading(i18n.T("Status")))
	col.Append(newSettingsParagraph(statusAudienceLabel(p.audience)))
	col.Append(newSettingsParagraph(i18n.T("Change who sees your updates in Settings → Privacy → Status on your phone.")))
	for _, id := range p.audience.List {
		col.Append(newSettingsParagraph(p.name(id)))
	}
	p.sc.Push(i18n.T("Status"), col)
}

func (p *privacyPage) name(id string) string {
	if name, ok := p.sc.Host.Name(id); ok && name != "" {
		return name
	}
	return jidFallbackName(id)
}

func (p *privacyPage) blocked() {
	if !p.ready("blocked") {
		return
	}
	col := newSettingsColumn("privacy-options")
	col.Append(newSettingsHeading(i18n.T("Blocked contacts")))
	h := p.sc.Host
	if p.ids == nil {
		h.Toast(i18n.T("Couldn’t load blocked contacts"))
		return
	}
	count := len(p.ids)
	empty := newSettingsParagraph(i18n.T("No blocked contacts"))
	empty.SetVisible(count == 0)
	col.Append(empty)
	for _, id := range p.ids {
		name := p.name(id)
		var row *gtk.Button
		row, _ = newSettingsDetailLink(name, i18n.T("Unblock"), func() {
			svc, ok := h.Backend().(model.Blocker)
			if !ok {
				return
			}
			showConfirm(h, confirmSpec{Title: i18n.Tf("Unblock %s?", name), Confirm: i18n.T("Unblock"), SafeDefault: true}, func(ok, _ bool) {
				if !ok || p.closed {
					return
				}
				row.SetSensitive(false)
				runInfoCall(h, func(ctx context.Context) error { return svc.SetBlocked(ctx, id, false) }, func(err error) {
					if err == nil {
						infoStateChanged(h, id, infoStateOf(h).setBlocked(id, false))
					}
					if p.closed {
						return
					}
					if err != nil {
						row.SetSensitive(true)
						h.Toast(i18n.Tf(failUnblock, name))
						return
					}
					col.Remove(row)
					count--
					empty.SetVisible(count == 0)
					p.labels["blocked"].SetText(strconv.Itoa(count))
				})
			})
		})
		col.Append(row)
	}
	p.sc.Push(i18n.T("Blocked contacts"), col)
}

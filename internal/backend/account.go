package backend

import (
	"bytes"
	"context"
	"image/jpeg"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types"
)

var _ model.AccountEditor = (*Backend)(nil)
var _ model.AccountPrivacy = (*Backend)(nil)

func (b *Backend) ProfileAbout(ctx context.Context) (model.ProfileAbout, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.ProfileAbout{}, err
	}
	defer done()
	c, err := b.loggedIn()
	if err != nil {
		return model.ProfileAbout{}, err
	}
	me := b.self()
	if me.PN.IsEmpty() {
		return model.ProfileAbout{}, ErrNotReady
	}
	cache, jid, now := b.abouts(), b.ownJID(), b.clock()
	cache.mu.Lock()
	last := cache.m[jid]
	cache.mu.Unlock()
	// Opening the drawer repeatedly shouldn't keep triggering device lookups.
	// A local change also needs time to propagate to the user-info query.
	if age := now.Sub(last.at); !last.at.IsZero() && age >= 0 && age < 30*time.Second && (last.expiresAt.IsZero() || now.Before(last.expiresAt)) {
		return model.ProfileAbout{Text: last.about, ExpiresAt: last.expiresAt}, nil
	}
	gc, err := groupClient(c)
	if err != nil {
		return model.ProfileAbout{}, err
	}
	users, err := gc.GetUserInfo(ctx, []types.JID{me.PN})
	if err != nil {
		return model.ProfileAbout{}, err
	}
	for id, u := range users {
		if !me.has(id) {
			continue
		}
		entry := aboutEntry{about: validUTF8(u.Status), at: now, verified: u.VerifiedName != nil}
		if last.expiresAt.After(now) && (entry.about == last.about || entry.about == last.rawText) {
			entry.about, entry.rawText, entry.expiresAt = last.about, last.rawText, last.expiresAt
		}
		// A read that began before a successful save must not undo that save.
		cache.mu.Lock()
		if current := cache.m[jid]; current != last {
			entry = current
		} else {
			cache.m[jid] = entry
		}
		cache.mu.Unlock()
		return model.ProfileAbout{Text: entry.about, ExpiresAt: entry.expiresAt}, nil
	}
	return model.ProfileAbout{}, model.ErrNotFound
}

func (b *Backend) SetProfileName(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 25 || strings.ContainsAny(name, "\r\n\x00") {
		return model.ErrInvalid
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	c, err := b.loggedIn()
	if err != nil {
		return err
	}
	if err = c.SendAppState(ctx, appstate.BuildSettingPushName(name)); err == nil {
		b.handlePushNameSetting()
	}
	return err
}

func (b *Backend) SetProfileAbout(ctx context.Context, text string) error {
	return b.SetTimedAbout(ctx, text, "", 0)
}

func (b *Backend) SetTimedAbout(ctx context.Context, text, emoji string, duration time.Duration) error {
	if duration < 0 || duration > 30*24*time.Hour || duration%time.Second != 0 ||
		!utf8.ValidString(emoji) || strings.ContainsRune(emoji, 0) || len(emoji) > 128 {
		return model.ErrInvalid
	}
	text = strings.TrimSpace(text)
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > 139 || strings.ContainsRune(text, 0) {
		return model.ErrInvalid
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	c, err := b.loggedIn()
	if err != nil {
		return err
	}
	input := types.SetStatusInput{Text: &text}
	input.Duration.Duration = duration
	if emoji != "" {
		input.Emoji = &types.SetStatusEmoji{Content: emoji}
	}
	if err := c.SetStatusMessage(ctx, input); err != nil {
		return err
	}
	entry := aboutEntry{about: strings.TrimSpace(emoji + " " + text), rawText: text, at: b.clock()}
	if duration > 0 {
		entry.expiresAt = entry.at.Add(duration)
	}
	b.abouts().put(b.ownJID(), entry)
	return nil
}

func (b *Backend) SetProfilePhoto(ctx context.Context, photo []byte) error {
	if photo != nil {
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(photo))
		if err != nil || cfg.Width != cfg.Height || cfg.Width < 1 || cfg.Width > 1024 {
			return model.ErrInvalid
		}
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	c, err := b.loggedIn()
	if err != nil {
		return err
	}
	w, ok := c.(interface {
		SetGroupPhoto(context.Context, types.JID, []byte) (string, error)
	})
	if !ok {
		return model.ErrUnsupported
	}
	// The picture IQ targets a JID. Always bind it to this device's own account.
	me := c.DeviceStore().GetJID().ToNonAD()
	if me.IsEmpty() {
		return model.ErrNotAllowed
	}
	if _, err := w.SetGroupPhoto(ctx, me, photo); err != nil {
		return err
	}
	b.refreshAvatar(b.ownJID(), photo == nil)
	return nil
}

func (b *Backend) PrivacyChoices(ctx context.Context) (model.PrivacyChoices, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	pc, err := b.privacyClientOf()
	if err != nil {
		return nil, err
	}
	s, err := pc.TryFetchPrivacySettings(ctx, true)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, model.ErrOffline
	}
	return model.PrivacyChoices{model.PrivacyLastSeen: string(s.LastSeen), model.PrivacyOnline: string(s.Online), model.PrivacyPhoto: string(s.Profile), model.PrivacyAbout: string(s.Status), model.PrivacyGroups: string(s.GroupAdd), model.PrivacyCalls: string(s.CallAdd)}, nil
}

// The simple category API cannot edit exclusion lists. Never submit a
// blacklist without the user's chosen contacts, or write unrelated switches.
func validPrivacyChoice(k model.PrivacyKey, value string) bool {
	switch k {
	case model.PrivacyLastSeen, model.PrivacyPhoto, model.PrivacyAbout:
		return value == "all" || value == "contacts" || value == "none"
	case model.PrivacyGroups:
		return value == "all" || value == "contacts"
	case model.PrivacyOnline:
		return value == "all" || value == "match_last_seen"
	case model.PrivacyCalls:
		return value == "all" || value == "known"
	}
	return false
}
func (b *Backend) SetPrivacyChoice(ctx context.Context, k model.PrivacyKey, value string) error {
	if !validPrivacyChoice(k, value) {
		return model.ErrInvalid
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	pc, err := b.privacyClientOf()
	if err != nil {
		return err
	}
	_, err = pc.SetPrivacySetting(ctx, types.PrivacySettingType(k), types.PrivacySetting(value))
	return err
}

func (b *Backend) SetDefaultMessageTimer(ctx context.Context, d time.Duration) error {
	switch d {
	case 0, 24 * time.Hour, 7 * 24 * time.Hour, 90 * 24 * time.Hour:
	default:
		return model.ErrInvalid
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	c, err := b.loggedIn()
	if err != nil {
		return err
	}
	w, ok := c.(interface {
		SetDefaultDisappearingTimer(context.Context, time.Duration) error
	})
	if !ok {
		return model.ErrUnsupported
	}
	return w.SetDefaultDisappearingTimer(ctx, d)
}

func (b *Backend) BlockedContacts(ctx context.Context) ([]string, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	c, err := b.loggedIn()
	if err != nil {
		return nil, err
	}
	cache := b.blocks()
	if err := b.ensureBlocklist(ctx, cache, c); err != nil {
		return nil, err
	}
	cache.mu.Lock()
	ids := make([]string, 0, len(cache.set))
	for _, id := range cache.set {
		if id != "" {
			ids = append(ids, id)
		}
	}
	cache.mu.Unlock()
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

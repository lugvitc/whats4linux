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

func (b *Backend) ProfileAbout(ctx context.Context) (string, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return "", err
	}
	defer done()
	c, err := b.loggedIn()
	if err != nil {
		return "", err
	}
	gc, err := groupClient(c)
	if err != nil {
		return "", err
	}
	j := c.DeviceStore().GetJID().ToNonAD()
	users, err := gc.GetUserInfo(ctx, []types.JID{j})
	if err != nil {
		return "", err
	}
	for id, u := range users {
		if id == j || len(users) == 1 {
			return validUTF8(u.Status), nil
		}
	}
	return "", model.ErrNotFound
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
	w, ok := c.(interface {
		SetStatusMessage(context.Context, types.SetStatusInput) error
	})
	if !ok {
		return model.ErrUnsupported
	}
	if err := w.SetStatusMessage(ctx, types.SetStatusInput{Text: &text}); err != nil {
		return err
	}
	b.abouts().put(b.ownJID(), aboutEntry{about: text, at: b.clock()})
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

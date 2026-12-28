package fake

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
)

// GetMyBusinessProfile returns the logged-in account's business profile, or
// ErrNotFound when the account is not a business account.
func (b *Backend) GetMyBusinessProfile(ctx context.Context) (model.BusinessProfile, error) {
	if err := ctx.Err(); err != nil {
		return model.BusinessProfile{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return model.BusinessProfile{}, ErrClosed
	}
	if b.x.business == nil {
		return model.BusinessProfile{}, fmt.Errorf("fake: account is not a business account: %w", model.ErrNotFound)
	}
	return cloneBusinessProfile(*b.x.business), nil
}

// UpdateBusinessProfile validates and applies a delta to the fake business
// profile. Clearing all editable fields is allowed; the profile stays a
// business account.
func (b *Backend) UpdateBusinessProfile(ctx context.Context, update model.BusinessProfileUpdate) error {
	if err := update.Validate(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if b.x.business == nil {
		return fmt.Errorf("fake: account is not a business account: %w", model.ErrNotFound)
	}
	if update.Address != nil {
		b.x.business.Address = *update.Address
	}
	if update.Email != nil {
		b.x.business.Email = *update.Email
	}
	if update.Description != nil {
		b.x.business.Description = *update.Description
	}
	if update.Websites != nil {
		b.x.business.Websites = slices.Clone(*update.Websites)
	}
	if update.Categories != nil {
		b.x.business.Categories = slices.Clone(*update.Categories)
	}
	if update.Hours != nil {
		b.x.business.BusinessHoursTimeZone = update.Hours.TimeZone
		hours := make([]model.BusinessHoursConfig, 0, len(update.Hours.Days))
		for _, day := range update.Hours.Days {
			config := model.BusinessHoursConfig{DayOfWeek: day.DayOfWeek, Mode: day.Mode}
			if day.Mode == "specific_hours" {
				config.OpenTime = strconv.Itoa(day.OpenTime)
				config.CloseTime = strconv.Itoa(day.CloseTime)
			}
			hours = append(hours, config)
		}
		b.x.business.BusinessHours = hours
	}
	return nil
}

func cloneBusinessProfile(p model.BusinessProfile) model.BusinessProfile {
	p.Websites = slices.Clone(p.Websites)
	p.Categories = slices.Clone(p.Categories)
	p.BusinessHours = slices.Clone(p.BusinessHours)
	return p
}

var _ model.AccountEditor = (*Backend)(nil)

func (b *Backend) SetProfileName(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, "\r\n\x00") || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 25 {
		return model.ErrInvalid
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.closed {
		return ErrClosed
	}
	b.selfName = name
	if ci, ok := b.x.contacts[selfJID]; ok {
		ci.Name, ci.PushName = name, name
		b.x.contacts[selfJID] = ci
	}
	b.emitLocked(model.Event{Type: model.EventPictureUpdate, JID: selfJID})
	return nil
}

func (b *Backend) ProfileAbout(ctx context.Context) (model.ProfileAbout, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return model.ProfileAbout{}, err
	}
	if b.closed {
		return model.ProfileAbout{}, ErrClosed
	}
	b.expireAboutLocked()
	return model.ProfileAbout{Text: b.x.contacts[selfJID].About, ExpiresAt: b.aboutUntil}, nil
}

func (b *Backend) SetProfileAbout(ctx context.Context, text string) error {
	return b.SetTimedAbout(ctx, text, "", 0)
}

func (b *Backend) SetTimedAbout(ctx context.Context, text, emoji string, duration time.Duration) error {
	text = strings.TrimSpace(text)
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > 139 || strings.ContainsRune(text, 0) || duration < 0 || duration > 30*24*time.Hour || duration%time.Second != 0 ||
		!utf8.ValidString(emoji) || strings.ContainsRune(emoji, 0) || len(emoji) > 128 {
		return model.ErrInvalid
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.closed {
		return ErrClosed
	}
	if b.x.contacts == nil {
		b.x.contacts = make(map[string]model.ContactInfo)
	}
	ci := b.x.contacts[selfJID]
	ci.JID, ci.Name, ci.PushName, ci.Phone = selfJID, b.selfName, b.selfName, phoneOf(selfJID)
	b.aboutUntil = time.Time{}
	if duration > 0 {
		b.aboutUntil = b.opts.Now().Add(duration)
	}
	ci.About = strings.TrimSpace(emoji + " " + text)
	b.x.contacts[selfJID] = ci
	return nil
}

func (b *Backend) expireAboutLocked() {
	if !b.aboutUntil.IsZero() && !b.opts.Now().Before(b.aboutUntil) {
		ci := b.x.contacts[selfJID]
		ci.About = ""
		b.x.contacts[selfJID] = ci
		b.aboutUntil = time.Time{}
	}
}

func (b *Backend) SetProfilePhoto(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	var path string
	if data != nil {
		dir := b.opts.AvatarDir
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		if err := writeFileAtomic(dir, "account.jpg", data, 0600); err != nil {
			return err
		}
		path = filepath.Join(dir, "account.jpg")
	}
	if path == "" && b.avatars[selfJID] == filepath.Join(b.opts.AvatarDir, "account.jpg") {
		if err := os.Remove(b.avatars[selfJID]); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	b.avatars[selfJID] = path
	b.emitLocked(model.Event{Type: model.EventPictureUpdate, JID: selfJID})
	return nil
}

func (b *Backend) CoverPhotoPath(ctx context.Context, id, _ string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return "", ErrClosed
	}
	valid := id != "" && b.x.business != nil && id == b.x.business.CoverPhotoID
	dir := b.opts.MediaDir
	b.mu.Unlock()
	if !valid || dir == "" {
		return "", nil
	}
	path := filepath.Join(dir, id+".png")
	if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
		return path, nil
	}
	return "", nil
}

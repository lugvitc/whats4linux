package fake

import (
	"context"
	"fmt"
	"slices"
	"strconv"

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

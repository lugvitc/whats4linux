package fake

import (
	"sync"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestProfileConcurrentEdits(t *testing.T) {
	b, err := New(Options{Scenario: "m4", MediaDir: t.TempDir(), AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := t.Context()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 20 {
				if err := b.SetProfileName(ctx, "Test"); err != nil {
					t.Error(err)
				}
				if err := b.SetProfileAbout(ctx, "Available"); err != nil {
					t.Error(err)
				}
				addr := "New address"
				if err := b.UpdateBusinessProfile(ctx, model.BusinessProfileUpdate{Address: &addr}); err != nil {
					t.Error(err)
				}
			}
		})
		wg.Go(func() {
			for range 20 {
				if _, err := b.Self(ctx); err != nil {
					t.Error(err)
				}
				if _, err := b.ContactDetails(ctx, selfJID); err != nil {
					t.Error(err)
				}
				if _, err := b.ProfileAbout(ctx); err != nil {
					t.Error(err)
				}
				p, err := b.GetMyBusinessProfile(ctx)
				if err != nil {
					t.Error(err)
					return
				}
				p.Categories[0].ID = ""
				p.BusinessHours[0].Mode = ""
				p.Websites[0] = ""
			}
		})
	}
	wg.Wait()
	p, err := b.GetMyBusinessProfile(ctx)
	if err != nil || p.Address != "New address" || p.Categories[0].ID == "" || p.BusinessHours[0].Mode == "" || p.Websites[0] == "" {
		t.Fatal("profile reads shared mutable state or an update dropped a field")
	}
}

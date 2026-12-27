package backend

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestAccountChoiceValidation(t *testing.T) {
	for _, tc := range []struct {
		k  model.PrivacyKey
		v  string
		ok bool
	}{
		{model.PrivacyLastSeen, "none", true}, {model.PrivacyOnline, "match_last_seen", true}, {model.PrivacyCalls, "known", true}, {model.PrivacyGroups, "contacts", true}, {model.PrivacyPhoto, "all", true}, {model.PrivacyAbout, "contacts", true},
		{model.PrivacyLastSeen, "known", false}, {model.PrivacyPhoto, "contact_blacklist", false}, {model.PrivacyOnline, "none", false}, {model.PrivacyGroups, "none", false}, {"readreceipts", "all", false},
	} {
		if validPrivacyChoice(tc.k, tc.v) != tc.ok {
			t.Errorf("%+v", tc)
		}
	}
	b := &Backend{}
	ctx := context.Background()
	for _, err := range []error{b.SetProfileName(ctx, "  "), b.SetProfileName(ctx, strings.Repeat("😃", 26)), b.SetProfileAbout(ctx, strings.Repeat("a", 140)), b.SetProfilePhoto(ctx, []byte("invalid")), b.SetDefaultMessageTimer(ctx, time.Hour), b.SetPrivacyChoice(ctx, "other", "contacts")} {
		if !errors.Is(err, model.ErrInvalid) {
			t.Errorf("invalid input returned %v", err)
		}
	}
}

func TestSaveOnePrivacyChoice(t *testing.T) {
	b, client := m6sTestPrivacy(t)
	client.pmu.Lock()
	client.p.LastSeen = "none"
	client.p.Online = "match_last_seen"
	client.p.Profile = "contact_blacklist"
	client.pmu.Unlock()
	ctx := context.Background()
	opts, err := b.PrivacyChoices(ctx)
	if err != nil || opts[model.PrivacyLastSeen] != "none" || opts[model.PrivacyOnline] != "match_last_seen" || opts[model.PrivacyPhoto] != "contact_blacklist" {
		t.Fatalf("read %v %v", opts, err)
	}
	if err := b.SetPrivacyChoice(ctx, model.PrivacyOnline, "all"); err != nil {
		t.Fatal(err)
	}
	if got := client.setLog(); len(got) != 1 || got[0] != "online=all" {
		t.Fatalf("unexpected changes %v", got)
	}
}

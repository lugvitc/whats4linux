package backend

import (
	"context"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
)

// privacyClient is the part of *whatsmeow.Client the privacy settings use;
// waAdapter satisfies it through the embedded client. A waClient without
// it (test fakes) has no privacy settings: model.ErrUnsupported.
type privacyClient interface {
	TryFetchPrivacySettings(ctx context.Context, ignoreCache bool) (*types.PrivacySettings, error)
	SetPrivacySetting(ctx context.Context, name types.PrivacySettingType, value types.PrivacySetting) (types.PrivacySettings, error)
}

var _ privacyClient = waAdapter{}

// Timeouts of the privacy round trips.
var (
	privacyFetchTimeout = 5 * time.Second
	privacyApplyTimeout = 10 * time.Second
)

// privacyState is the part of model.Settings that lives on the WhatsApp
// server.
type privacyState struct{ ReadReceipts, BlockUnknown bool }

// privacyOf is s's server-side part.
func privacyOf(s model.Settings) privacyState {
	return privacyState{ReadReceipts: s.ReadReceipts, BlockUnknown: s.BlockUnknown}
}

// Server categories and values of the two switches.
//
// ReadReceipts is the "readreceipts" category: all (on) / none (off).
//
// BlockUnknown ("Block unknown account messages": WhatsApp blocks messages
// from unknown accounts above a certain volume) is the "messages" category:
// contacts (on) / all (off). Evidence (checked 2026-12-12): the category
// was introduced with that very feature — Baileys PR #1071 "Feat: Block
// messages from unknown numbers" (opened 2024-10-01, when WhatsApp rolled
// the setting out; merged 2025-03-01) adds updateMessagesPrivacy, which
// sends <category name="messages" value="all|contacts"/>, and its tests
// on WhatsApp Beta confirm it drives that switch. whatsmeow only learned
// the category names later (PR #1075, 2026-02-18, "add support for new
// privacy settings": messages all|contacts, defense on_standard|off,
// stickers) without describing them. "defense" (on_standard/off) is not
// used: its values describe a protection mode, not an unknown-sender
// block, and it appeared with WhatsApp's 2026 strict account settings
// (inferred from the value names and timing; no source names it).
const (
	privacyCatReadReceipts = types.PrivacySettingTypeReadReceipts
	privacyCatBlockUnknown = types.PrivacySettingTypeMessages
	privacyBlockOn         = types.PrivacySettingContacts
	privacyBlockOff        = types.PrivacySettingAll
)

// privacyReadReceipts and privacyBlockUnknown decode one category; ok is
// false for a value the switch does not know (undefined included).
func privacyReadReceipts(v types.PrivacySetting) (on, ok bool) {
	switch v {
	case types.PrivacySettingAll:
		return true, true
	case types.PrivacySettingNone:
		return false, true
	}
	return false, false
}

func privacyBlockUnknown(v types.PrivacySetting) (on, ok bool) {
	switch v {
	case privacyBlockOn:
		return true, true
	case privacyBlockOff:
		return false, true
	}
	return false, false
}

// privacyFrom decodes the server's settings: ReadReceipts all→true,
// none→false; BlockUnknown messages contacts→true, all→false. known is
// false unless both categories have a recognised value.
func privacyFrom(p types.PrivacySettings) (st privacyState, known bool) {
	rr, ok1 := privacyReadReceipts(p.ReadReceipts)
	bu, ok2 := privacyBlockUnknown(p.Messages)
	return privacyState{ReadReceipts: rr, BlockUnknown: bu}, ok1 && ok2
}

// privacyMerge overlays the categories p carries a recognised value for
// on base (a server that does not offer one keeps the stored value).
func privacyMerge(p types.PrivacySettings, base privacyState) privacyState {
	if v, ok := privacyReadReceipts(p.ReadReceipts); ok {
		base.ReadReceipts = v
	}
	if v, ok := privacyBlockUnknown(p.Messages); ok {
		base.BlockUnknown = v
	}
	return base
}

// privacyValue encodes one switch for its category.
func privacyValue(cat types.PrivacySettingType, on bool) types.PrivacySetting {
	switch {
	case cat == privacyCatReadReceipts && on:
		return types.PrivacySettingAll
	case cat == privacyCatReadReceipts:
		return types.PrivacySettingNone
	case on:
		return privacyBlockOn
	}
	return privacyBlockOff
}

// privacyAuthChecker is whatsmeow's IsLoggedIn (the waAdapter has it
// through the embedded *whatsmeow.Client): true only once the connected
// socket authenticated, so no privacy IQ is sent before that.
type privacyAuthChecker interface{ IsLoggedIn() bool }

// privacyClientOf returns the current client's privacy API: ErrNotReady
// (it matches model.ErrOffline) when not paired, not connected or not yet
// logged in on the connection, model.ErrUnsupported when the client has
// none.
func (b *Backend) privacyClientOf() (privacyClient, error) {
	c := b.client()
	if c == nil || c.DeviceStore() == nil || c.DeviceStore().ID == nil || !c.IsConnected() {
		return nil, fmt.Errorf("%w: privacy settings need a logged-in, connected account", ErrNotReady)
	}
	if a, ok := c.(privacyAuthChecker); ok && !a.IsLoggedIn() {
		return nil, fmt.Errorf("%w: privacy settings need a logged-in account (login in progress)", ErrNotReady)
	}
	pc, ok := c.(privacyClient)
	if !ok {
		return nil, fmt.Errorf("backend: privacy settings: %w", model.ErrUnsupported)
	}
	return pc, nil
}

// fetchPrivacy asks the server (ignoreCache=true, ≤ 5 s) and overlays the
// recognised categories on base (privacyMerge). ErrNotReady when not
// logged in or offline; model.ErrUnsupported when the client lacks
// privacyClient.
func (b *Backend) fetchPrivacy(ctx context.Context, base privacyState) (privacyState, error) {
	st, _, err := b.fetchPrivacyKnown(ctx, base)
	return st, err
}

// fetchPrivacyKnown is fetchPrivacy that also reports whether the server
// gave a recognised read-receipts value (rrKnown): only then is
// st.ReadReceipts the server's and not base's.
func (b *Backend) fetchPrivacyKnown(ctx context.Context, base privacyState) (st privacyState, rrKnown bool, err error) {
	pc, err := b.privacyClientOf()
	if err != nil {
		return base, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, privacyFetchTimeout)
	defer cancel()
	p, err := pc.TryFetchPrivacySettings(ctx, true)
	if err != nil {
		return base, false, fmt.Errorf("backend: fetch privacy settings: %w", markOffline(err))
	}
	if p == nil {
		return base, false, fmt.Errorf("backend: fetch privacy settings: empty reply")
	}
	// Copied at once: whatsmeow returns the struct it also stores as its
	// cache, which a later privacy notification rewrites in place.
	got := *p
	_, rrKnown = privacyReadReceipts(got.ReadReceipts)
	return privacyMerge(got, base), rrKnown, nil
}

// applyPrivacy sends only the changed categories (read receipts first). On a
// failure the already-applied category is rolled back best effort and the
// error returned. Turning BlockUnknown on or off is refused
// (model.ErrUnsupported) when the server does not report the category
// for this account: setting it there has side effects WhatsApp's own apps
// do not show.
func (b *Backend) applyPrivacy(ctx context.Context, old, next privacyState) error {
	return b.applyPrivacyKnown(ctx, old, next, true)
}

// rollbackAllowed reports whether a rollback may set read receipts to on:
// not when the "before" value was only the default of an unknown setting
// (rrKnown false), which may not be the server's real value.
func rollbackAllowed(cat types.PrivacySettingType, to, rrKnown bool) bool {
	return cat != privacyCatReadReceipts || rrKnown || !to
}

// applyPrivacyKnown is applyPrivacy where rrKnown tells whether
// old.ReadReceipts is a stored value; when it is not, a failed change
// never rolls read receipts back to on (they stay as applied).
func (b *Backend) applyPrivacyKnown(ctx context.Context, old, next privacyState, rrKnown bool) error {
	if old == next {
		return nil
	}
	pc, err := b.privacyClientOf()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, privacyApplyTimeout)
	defer cancel()
	if next.BlockUnknown != old.BlockUnknown {
		// A fresh fetch (not whatsmeow's long-lived cache, whose struct
		// its notification handler rewrites in place), copied at once.
		curp, err := pc.TryFetchPrivacySettings(ctx, true)
		if err != nil {
			return fmt.Errorf("backend: fetch privacy settings: %w", markOffline(err))
		}
		if curp == nil {
			return fmt.Errorf("backend: blocking unknown accounts is not available for this account: %w", model.ErrUnsupported)
		}
		if cur := *curp; cur.Messages == types.PrivacySettingUndefined {
			return fmt.Errorf("backend: blocking unknown accounts is not available for this account: %w", model.ErrUnsupported)
		}
	}
	type change struct {
		cat      types.PrivacySettingType
		from, to bool
	}
	var todo []change
	if next.ReadReceipts != old.ReadReceipts {
		todo = append(todo, change{privacyCatReadReceipts, old.ReadReceipts, next.ReadReceipts})
	}
	if next.BlockUnknown != old.BlockUnknown {
		todo = append(todo, change{privacyCatBlockUnknown, old.BlockUnknown, next.BlockUnknown})
	}
	for i, c := range todo {
		if _, err := pc.SetPrivacySetting(ctx, c.cat, privacyValue(c.cat, c.to)); err != nil {
			for _, done := range todo[:i] {
				if rollbackAllowed(done.cat, done.from, rrKnown) {
					b.privacyRollback(pc, done.cat, done.from)
				}
			}
			return fmt.Errorf("backend: set privacy %s: %w", c.cat, markOffline(err))
		}
	}
	return nil
}

// privacyRollback restores one category best effort (its own timeout: the
// caller's context may be what failed).
func (b *Backend) privacyRollback(pc privacyClient, cat types.PrivacySettingType, on bool) {
	ctx, cancel := context.WithTimeout(b.ctx, privacyApplyTimeout)
	defer cancel()
	if _, err := pc.SetPrivacySetting(ctx, cat, privacyValue(cat, on)); err != nil {
		b.log.Warnf("roll back privacy %s: %v", cat, err)
	}
}

// privacyUndo rolls a whole applied change back (SaveSettings after a
// later step failed).
func (b *Backend) privacyUndo(applied, before privacyState) {
	b.privacyUndoKnown(applied, before, true)
}

// privacyUndoKnown is privacyUndo that never rolls read receipts back to
// on when before.ReadReceipts was not a stored value (rrKnown false).
func (b *Backend) privacyUndoKnown(applied, before privacyState, rrKnown bool) {
	if applied == before {
		return
	}
	pc, err := b.privacyClientOf()
	if err != nil {
		b.log.Warnf("roll back privacy: %v", err)
		return
	}
	if applied.ReadReceipts != before.ReadReceipts && rollbackAllowed(privacyCatReadReceipts, before.ReadReceipts, rrKnown) {
		b.privacyRollback(pc, privacyCatReadReceipts, before.ReadReceipts)
	}
	if applied.BlockUnknown != before.BlockUnknown {
		b.privacyRollback(pc, privacyCatBlockUnknown, before.BlockUnknown)
	}
}

package backend

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
)

// stubBlocker is a model.Blocker for ContactDetails.
type stubBlocker struct {
	blocked map[string]bool
	err     error
}

func (s stubBlocker) SetBlocked(context.Context, string, bool) error { return nil }
func (s stubBlocker) IsBlocked(_ context.Context, j string) (bool, error) {
	return s.blocked[j], s.err
}
func (s stubBlocker) ReportChat(context.Context, string) error { return model.ErrUnsupported }

// withBlocker makes ContactDetails see bl (nil = no Blocker capability).
func withBlocker(t *testing.T, bl model.Blocker) {
	t.Helper()
	old := blockerOf
	blockerOf = func(*Backend) (model.Blocker, bool) { return bl, bl != nil }
	t.Cleanup(func() { blockerOf = old })
}

func userInfoOf(status string, verified bool) func(context.Context, []types.JID) (map[types.JID]types.UserInfo, error) {
	return func(_ context.Context, js []types.JID) (map[types.JID]types.UserInfo, error) {
		out := map[types.JID]types.UserInfo{}
		for _, j := range js {
			u := types.UserInfo{Status: status}
			if verified {
				u.VerifiedName = &types.VerifiedName{}
			}
			out[j] = u
		}
		return out, nil
	}
}

func TestContactDetails(t *testing.T) {
	withBlocker(t, stubBlocker{blocked: map[string]bool{"999@s.whatsapp.net": true}})
	b, g, _ := newGroupFake(t)
	b.contacts = fakeContacts{
		"999@s.whatsapp.net": {FullName: "Nine Nine", PushName: "nn"},
		"555@s.whatsapp.net": {FirstName: "Fi", PushName: "Five"},
		"444@s.whatsapp.net": {PushName: "Shop", BusinessName: "Shop Ltd"},
		"446@s.whatsapp.net": {BusinessName: "Biz Only"},
	}
	ctx := context.Background()
	var asked []types.JID
	g.userInfo = func(c context.Context, js []types.JID) (map[types.JID]types.UserInfo, error) {
		asked = append(asked, js...)
		return userInfoOf("Hey there 👋 नमस्ते \xff", true)(c, js)
	}
	info, err := b.ContactDetails(ctx, "111:2@lid") // LID mapped to 999
	if err != nil {
		t.Fatal(err)
	}
	if info.JID != "999@s.whatsapp.net" || info.Phone != "+999" || info.Name != "Nine Nine" || info.PushName != "nn" ||
		info.About != "Hey there 👋 नमस्ते �" || !info.IsBusiness || !info.Blocked || !info.AboutAt.IsZero() {
		t.Fatalf("mapped LID %+v", info)
	}
	if len(asked) != 1 || asked[0].String() != "999@s.whatsapp.net" {
		t.Fatalf("asked %v", asked)
	}
	g.userInfo = userInfoOf("", false)
	info, err = b.ContactDetails(ctx, "555@s.whatsapp.net")
	if err != nil || info.Name != "Fi" || info.PushName != "Five" || info.IsBusiness || info.Blocked || info.About != "" {
		t.Fatalf("first name %+v %v", info, err)
	}
	if info, _ := b.ContactDetails(ctx, "444@s.whatsapp.net"); !info.IsBusiness || info.Name != "" || info.PushName != "Shop" {
		t.Fatalf("store business %+v", info)
	}
	// Known only by its business name: shown as its push name.
	if info, _ := b.ContactDetails(ctx, "446@s.whatsapp.net"); !info.IsBusiness || info.Name != "" || info.PushName != "Biz Only" {
		t.Fatalf("business-only %+v", info)
	}
	// An unmapped LID; the server answers under another form of the JID.
	g.userInfo = func(context.Context, []types.JID) (map[types.JID]types.UserInfo, error) {
		return map[types.JID]types.UserInfo{jid("222:1@lid"): {Status: "lid about"}}, nil
	}
	info, err = b.ContactDetails(ctx, "222@lid")
	if err != nil || info.JID != "222@lid" || info.Phone != "" || info.About != "lid about" {
		t.Fatalf("unmapped LID %+v %v", info, err)
	}
	// Ambiguous or empty answers yield no About.
	g.userInfo = func(context.Context, []types.JID) (map[types.JID]types.UserInfo, error) {
		return map[types.JID]types.UserInfo{jid("1@s.whatsapp.net"): {Status: "a"}, jid("2@s.whatsapp.net"): {Status: "b"}}, nil
	}
	if info, _ := b.ContactDetails(ctx, "333@s.whatsapp.net"); info.About != "" {
		t.Fatalf("ambiguous answer %+v", info)
	}
	// The direct chat's disappearing timer.
	b.recordTimer("555@s.whatsapp.net", 7*24*3600, 1)
	if info, _ := b.ContactDetails(ctx, "555@s.whatsapp.net"); info.DisappearingTimer != 7*24*time.Hour {
		t.Fatalf("timer %+v", info)
	}
}

func TestContactDetailsBlocker(t *testing.T) {
	b, _, _ := newGroupFake(t)
	ctx := context.Background()
	withBlocker(t, stubBlocker{blocked: map[string]bool{dm: true}, err: errors.New("db locked")})
	if info, err := b.ContactDetails(ctx, dm); err != nil || info.Blocked {
		t.Fatalf("failing blocker %+v %v", info, err)
	}
	withBlocker(t, nil)
	if info, err := b.ContactDetails(ctx, dm); err != nil || info.Blocked {
		t.Fatalf("no blocker %+v %v", info, err)
	}
	// The default lookup asks the backend itself.
	blockerOf = func(b *Backend) (model.Blocker, bool) { bl, ok := any(b).(model.Blocker); return bl, ok }
	if _, err := b.ContactDetails(ctx, dm); err != nil {
		t.Fatal(err)
	}
}

func TestContactDetailsAboutCache(t *testing.T) {
	withBlocker(t, nil)
	b, g, clk := newGroupFake(t)
	ctx := context.Background()
	g.userInfo = userInfoOf("busy", false)
	for range 3 {
		if info, err := b.ContactDetails(ctx, dm); err != nil || info.About != "busy" {
			t.Fatalf("%+v %v", info, err)
		}
	}
	if n := g.count("GetUserInfo"); n != 1 {
		t.Fatalf("fetches within TTL: %d", n)
	}
	clk.add(aboutTTL)
	g.userInfo = userInfoOf("free", false)
	if info, _ := b.ContactDetails(ctx, dm); info.About != "free" || g.count("GetUserInfo") != 2 {
		t.Fatalf("after TTL %+v (%d)", info, g.count("GetUserInfo"))
	}
	clk.add(-time.Hour) // clock went back: refetch
	if b.ContactDetails(ctx, dm); g.count("GetUserInfo") != 3 {
		t.Fatal("clock back served the cache")
	}
	// Failures are not cached and not errors.
	const other = "666@s.whatsapp.net"
	g.userInfo = func(context.Context, []types.JID) (map[types.JID]types.UserInfo, error) {
		return nil, errors.New("rate-overlimit")
	}
	for range 2 {
		if info, err := b.ContactDetails(ctx, other); err != nil || info.About != "" {
			t.Fatalf("failure %+v %v", info, err)
		}
	}
	if n := g.count("GetUserInfo"); n != 5 {
		t.Fatalf("failed fetches %d", n)
	}
	// Offline: no fetch at all.
	g.setConnected(false)
	if info, err := b.ContactDetails(ctx, "667@s.whatsapp.net"); err != nil || info.About != "" || g.count("GetUserInfo") != 5 {
		t.Fatalf("offline %+v %v", info, err)
	}
	// A client without waGroupClient: no About, no error.
	g.setConnected(true)
	setClient(b, g.fakeWA)
	if info, err := b.ContactDetails(ctx, "668@s.whatsapp.net"); err != nil || info.About != "" {
		t.Fatalf("plain client %+v %v", info, err)
	}
	// Unpaired: local data only.
	u, _ := newTestBackend(t)
	if info, err := u.ContactDetails(ctx, "999@s.whatsapp.net"); err != nil || info.Name != "Nine Nine" {
		t.Fatalf("unpaired %+v %v", info, err)
	}
}

func TestContactDetailsInvalid(t *testing.T) {
	b, g, _ := newGroupFake(t)
	ctx := context.Background()
	for _, bad := range []string{"", "garbage", "x@@", group, "1@newsletter", "status@broadcast", "@s.whatsapp.net",
		strings.Repeat("1", 10*1024) + "@s.whatsapp.net", "1@bot"} {
		if _, err := b.ContactDetails(ctx, bad); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("ContactDetails(%.30q) = %v", bad, err)
		}
	}
	if g.count("GetUserInfo") != 0 {
		t.Fatal("network used for invalid JIDs")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.ContactDetails(cancelled, dm); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	// Cancelled while fetching About.
	mid, stop := context.WithCancel(ctx)
	g.userInfo = func(c context.Context, _ []types.JID) (map[types.JID]types.UserInfo, error) {
		stop()
		return nil, c.Err()
	}
	if _, err := b.ContactDetails(mid, dm); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled mid-flight: %v", err)
	}
	_ = b.Close()
	if _, err := b.ContactDetails(ctx, dm); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestSessionCachesBeforeSession(t *testing.T) {
	b := &Backend{}
	b.admins().setFromInfo(group, model.GroupInfo{}, t0)
	if _, ok := b.admins().stale(group); ok {
		t.Fatal("admin cache kept without a session")
	}
	b.abouts().put(dm, aboutEntry{about: "x", at: t0})
	if _, ok := b.abouts().get(dm, t0); ok {
		t.Fatal("about cache kept without a session")
	}
	if b.recordTimer(dm, 3600, 1) || b.storedTimer(dm) != 0 || b.chatExpiration(dm) != 0 || adminsOf(nil) == nil {
		t.Fatal("timers kept without a store")
	}
}

package backend

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types"
)

func groupInfo(j, name string, parent types.JID, isParent, defSub bool) *types.GroupInfo {
	return &types.GroupInfo{JID: jid(j), GroupName: types.GroupName{Name: name},
		GroupLinkedParent: types.GroupLinkedParent{LinkedParentJID: parent},
		GroupParent:       types.GroupParent{IsParent: isParent},
		GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: defSub}}
}

func TestSyncGroupsAndGroupsList(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	fk.joinedGroups = func(context.Context) ([]*types.GroupInfo, error) {
		g1 := groupInfo("b-1@g.us", "beta", jid("p-1@g.us"), false, false)
		g1.GroupTopic = types.GroupTopic{Topic: "topic"}
		g1.OwnerJID = jid("111@lid")
		g1.Participants = []types.GroupParticipant{{JID: jid("999@s.whatsapp.net")}}
		return []*types.GroupInfo{
			g1,
			groupInfo("a-1@g.us", "Alpha", types.EmptyJID, false, false),
			groupInfo("c-1@g.us", "", jid("p-1@g.us"), false, true), // parent asked once
			groupInfo("d-1@g.us", "Delta", jid("q-1@g.us"), false, false),
		}, nil
	}
	fk.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
		if j.String() == "p-1@g.us" {
			return groupInfo("p-1@g.us", "Parent", types.EmptyJID, true, false), nil
		}
		return nil, errors.New("forbidden")
	}
	if err := b.RefreshGroups(ctx); err != nil {
		t.Fatal(err)
	}
	if n := fk.count("GetGroupInfo"); n != 2 {
		t.Fatalf("parent lookups %d", n)
	}
	if c := mustChat(t, b, "p-1@g.us"); c.Name != "Parent" || !c.IsParent || c.Kind != model.ChatCommunity {
		t.Fatalf("parent %+v", c)
	}
	if c := mustChat(t, b, "q-1@g.us"); !c.IsParent || c.Name != "" {
		t.Fatalf("unknown parent %+v", c)
	}
	if c := mustChat(t, b, "b-1@g.us"); c.ParentJID != "p-1@g.us" || c.Name != "beta" {
		t.Fatalf("linked %+v", c)
	}
	if len(ofType(drain(b), model.EventChatListRefresh)) != 1 {
		t.Fatal("sync did not refresh the list")
	}
	list, err := b.Groups(ctx)
	if err != nil || len(list) != 4 {
		t.Fatalf("Groups %+v %v", list, err)
	}
	if list[0].Name != "" || list[1].Name != "Alpha" || list[2].Name != "beta" || list[2].ParentJID != "p-1@g.us" ||
		list[2].OwnerJID != "999@s.whatsapp.net" || list[2].ParticipantCount != 1 || list[2].Topic != "topic" || !list[0].IsDefaultSub {
		t.Fatalf("sorted summaries %+v", list)
	}
	fk.joinedGroups = func(context.Context) ([]*types.GroupInfo, error) { return nil, errors.New("rate limited") }
	if err := b.RefreshGroups(ctx); err == nil {
		t.Fatal("sync error swallowed")
	}
	if _, err := b.Groups(ctx); err == nil {
		t.Fatal("Groups error swallowed")
	}
}

func TestGroupInfoLive(t *testing.T) {
	b, fk := newPairedFake(t)
	created := t0.Add(-time.Hour)
	fk.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
		if j.User == "gone" {
			return nil, errors.New("not a member")
		}
		gi := groupInfo(j.String(), "Team", types.EmptyJID, false, false)
		gi.OwnerJID = jid("111@lid")
		gi.GroupCreated = created
		gi.IsLocked, gi.IsAnnounce = true, true
		gi.Participants = []types.GroupParticipant{{JID: jid("999@s.whatsapp.net"), IsAdmin: true}, {JID: jid("555@s.whatsapp.net")}}
		if j.User == "counted" {
			gi.ParticipantCount = 40
		}
		return gi, nil
	}
	g, err := b.GroupInfo(context.Background(), group)
	if err != nil {
		t.Fatal(err)
	}
	if g.Name != "Team" || !g.Locked || !g.Announce || g.Owner.JID != "999@s.whatsapp.net" || g.Owner.FullName != "Nine Nine" ||
		!g.CreatedAt.Equal(created) || g.ParticipantCount != 2 || len(g.Participants) != 2 || !g.Participants[0].IsAdmin {
		t.Fatalf("group %+v", g)
	}
	// The same fetch warms M3's roster (first @mention resolves @lid).
	if r, ok := b.cachedRoster(group); !ok || r.FetchedAt.IsZero() {
		t.Fatalf("roster not warmed by GroupInfo: %+v %v", r, ok)
	}
	if g, err := b.GroupInfo(context.Background(), "counted@g.us"); err != nil || g.ParticipantCount != 40 {
		t.Fatalf("server count %+v %v", g, err)
	}
	if _, err := b.GroupInfo(context.Background(), "gone@g.us"); err == nil {
		t.Fatal("GroupInfo error swallowed")
	}
}

func TestRepairGroupNames(t *testing.T) {
	b, fk := newPairedFake(t)
	kg, kc, kd := model.ChatGroup, model.ChatCommunity, model.ChatDirect
	named := "Has name"
	for _, p := range []store.ChatPatch{
		{JID: "x-1@g.us", Kind: &kg},
		{JID: "y-1@g.us", Kind: &kc},
		{JID: "z-1@g.us", Kind: &kg},
		{JID: "n-1@g.us", Kind: &kg, Name: &named},
		{JID: "123@s.whatsapp.net", Kind: &kd},
		{JID: "777@lid", Kind: &kg}, // a "group" that is not on g.us
	} {
		if err := b.st().UpsertChat(p); err != nil {
			t.Fatal(err)
		}
	}
	fk.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
		switch j.User {
		case "x-1":
			return groupInfo(j.String(), "Fixed X", types.EmptyJID, false, false), nil
		case "y-1":
			return groupInfo(j.String(), "Fixed Y", types.EmptyJID, true, false), nil
		}
		return groupInfo(j.String(), "", types.EmptyJID, false, false), nil
	}
	b.repairGroupNames()
	if c := mustChat(t, b, "x-1@g.us"); c.Name != "Fixed X" {
		t.Fatalf("x %+v", c)
	}
	if c := mustChat(t, b, "y-1@g.us"); c.Name != "Fixed Y" || !c.IsParent {
		t.Fatalf("y %+v", c)
	}
	if n := fk.count("GetGroupInfo"); n != 3 {
		t.Fatalf("lookups %d (named, direct and non-g.us chats must be skipped)", n)
	}
	if len(ofType(drain(b), model.EventChatListRefresh)) != 1 {
		t.Fatal("repair did not refresh the list")
	}
	// Already running: a second call returns at once.
	b.groupRepairing.Store(true)
	b.repairGroupNames()
	b.groupRepairing.Store(false)
	if n := fk.count("GetGroupInfo"); n != 3 {
		t.Fatal("concurrent repair ran")
	}
	breakStore(t, b)
	b.repairGroupNames() // store error: nothing to repair
	b.storeGroup("w-1@g.us", "W", types.EmptyJID, false, false)
	b.chatMu.Lock()
	known := b.kindKnown["w-1@g.us"]
	b.chatMu.Unlock()
	if known {
		t.Fatal("failed store still marked the kind known")
	}
}

func TestCommunitiesLive(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	// Empty store: one sync from WhatsApp fills it.
	fk.joinedGroups = func(context.Context) ([]*types.GroupInfo, error) {
		return []*types.GroupInfo{
			groupInfo("p-1@g.us", "Club", types.EmptyJID, true, false),
			groupInfo("s-1@g.us", "Sub", jid("p-1@g.us"), false, false),
		}, nil
	}
	list, err := b.Communities(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "Club" || list[0].GroupCount != 1 {
		t.Fatalf("communities %+v %v", list, err)
	}
	if _, err := b.Communities(ctx); err != nil || fk.count("GetJoinedGroups") != 1 {
		t.Fatalf("stored list not used: %v %d", err, fk.count("GetJoinedGroups"))
	}
	// Sync errors surface while the store is still empty.
	fe := newFakeWA().pair()
	be, _ := newFakeBackend(t, fe)
	fe.joinedGroups = func(context.Context) ([]*types.GroupInfo, error) { return nil, errors.New("offline") }
	if _, err := be.Communities(ctx); err == nil {
		t.Fatal("sync error swallowed")
	}
	// The re-read after the sync fails.
	fe.joinedGroups = func(context.Context) ([]*types.GroupInfo, error) {
		breakStore(t, be)
		return nil, nil
	}
	if _, err := be.Communities(ctx); err == nil {
		t.Fatal("re-read error swallowed")
	}
	if _, err := be.Communities(ctx); err == nil {
		t.Fatal("store error swallowed")
	}
}

func TestCommunityDetailsLive(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	b.storeGroup("p-1@g.us", "Stored", types.EmptyJID, true, false)
	b.storeGroup("s-1@g.us", "Stored sub", jid("p-1@g.us"), false, false)
	created := t0.Add(-48 * time.Hour)
	// ann answers the announcement group's info query.
	var ann func() (*types.GroupInfo, error)
	parentInfo := func(j types.JID, name string) *types.GroupInfo {
		gi := groupInfo(j.String(), name, types.EmptyJID, true, false)
		gi.GroupTopic = types.GroupTopic{Topic: "about"}
		gi.GroupCreated = created
		gi.ParticipantCount = 1 // the parent lists only us: never the community's size
		gi.Participants = []types.GroupParticipant{{JID: jid("1@s.whatsapp.net")}}
		return gi
	}
	// Each scenario starts after the cached member count expired.
	now := t0
	b.now = func() time.Time { return now }
	expire := func() { now = now.Add(communityMembersTTL + time.Second) }
	parentName := "Live"
	fk.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
		if j.User == "a-1" {
			return ann()
		}
		return parentInfo(j, parentName), nil
	}
	fk.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
		return []*types.GroupLinkTarget{
			{JID: jid("a-1@g.us"), GroupName: types.GroupName{Name: "Live"}, GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true}},
			nil,
			{JID: jid("b-1@g.us"), GroupName: types.GroupName{Name: "General"}},
		}, nil
	}
	var linked atomic.Int32
	fk.linkedParticipants = func(context.Context, types.JID) ([]types.JID, error) {
		linked.Add(1)
		return []types.JID{jid("1@s.whatsapp.net"), jid("2@s.whatsapp.net")}, nil
	}
	// The member count is the announcement group's size.
	ann = func() (*types.GroupInfo, error) {
		gi := groupInfo("a-1@g.us", "Live", jid("p-1@g.us"), false, true)
		gi.ParticipantCount = 1234
		return gi, nil
	}
	d, err := b.CommunityDetails(ctx, "p-1@g.us")
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "Live" || d.Topic != "about" || !d.CreatedAt.Equal(created) || d.MemberCount != 1234 ||
		d.Announcement == nil || d.Announcement.Name != "Announcements" || len(d.Groups) != 1 || d.Groups[0].Name != "General" {
		t.Fatalf("details %+v", d)
	}
	// Without a size, its participant list counts; an unnamed parent info
	// keeps the stored name.
	parentName = ""
	expire()
	ann = func() (*types.GroupInfo, error) {
		gi := groupInfo("a-1@g.us", "", jid("p-1@g.us"), false, true)
		gi.Participants = make([]types.GroupParticipant, 7)
		return gi, nil
	}
	if d, err := b.CommunityDetails(ctx, "p-1@g.us"); err != nil || d.MemberCount != 7 || d.Name != "Stored" {
		t.Fatalf("participants: %+v %v", d, err)
	}
	// Hidden participants (incognito) without a size: unknown, never the
	// few listed.
	expire()
	ann = func() (*types.GroupInfo, error) {
		gi := groupInfo("a-1@g.us", "", jid("p-1@g.us"), false, true)
		gi.IsIncognito = true
		gi.Participants = make([]types.GroupParticipant, 2)
		return gi, nil
	}
	if d, err := b.CommunityDetails(ctx, "p-1@g.us"); err != nil || d.MemberCount != 0 {
		t.Fatalf("incognito: %+v %v", d, err)
	}
	expire()
	ann = func() (*types.GroupInfo, error) {
		gi := groupInfo("a-1@g.us", "", jid("p-1@g.us"), false, true)
		gi.IsIncognito, gi.ParticipantCount = true, 50
		return gi, nil
	}
	if d, err := b.CommunityDetails(ctx, "p-1@g.us"); err != nil || d.MemberCount != 50 {
		t.Fatalf("incognito with size: %+v %v", d, err)
	}
	// The announcement group's info fails (or is empty): the last count
	// stays.
	expire()
	ann = func() (*types.GroupInfo, error) { return nil, errors.New("x") }
	if d, err := b.CommunityDetails(ctx, "p-1@g.us"); err != nil || d.MemberCount != 50 || len(d.Groups) != 1 {
		t.Fatalf("announcement info failed: %+v %v", d, err)
	}
	expire()
	ann = func() (*types.GroupInfo, error) { return nil, nil }
	if d, err := b.CommunityDetails(ctx, "p-1@g.us"); err != nil || d.MemberCount != 50 {
		t.Fatalf("no announcement info: %+v %v", d, err)
	}
	// No announcement group: unknown, and only the parent is queried.
	fk.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
		return []*types.GroupLinkTarget{{JID: jid("b-1@g.us"), GroupName: types.GroupName{Name: "General"}}}, nil
	}
	expire()
	before := fk.count("GetGroupInfo")
	if d, err := b.CommunityDetails(ctx, "p-1@g.us"); err != nil || d.MemberCount != 0 || fk.count("GetGroupInfo") != before+1 {
		t.Fatalf("no announcement: %+v %v (%d info queries)", d, err, fk.count("GetGroupInfo")-before)
	}
	// The parent's info failing changes nothing else.
	fk.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, errors.New("x") }
	if d, err := b.CommunityDetails(ctx, "p-1@g.us"); err != nil || d.MemberCount != 0 || len(d.Groups) != 1 {
		t.Fatalf("details %+v %v", d, err)
	}
	// The linked-groups participants query (partial for members) is never
	// used for the count.
	if linked.Load() != 0 {
		t.Fatalf("linked participants queried %d times", linked.Load())
	}
	// Sub-groups unavailable: the stored links are used.
	fk.subGroups = nil
	if d, err := b.CommunityDetails(ctx, "p-1@g.us"); err != nil || len(d.Groups) != 1 || d.Groups[0].Name != "Stored sub" {
		t.Fatalf("fallback %+v %v", d, err)
	}
	if _, err := b.CommunityDetails(ctx, dm); err == nil {
		t.Fatal("user JID accepted as a community")
	}
	breakStore(t, b)
	if _, err := b.CommunityDetails(ctx, "p-1@g.us"); err == nil {
		t.Fatal("store error swallowed")
	}
}

func TestListChannelsFetchesNames(t *testing.T) {
	b, fk := newPairedFake(t)
	kn := model.ChatNewsletter
	named := "Known"
	for _, p := range []store.ChatPatch{
		{JID: "1@newsletter", Kind: &kn},
		{JID: "2@newsletter", Kind: &kn},
		{JID: "3@newsletter", Kind: &kn, Name: &named},
	} {
		if err := b.st().UpsertChat(p); err != nil {
			t.Fatal(err)
		}
	}
	fk.newsletter = func(_ context.Context, j types.JID) (*types.NewsletterMetadata, error) {
		if j.User == "2" {
			return nil, errors.New("gone")
		}
		m := &types.NewsletterMetadata{}
		m.ThreadMeta.Name.Text = "Fetched"
		return m, nil
	}
	list, err := b.ListChannels(context.Background())
	if err != nil || len(list) != 3 {
		t.Fatalf("channels %+v %v", list, err)
	}
	names := map[string]string{}
	for _, c := range list {
		names[c.ID] = c.Name
	}
	// An unknown name is "Channel", never the JID's number.
	if names["1@newsletter"] != "Fetched" || names["2@newsletter"] != "Channel" || names["3@newsletter"] != "Known" {
		t.Fatalf("names %v", names)
	}
	if c := mustChat(t, b, "1@newsletter"); c.Name != "Fetched" {
		t.Fatal("fetched name not stored")
	}
	if fk.count("GetNewsletterInfo") != 2 {
		t.Fatalf("lookups %d", fk.count("GetNewsletterInfo"))
	}
	breakStore(t, b)
	if _, err := b.ListChannels(context.Background()); err == nil {
		t.Fatal("store error swallowed")
	}
	if _, err := b.ListChats(context.Background()); err == nil {
		t.Fatal("ListChats store error swallowed")
	}
}

func TestMarkReadSendsReceiptsPerSender(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	b.handleEvent(msgEvent(group, "999@s.whatsapp.net", "a1", false, t0, text("a")))
	b.handleEvent(msgEvent(group, "555@s.whatsapp.net", "b1", false, t0, text("b")))
	b.handleEvent(msgEvent(group, "999@s.whatsapp.net", "a2", false, t0, text("a")))
	b.handleEvent(msgEvent(group, "777@s.whatsapp.net", "own", true, t0, text("me")))
	type call struct {
		ids    []string
		sender string
	}
	var calls []call
	fk.markRead = func(_ context.Context, ids []types.MessageID, chat, sender types.JID) error {
		if chat.String() != group {
			t.Errorf("chat %s", chat)
		}
		calls = append(calls, call{ids, sender.String()})
		if sender.User == "555" {
			return errors.New("receipt failed")
		}
		return nil
	}
	err := b.MarkRead(ctx, group, []string{"a1", "b1", "a2", "own", "missing"})
	if err == nil {
		t.Fatal("receipt error swallowed")
	}
	if len(calls) != 2 || calls[0].sender != "999@s.whatsapp.net" || len(calls[0].ids) != 2 || calls[1].sender != "555@s.whatsapp.net" {
		t.Fatalf("receipts %+v", calls)
	}
	if c := mustChat(t, b, group); c.Unread != 0 {
		t.Fatal("unread not cleared")
	}
	// No IDs: only the local clear.
	if err := b.MarkRead(ctx, group, nil); err != nil || len(calls) != 2 {
		t.Fatalf("empty MarkRead: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := b.MarkRead(cctx, group, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	breakStore(t, b)
	if err := b.MarkRead(ctx, group, []string{"a1"}); err == nil {
		t.Fatal("clear error swallowed")
	}
}

func TestChatTogglesAndPresenceWithFakeClient(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	var patches []appstate.PatchInfo
	fk.sendAppState = func(_ context.Context, p appstate.PatchInfo) error {
		patches = append(patches, p)
		return nil
	}
	if err := b.ToggleChatPin(ctx, "111@lid", true); err != nil {
		t.Fatal(err)
	}
	if err := b.ToggleChatMute(ctx, dm, true); err != nil {
		t.Fatal(err)
	}
	if err := b.ToggleChatArchive(ctx, dm, true); err != nil {
		t.Fatal(err)
	}
	if len(patches) != 3 || fk.count("FetchAppState") != 0 {
		t.Fatalf("patches %d, resyncs %d", len(patches), fk.count("FetchAppState"))
	}
	if c := mustChat(t, b, "999@s.whatsapp.net"); !c.Pinned {
		t.Fatal("pin not stored under the canonical chat")
	}
	for _, bad := range []func() error{
		func() error { return b.ToggleChatPin(ctx, "@@", true) },
		func() error { return b.ToggleChatMute(ctx, "@@", true) },
		func() error { return b.ToggleChatArchive(ctx, "@@", true) },
	} {
		if bad() == nil {
			t.Fatal("bad chat accepted")
		}
	}
	// A failed patch triggers one full resync of both collections.
	fk.sendAppState = func(context.Context, appstate.PatchInfo) error { return errors.New("LTHash mismatch") }
	var names []appstate.WAPatchName
	fk.fetchAppState = func(_ context.Context, n appstate.WAPatchName) error {
		names = append(names, n)
		if n == appstate.WAPatchRegularHigh {
			return errors.New("still broken")
		}
		return nil
	}
	if err := b.ToggleChatPin(ctx, dm, false); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	if len(names) != 2 {
		t.Fatalf("resync %v", names)
	}
	if len(ofType(drain(b), model.EventChatListRefresh)) != 1 {
		t.Fatal("resync did not refresh")
	}
	// A resync already running is not started twice.
	b.appStateSync.Store(true)
	b.resyncAppState()
	b.appStateSync.Store(false)
	if len(names) != 2 {
		t.Fatal("second resync ran")
	}
	var presence []types.ChatPresence
	fk.chatPresence = func(_ context.Context, _ types.JID, s types.ChatPresence, _ types.ChatPresenceMedia) error {
		presence = append(presence, s)
		return nil
	}
	if err := b.SendChatPresence(ctx, dm, types.ChatPresenceComposing, ""); err != nil || len(presence) != 1 {
		t.Fatalf("presence %v %v", presence, err)
	}
}

func TestContactsListing(t *testing.T) {
	b, _ := newPairedFake(t)
	b.contacts = fakeContacts{
		"999@s.whatsapp.net": {FullName: "Zed", BusinessName: "Shop"},
		"111@lid":            {PushName: "LID only"},
		"555@s.whatsapp.net": {FirstName: "amy"},
	}
	list, err := b.Contacts(context.Background())
	if err != nil || len(list) != 2 || list[0].FirstName != "amy" || list[1].FullName != "Zed" || !list[1].IsBusiness || list[1].Phone == "" {
		t.Fatalf("contacts %+v %v", list, err)
	}
	b.contacts = errContacts{}
	if _, err := b.Contacts(context.Background()); err == nil {
		t.Fatal("contact store error swallowed")
	}
}

type errContacts struct{}

func (errContacts) GetContact(context.Context, types.JID) (types.ContactInfo, error) {
	return types.ContactInfo{}, errors.New("db")
}

func (errContacts) GetAllContacts(context.Context) (map[types.JID]types.ContactInfo, error) {
	return nil, errors.New("db")
}

func TestResolveChatFallbacks(t *testing.T) {
	b, _ := newPairedFake(t)
	if c := b.resolveChat(model.Chat{ID: "g.us", Kind: model.ChatGroup}, nil); c.Name != "g.us" {
		t.Fatalf("server-only group name %q", c.Name)
	}
	if c := b.resolveChat(model.Chat{ID: "42-1@g.us", Kind: model.ChatGroup}, nil); c.Name != "42-1" {
		t.Fatalf("group fallback %q", c.Name)
	}
}

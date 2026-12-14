package backend

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

func histSync(convs ...*waHistorySync.Conversation) *events.HistorySync {
	return &events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_FULL.Enum(), Conversations: convs}}
}

func reaction(emoji, participant string, fromMe bool, ms int64) *waWeb.Reaction {
	k := &waCommon.MessageKey{FromMe: proto.Bool(fromMe), ID: proto.String("rx")}
	if participant != "" {
		k.Participant = proto.String(participant)
	}
	return &waWeb.Reaction{Key: k, Text: proto.String(emoji), SenderTimestampMS: proto.Int64(ms)}
}

func reactionsOf(t *testing.T, b *Backend, chat, id string) map[string]string {
	t.Helper()
	rs, err := b.st().Reactions(chat, id)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, r := range rs {
		out[r.SenderJID] = r.Emoji
	}
	return out
}

func TestHistoryReactions(t *testing.T) {
	b, _ := newPairedFake(t)
	b.handleEvent(msgEvent(group, "999@s.whatsapp.net", "pre", false, t0, text("stored before")))
	if err := b.st().AddReaction(group, "pre", "555@s.whatsapp.net", "😮"); err != nil {
		t.Fatal(err)
	}
	drain(b)

	g := webMsgFrom("g1", group, "999@s.whatsapp.net", t0.Unix()-100, text("group msg"))
	g.Message.Reactions = []*waWeb.Reaction{
		reaction("👍", "555@s.whatsapp.net", false, 1000),
		reaction("❤️", "", true, 1000),                                     // ours
		reaction("😂", "111@lid", false, 1000),                              // LID → canonical PN 999
		reaction("🔥", "555@s.whatsapp.net", false, 3000),                   // newer from 555 wins
		reaction("👎", "555@s.whatsapp.net", false, 2000),                   // older: ignored
		reaction("🎉", "", false, 1000),                                     // no participant in a group: skipped
		reaction(strings.Repeat("😀", 20), "1@s.whatsapp.net", false, 1000), // too long
		reaction("\xff", "2@s.whatsapp.net", false, 1000),                  // invalid UTF-8
	}
	// A removal (newest is empty) and a reaction to a message we never stored.
	pre := webMsgFrom("pre", group, "999@s.whatsapp.net", t0.Unix(), text("stored before"))
	pre.Message.Reactions = []*waWeb.Reaction{reaction("😮", "555@s.whatsapp.net", false, 10), reaction("", "555@s.whatsapp.net", false, 20)}
	gone := webMsgFrom("gone", group, "999@s.whatsapp.net", t0.Unix(), nil)
	gone.Message.Reactions = []*waWeb.Reaction{reaction("👍", "555@s.whatsapp.net", false, 10)}
	noKey := &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{Reactions: []*waWeb.Reaction{reaction("👍", "555@s.whatsapp.net", false, 1)}}}

	d := webMsg("d1", dm, false, t0.Unix()-50, text("direct"))
	d.Message.Reactions = []*waWeb.Reaction{reaction("👏", "", false, 5), reaction("🙏", "", true, 5)}

	b.handleEvent(histSync(
		&waHistorySync.Conversation{ID: proto.String(group), Messages: []*waHistorySync.HistorySyncMsg{g, pre, gone, noKey}},
		&waHistorySync.Conversation{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{d}},
	))
	if got := reactionsOf(t, b, group, "g1"); !reflect.DeepEqual(got, map[string]string{
		"555@s.whatsapp.net": "🔥", ownPN: "❤️", "999@s.whatsapp.net": "😂"}) {
		t.Fatalf("group reactions %v", got)
	}
	if got := reactionsOf(t, b, group, "pre"); len(got) != 0 {
		t.Fatalf("removal: %v", got)
	}
	if got := reactionsOf(t, b, dm, "d1"); !reflect.DeepEqual(got, map[string]string{dm: "👏", ownPN: "🙏"}) {
		t.Fatalf("direct reactions %v", got)
	}
	// Quiet: no reaction events.
	if evs := ofType(drain(b), model.EventReaction); len(evs) != 0 {
		t.Fatalf("history published reactions: %+v", evs)
	}
	// The enricher shows them.
	msgs := []model.Message{{ID: "g1", ChatID: group}}
	enrichReactions(b, group, msgs)
	if msgs[0].Reactions == nil || len(msgs[0].Reactions.Items) != 3 {
		t.Fatalf("enriched %+v", msgs[0].Reactions)
	}
}

func pollUpdate(voter string, fromMe bool, ms, serverMS int64, options ...string) *waWeb.PollUpdate {
	k := &waCommon.MessageKey{FromMe: proto.Bool(fromMe), ID: proto.String("v")}
	if voter != "" {
		k.Participant = proto.String(voter)
	}
	u := &waWeb.PollUpdate{PollUpdateMessageKey: k, Vote: &waE2E.PollVoteMessage{SelectedOptions: hashPollOptions(options)}}
	if ms != 0 {
		u.SenderTimestampMS = proto.Int64(ms)
	}
	if serverMS != 0 {
		u.ServerTimestampMS = proto.Int64(serverMS)
	}
	return u
}

func pollMsg(q string, opts ...string) *waE2E.Message {
	p := &waE2E.PollCreationMessage{Name: proto.String(q)}
	for _, o := range opts {
		p.Options = append(p.Options, &waE2E.PollCreationMessage_Option{OptionName: proto.String(o)})
	}
	return &waE2E.Message{PollCreationMessageV3: p}
}

func votesOf(t *testing.T, b *Backend, chat, id string) map[string][]string {
	t.Helper()
	vs, err := b.st().PollVotes(chat, id)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, v := range vs {
		out[v.SenderJID] = v.Options
	}
	return out
}

func TestHistoryPollVotes(t *testing.T) {
	b, _ := newPairedFake(t)
	// A live vote newer than the history snapshot is kept.
	b.handleEvent(msgEvent(group, "999@s.whatsapp.net", "p0", false, t0, pollMsg("Old?", "Y", "N")))
	if err := b.st().UpsertPollVote(group, "p0", "555@s.whatsapp.net", []string{"Y"}, time.UnixMilli(9000)); err != nil {
		t.Fatal(err)
	}
	p := webMsgFrom("p1", group, "999@s.whatsapp.net", t0.Unix()-100, pollMsg("Lunch?", "Pizza", "Sushi", "Tacos"))
	empty := pollUpdate("4@s.whatsapp.net", false, 100, 0)
	empty.Vote.SelectedOptions = nil
	p.Message.PollUpdates = []*waWeb.PollUpdate{
		pollUpdate("555@s.whatsapp.net", false, 1000, 0, "Pizza"),
		pollUpdate("555@s.whatsapp.net", false, 3000, 0, "Sushi", "Tacos"), // newest wins
		pollUpdate("555@s.whatsapp.net", false, 2000, 0, "Pizza"),
		pollUpdate("", true, 0, 1500, "Tacos"),                                                                                         // ours, server time only
		pollUpdate("111@lid", false, 1000, 0, "Nope"),                                                                                  // unknown hash only: ignored
		pollUpdate("2@s.whatsapp.net", false, 0, 0, "Pizza"),                                                                           // no time: ignored
		pollUpdate("", false, 1000, 0, "Pizza"),                                                                                        // no voter: ignored
		{PollUpdateMessageKey: &waCommon.MessageKey{Participant: proto.String("3@s.whatsapp.net")}, SenderTimestampMS: proto.Int64(5)}, // no vote
		empty, // withdrawn
		pollUpdate("5@s.whatsapp.net", false, 100, 0, "Pizza", "Nope"), // known options kept
	}
	p0 := webMsgFrom("p0", group, "999@s.whatsapp.net", t0.Unix(), pollMsg("Old?", "Y", "N"))
	p0.Message.PollUpdates = []*waWeb.PollUpdate{pollUpdate("555@s.whatsapp.net", false, 100, 0, "N")}
	missing := webMsgFrom("nopoll", group, "999@s.whatsapp.net", t0.Unix(), nil)
	missing.Message.PollUpdates = []*waWeb.PollUpdate{pollUpdate("555@s.whatsapp.net", false, 100, 0, "Pizza")}

	b.handleEvent(histSync(&waHistorySync.Conversation{ID: proto.String(group),
		Messages: []*waHistorySync.HistorySyncMsg{p, p0, missing}}))
	got := votesOf(t, b, group, "p1")
	want := map[string][]string{
		"555@s.whatsapp.net": {"Sushi", "Tacos"},
		ownPN:                {"Tacos"},
		"4@s.whatsapp.net":   {},
		"5@s.whatsapp.net":   {"Pizza"},
	}
	if len(got) != len(want) {
		t.Fatalf("votes %v", got)
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || len(g) != len(v) || (len(v) > 0 && !reflect.DeepEqual(g, v)) {
			t.Fatalf("vote of %s = %v (all %v)", k, g, got)
		}
	}
	if got := votesOf(t, b, group, "p0"); !reflect.DeepEqual(got["555@s.whatsapp.net"], []string{"Y"}) {
		t.Fatalf("newer live vote overwritten: %v", got)
	}
	if evs := ofType(drain(b), model.EventMessageUpdate); len(evs) != 0 {
		t.Fatalf("history published vote updates: %+v", evs)
	}
	// The poll enricher shows them, ours flagged.
	msgs := []model.Message{{ID: "p1", ChatID: group, Kind: model.KindPoll}}
	enrichPolls(b, group, msgs)
	if msgs[0].Poll == nil || len(msgs[0].Poll.Votes) != 4 {
		t.Fatalf("poll %+v", msgs[0].Poll)
	}
}

func TestHistoryAuxEdgeCases(t *testing.T) {
	b, _ := newPairedFake(t)
	lg := &recordLog{Logger: waLog.Noop}
	b.log = lg
	s := b.cur()
	// Nil and invalid conversations, a conversation without a store.
	historyAux(b, s, nil)
	historyAux(b, s, &waHistorySync.Conversation{ID: proto.String("@@")})
	historyAux(b, s, &waHistorySync.Conversation{ID: proto.String("")})
	historyAux(b, &session{}, &waHistorySync.Conversation{ID: proto.String(dm)})

	// A poll read failure is logged; nothing is stored.
	b.handleEvent(msgEvent(dm, dm, "p", false, t0, pollMsg("Q", "A")))
	orig := pollsForSeam
	t.Cleanup(func() { pollsForSeam = orig })
	pollsForSeam = func(*store.Store, string, []string) (map[string]store.Poll, error) {
		return nil, errors.New("db down")
	}
	pm := webMsg("p", dm, false, t0.Unix(), nil)
	pm.Message.PollUpdates = []*waWeb.PollUpdate{pollUpdate("", false, 10, 0, "A")}
	historyAux(b, s, &waHistorySync.Conversation{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{pm}})
	if !strings.Contains(logged(lg), "history poll votes") {
		t.Fatalf("log: %s", logged(lg))
	}
	// Store write failures (closed store) are logged.
	b.handleEvent(msgEvent(dm, dm, "m", false, t0, text("x")))
	rm := webMsg("m", dm, false, t0.Unix(), nil)
	rm.Message.Reactions = []*waWeb.Reaction{reaction("👍", "", false, 1)}
	pollsForSeam = func(*store.Store, string, []string) (map[string]store.Poll, error) {
		return map[string]store.Poll{"p": {Name: "Q", Options: []string{"A"}}}, nil
	}
	if err := b.st().Close(); err != nil {
		t.Fatal(err)
	}
	historyAux(b, s, &waHistorySync.Conversation{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{rm, pm}})
	if !strings.Contains(logged(lg), "history reaction 555@s.whatsapp.net/m") || !strings.Contains(logged(lg), "history poll vote 555@s.whatsapp.net/p") {
		t.Fatalf("log: %s", logged(lg))
	}
	pollsForSeam = orig

	// Unpaired: our own entries have no sender and are skipped.
	nb, _ := newTestBackend(t)
	nb.handleEvent(msgEvent(dm, dm, "m", false, t0, text("x")))
	own := webMsg("m", dm, false, t0.Unix(), nil)
	own.Message.Reactions = []*waWeb.Reaction{reaction("👍", "", true, 1)}
	historyAux(nb, nb.cur(), &waHistorySync.Conversation{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{own}})
	if got := reactionsOf(t, nb, dm, "m"); len(got) != 0 {
		t.Fatalf("unpaired own reaction stored: %v", got)
	}
	// Newsletter chats have no reactor JIDs.
	if s := b.historySender(jid("1@newsletter"), &waCommon.MessageKey{}, ownPN); s != "" {
		t.Fatalf("newsletter sender %q", s)
	}
}

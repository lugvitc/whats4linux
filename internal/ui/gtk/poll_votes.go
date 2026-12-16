package gtkui

import (
	"context"
	"maps"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The poll votes side panel (React PollVotesSidebar.tsx): the question,
// "N of M members voted", then every option by vote count with an
// "N votes ★" pill and its voters (avatar, name, when).

const (
	pollVotesPanelPrefix = "poll-votes:"
	pollVoterRowAvatar   = 40
	pollDetailsTimeout   = 20 * time.Second
)

// pollVotesView is the open votes panel.
type pollVotesView struct {
	h       *Host
	chat    model.Chat
	msgID   string
	body    *gtk.Box
	title   *gtk.Label
	summary *gtk.Label
	list    *gtk.Box
	empty   *gtk.Label          // "This poll is no longer available"
	secs    []*pollVotesSection // per option index, reused across renders
	poll    *model.Poll
	members int
	closed  bool
	names   map[string]string // voter names resolved by the panel (ContactNamer)
	asked   map[string]bool
	// ready (screenshot actions) runs once the poll and member count are in.
	ready       func()
	gotPoll     bool
	gotMembers  bool
	readyCalled bool
}

// openPollVotes opens the votes panel of poll msgID in chat.
func openPollVotes(h *Host, chat model.Chat, msgID string) {
	pollOpenVotes(h, chat, msgID, nil)
}

// pollOpenVotes is openPollVotes with a callback run once the poll and the
// member count are shown (or failed).
func pollOpenVotes(h *Host, chat model.Chat, msgID string, ready func()) *pollVotesView {
	if h == nil || chat.ID == "" || msgID == "" {
		return nil
	}
	v := &pollVotesView{h: h, chat: chat, msgID: msgID, ready: ready, names: map[string]string{}, asked: map[string]bool{}}
	v.title = gtk.NewLabel("")
	v.title.AddCSSClass("poll-votes-question")
	v.title.SetXAlign(0)
	v.title.SetWrap(true)
	v.title.SetWrapMode(pango.WrapWordChar)
	v.summary = gtk.NewLabel("")
	v.summary.AddCSSClass("poll-votes-summary")
	v.summary.SetXAlign(0)
	v.list = gtk.NewBox(gtk.OrientationVertical, 20)
	v.list.AddCSSClass("poll-votes-list")
	v.body = gtk.NewBox(gtk.OrientationVertical, 0)
	v.body.AddCSSClass("poll-votes")
	v.body.Append(v.title)
	v.body.Append(v.summary)
	v.body.Append(v.list)

	st := pollStateOf(h)
	if m, ok := h.Message(chat.ID, msgID); ok && m.Poll != nil {
		v.poll = m.Poll
	}
	h.OpenSidePanel(SidePanel{
		ID:    pollVotesPanelPrefix + msgID,
		Title: "Poll details",
		Body:  v.body,
		OnClose: func() {
			v.closed = true
			if st := pollStateOf(h); st.votes == v {
				st.votes = nil
			}
		},
	})
	st.votes = v
	v.render()
	v.fetch()
	v.fetchMembers()
	return v
}

// fetch re-reads the poll off the main thread (pollRequestDetails;
// detailsDone reports back).
func (v *pollVotesView) fetch() {
	if _, ok := v.h.Backend().(model.PollService); !ok {
		v.detailsDone(model.ErrUnsupported)
		return
	}
	pollRequestDetails(v.h, v.chat.ID, v.msgID)
}

// detailsDone: a read of the panel's poll finished (its result, when
// newer, already went through setPoll).
func (v *pollVotesView) detailsDone(error) {
	v.gotPoll = true
	v.render()
	v.maybeReady()
}

// fetchMembers loads the member count off the main thread.
func (v *pollVotesView) fetchMembers() {
	c, chat, b := v.h.Context(), v.chat, v.h.Backend()
	go func() {
		ctx, cancel := context.WithTimeout(c.Ctx, pollDetailsTimeout)
		defer cancel()
		n := pollMemberCount(ctx, b, chat)
		c.Post(func() {
			v.gotMembers = true
			v.members = n
			v.render()
			v.maybeReady()
		})
	}()
}

func (v *pollVotesView) maybeReady() {
	if v.gotPoll && v.gotMembers && !v.readyCalled && v.ready != nil {
		v.readyCalled = true
		v.ready()
	}
}

// setPoll shows p (live refresh).
func (v *pollVotesView) setPoll(p model.Poll) {
	v.poll = &p
	v.render()
}

// render updates the panel from the poll, reusing the option sections
// and voter rows (and their avatars) already built.
func (v *pollVotesView) render() {
	if v.closed {
		return
	}
	if v.poll == nil {
		v.title.SetText("")
		v.summary.SetVisible(false)
		for _, sec := range v.secs {
			sec.box.SetVisible(false)
		}
		if v.gotPoll && v.empty == nil {
			v.empty = pollMutedLabel(i18n.T("This poll is no longer available"), "poll-votes-empty")
			v.list.Append(v.empty)
		}
		return
	}
	if v.empty != nil {
		v.list.Remove(v.empty)
		v.empty = nil
	}
	p := *v.poll
	tally := view.TallyPoll(p)
	v.title.SetText(p.Question)
	sum := view.PollVotesSummary(tally.Total, v.members)
	v.summary.SetText(sum)
	v.summary.SetVisible(sum != "")
	now := time.Now()
	if c := v.h.Context(); c != nil && c.Now != nil {
		now = c.Now()
	}
	for len(v.secs) < len(p.Options) {
		sec := newPollVotesSection()
		v.list.Append(sec.box)
		v.secs = append(v.secs, sec)
	}
	for i := len(p.Options); i < len(v.secs); i++ {
		v.secs[i].box.SetVisible(false)
	}
	var prev gtk.Widgetter
	for _, i := range view.PollOrderByCount(tally.Counts) {
		sec := v.secs[i]
		sec.box.SetVisible(true)
		v.list.ReorderChildAfter(sec.box, prev)
		prev = sec.box
		v.renderSection(sec, p.Options[i], tally.Counts[i], tally.Winners[i], tally.Voters[i], now, p.HideVoterNames)
	}
	if !p.HideVoterNames {
		v.lookupNames(p)
	}
}

// pollVotesSection is one option of the panel.
type pollVotesSection struct {
	box, rows *gtk.Box
	name      *gtk.Label
	pill      *gtk.Label
	none      *gtk.Label
	voters    map[string]*pollVoterRow // by voter ID
}

// pollVoterRow is one voter of a section.
type pollVoterRow struct {
	box        *gtk.Box
	avatar     *Avatar
	name, when *gtk.Label
	shownName  string
	shown      bool // shownName was applied once (it may be "")
}

func newPollVotesSection() *pollVotesSection {
	s := &pollVotesSection{voters: map[string]*pollVoterRow{}}
	s.name = gtk.NewLabel("")
	s.name.AddCSSClass("poll-votes-option")
	s.name.SetXAlign(0)
	s.name.SetHExpand(true)
	s.name.SetWrap(true)
	s.name.SetWrapMode(pango.WrapWordChar)
	s.pill = gtk.NewLabel("")
	s.pill.AddCSSClass("poll-votes-pill")
	s.pill.SetVAlign(gtk.AlignCenter)
	head := gtk.NewBox(gtk.OrientationHorizontal, 8)
	head.AddCSSClass("poll-votes-head")
	head.Append(s.name)
	head.Append(s.pill)
	s.none = pollMutedLabel(i18n.T("No votes yet"), "poll-votes-none")
	s.rows = gtk.NewBox(gtk.OrientationVertical, 6)
	s.box = gtk.NewBox(gtk.OrientationVertical, 8)
	s.box.AddCSSClass("poll-votes-section")
	s.box.Append(head)
	s.box.Append(s.none)
	s.box.Append(s.rows)
	return s
}

// renderSection updates sec: name, count pill, and its voter rows in
// order (rows of voters who left the option are removed; the others keep
// their widgets and avatars).
func (v *pollVotesView) renderSection(sec *pollVotesSection, opt string, count int, winner bool, voters []model.PollVote, now time.Time, hidden bool) {
	sec.name.SetText(opt)
	text := view.PollVoteCount(count)
	if winner {
		text += " ★"
	}
	sec.pill.SetText(text)
	sec.pill.SetVisible(count > 0)
	setClass(gtk.BaseWidget(sec.pill), "winner", winner)
	sec.none.SetVisible(len(voters) == 0)
	sec.rows.SetVisible(len(voters) > 0 && !hidden)
	if hidden {
		voters = nil
	}

	keep := make(map[string]bool, len(voters))
	var prev gtk.Widgetter
	for _, vt := range voters {
		keep[vt.VoterID] = true
		r := sec.voters[vt.VoterID]
		if r == nil {
			r = v.newVoterRow(vt.VoterID)
			sec.voters[vt.VoterID] = r
			sec.rows.Append(r.box)
		}
		sec.rows.ReorderChildAfter(r.box, prev)
		prev = r.box
		v.updateVoterRow(r, vt, now)
	}
	for id, r := range sec.voters {
		if !keep[id] {
			sec.rows.Remove(r.box)
			delete(sec.voters, id)
		}
	}
}

func (v *pollVotesView) newVoterRow(id string) *pollVoterRow {
	r := &pollVoterRow{}
	r.avatar = NewAvatar(v.h.Context(), id, "", pollVoterRowAvatar)
	r.name = gtk.NewLabel("")
	r.name.AddCSSClass("poll-voter-name")
	r.name.SetXAlign(0)
	r.name.SetEllipsize(pango.EllipsizeEnd)
	r.when = gtk.NewLabel("")
	r.when.AddCSSClass("poll-voter-time")
	r.when.SetXAlign(0)
	col := gtk.NewBox(gtk.OrientationVertical, 0)
	col.SetVAlign(gtk.AlignCenter)
	col.Append(r.name)
	col.Append(r.when)
	r.box = gtk.NewBox(gtk.OrientationHorizontal, 12)
	r.box.AddCSSClass("poll-voter-row")
	r.box.Append(r.avatar.Root)
	r.box.Append(col)
	return r
}

// updateVoterRow sets a row's name (re-targeting the avatar only when the
// name changed) and vote time.
func (v *pollVotesView) updateVoterRow(r *pollVoterRow, vt model.PollVote, now time.Time) {
	name := pollVoterName(v.h, vt)
	if n := v.names[vt.VoterID]; n != "" && !vt.FromMe {
		name = n
	}
	if !r.shown || name != r.shownName {
		r.shown, r.shownName = true, name
		r.name.SetText(name)
		r.avatar.Update(vt.VoterID, name)
	}
	t := view.VoteTimeLabel(vt.At.Local(), now.Local())
	r.when.SetText(t)
	r.when.SetVisible(t != "")
}

// lookupNames resolves voters the UI has no name for (ContactNamer, off
// the main thread, once per voter) and re-renders when one is found.
func (v *pollVotesView) lookupNames(p model.Poll) {
	cn, ok := v.h.Backend().(model.ContactNamer)
	if !ok {
		return
	}
	var ids []string
	for _, vt := range p.Votes {
		if vt.FromMe || v.asked[vt.VoterID] {
			continue
		}
		v.asked[vt.VoterID] = true
		if n, ok := v.h.Name(vt.VoterID); !ok || strings.TrimSpace(n) == "" {
			ids = append(ids, vt.VoterID)
		}
	}
	if len(ids) == 0 {
		return
	}
	c := v.h.Context()
	go func() {
		ctx, cancel := context.WithTimeout(c.Ctx, pollDetailsTimeout)
		defer cancel()
		found := map[string]string{}
		for _, id := range ids {
			if n, err := cn.ContactName(ctx, id); err == nil && strings.TrimSpace(n) != "" {
				found[id] = strings.TrimSpace(n)
			}
		}
		if len(found) == 0 {
			return
		}
		c.Post(func() {
			maps.Copy(v.names, found)
			v.render()
		})
	}()
}

func pollMutedLabel(text, class string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.AddCSSClass(class)
	l.SetXAlign(0)
	return l
}

// pollMemberCount is how many people can vote in chat:
// GroupService.ParticipantCount, else the GroupMembers count, for groups;
// 2 for direct chats; 0 when unknown. Network I/O: off the main thread
// only.
func pollMemberCount(ctx context.Context, b model.Backend, chat model.Chat) int {
	kind := chat.Kind
	if kind == model.ChatDirect {
		kind = chatKindOf(chat.ID)
	}
	switch kind {
	case model.ChatDirect:
		return 2
	case model.ChatGroup, model.ChatCommunity:
	default:
		return 0
	}
	if gs, ok := b.(model.GroupService); ok {
		if gi, err := gs.GroupDetails(ctx, chat.ID); err == nil {
			if gi.ParticipantCount > 0 {
				return gi.ParticipantCount
			}
			if len(gi.Members) > 0 {
				return len(gi.Members)
			}
		}
	}
	if gm, ok := b.(model.GroupMembers); ok {
		if ms, err := gm.GroupMembers(ctx, chat.ID); err == nil {
			return len(ms)
		}
	}
	return 0
}

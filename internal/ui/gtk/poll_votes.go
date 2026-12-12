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

// fetch re-reads the poll off the main thread (PollService.PollDetails).
func (v *pollVotesView) fetch() {
	ps, ok := v.h.Backend().(model.PollService)
	if !ok {
		v.gotPoll = true
		v.render()
		v.maybeReady()
		return
	}
	c, chatID, msgID := v.h.Context(), v.chat.ID, v.msgID
	go func() {
		ctx, cancel := context.WithTimeout(c.Ctx, pollDetailsTimeout)
		defer cancel()
		p, err := ps.PollDetails(ctx, chatID, msgID)
		c.Post(func() {
			v.gotPoll = true
			if err == nil {
				v.setPoll(p)
			} else {
				v.render()
			}
			v.maybeReady()
		})
	}()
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

// render rebuilds the panel body from the poll.
func (v *pollVotesView) render() {
	if v.closed {
		return
	}
	for c := v.list.FirstChild(); c != nil; c = v.list.FirstChild() {
		v.list.Remove(c)
	}
	if v.poll == nil {
		v.title.SetText("")
		v.summary.SetText("")
		v.summary.SetVisible(false)
		if v.gotPoll {
			v.list.Append(pollMutedLabel(i18n.T("This poll is no longer available"), "poll-votes-empty"))
		}
		return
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
	for _, i := range view.PollOrderByCount(tally.Counts) {
		v.list.Append(v.optionSection(p.Options[i], tally.Counts[i], tally.Winners[i], tally.Voters[i], now))
	}
	v.lookupNames(p)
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

// optionSection is one option: its name, the count pill and its voters.
func (v *pollVotesView) optionSection(opt string, count int, winner bool, voters []model.PollVote, now time.Time) gtk.Widgetter {
	name := gtk.NewLabel(opt)
	name.AddCSSClass("poll-votes-option")
	name.SetXAlign(0)
	name.SetHExpand(true)
	name.SetWrap(true)
	name.SetWrapMode(pango.WrapWordChar)
	head := gtk.NewBox(gtk.OrientationHorizontal, 8)
	head.AddCSSClass("poll-votes-head")
	head.Append(name)
	if count > 0 {
		text := view.PollVoteCount(count)
		if winner {
			text += " ★"
		}
		pill := gtk.NewLabel(text)
		pill.AddCSSClass("poll-votes-pill")
		pill.SetVAlign(gtk.AlignCenter)
		if winner {
			pill.AddCSSClass("winner")
		}
		head.Append(pill)
	}
	sec := gtk.NewBox(gtk.OrientationVertical, 8)
	sec.AddCSSClass("poll-votes-section")
	sec.Append(head)
	if len(voters) == 0 {
		sec.Append(pollMutedLabel(i18n.T("No votes yet"), "poll-votes-none"))
		return sec
	}
	rows := gtk.NewBox(gtk.OrientationVertical, 6)
	for _, vt := range voters {
		rows.Append(v.voterRow(vt, now))
	}
	sec.Append(rows)
	return sec
}

// voterRow is a voter: avatar, name ("You" for us) and when they voted.
func (v *pollVotesView) voterRow(vt model.PollVote, now time.Time) gtk.Widgetter {
	name := pollVoterName(v.h, vt)
	if n := v.names[vt.VoterID]; n != "" && !vt.FromMe {
		name = n
	}
	av := NewAvatar(v.h.Context(), vt.VoterID, name, pollVoterRowAvatar)
	nl := gtk.NewLabel(name)
	nl.AddCSSClass("poll-voter-name")
	nl.SetXAlign(0)
	nl.SetEllipsize(pango.EllipsizeEnd)
	col := gtk.NewBox(gtk.OrientationVertical, 0)
	col.SetVAlign(gtk.AlignCenter)
	col.Append(nl)
	if t := view.VoteTimeLabel(vt.At.Local(), now.Local()); t != "" {
		tl := gtk.NewLabel(t)
		tl.AddCSSClass("poll-voter-time")
		tl.SetXAlign(0)
		col.Append(tl)
	}
	row := gtk.NewBox(gtk.OrientationHorizontal, 12)
	row.AddCSSClass("poll-voter-row")
	row.Append(av.Root)
	row.Append(col)
	return row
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

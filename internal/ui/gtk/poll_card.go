package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The poll card (React PollCard.tsx): question, "Select one" hint, one
// button per option (indicator, text, ≤ 2 voter avatars + "+N", count,
// progress bar), an error line and "View votes".

const (
	pollMaxShownOptions = 12 // WhatsApp's limit; more (a remote poll) collapse into "N more options"
	pollMaxVoterAvatars = 2
	pollVoterAvatarSize = 22
	pollVoteTimeout     = 30 * time.Second
)

// iconPollCheck is the multi-choice check mark (Material "check"; React
// draws the same tick as a stroked "M20 6 9 17l-5-5").
var iconPollCheck = iconDef{24, "M9 16.17 4.83 12l-1.42 1.41L9 19 21 7l-1.41-1.41z"}

// pollState is the per-account poll UI state (Host.Ext "m6.poll"): votes
// in flight and their errors live here, keyed by message, so a rebind or
// a recycled row never shows stale optimistic state. Main thread only.
type pollState struct {
	inflight map[string][]int    // pollKey → optimistic selection while SendPollVote runs
	settled  map[string]pollSent // pollKey → selection confirmed by the backend, until the poll changes
	errs     map[string]string   // pollKey → error of the last vote
	parts    map[*pollPart]bool  // bound cards
	votes    *pollVotesView      // the open votes panel, if any
	dialog   func()              // closes the open create-poll dialog, if any
	dialogOf *pollDialog         // that dialog
	reads    pollReads           // PollDetails reads per poll (stale results dropped)
	modal    *pollModal          // the open modal (poll or contact-share dialog), if any
}

// pollSent is a successful vote whose update event has not changed the
// bound poll yet.
type pollSent struct {
	sel  []int
	poll *model.Poll
}

const pollExtKey = "m6.poll"

func pollStateOf(h *Host) *pollState {
	return hostExt(h, pollExtKey, func() *pollState {
		return &pollState{inflight: map[string][]int{}, settled: map[string]pollSent{}, errs: map[string]string{}, parts: map[*pollPart]bool{}}
	})
}

func pollKey(chatID, msgID string) string { return chatID + "\x00" + msgID }

// pollPart is the poll bubble part of one timeline row.
type pollPart struct {
	h        *Host
	root     *gtk.Box
	question *gtk.Label
	subtitle *gtk.Label
	options  *gtk.Box
	moreOpts *gtk.Label // "N more options" beyond pollMaxShownOptions
	rows     []*pollOptionRow
	errLabel *gtk.Label
	viewBtn  *gtk.Button

	bound bool
	chat  model.Chat
	msg   model.Message
	shown []int // selection on screen
}

// pollOptionRow is one option button of a card.
type pollOptionRow struct {
	btn       *gtk.Button
	indicator *gtk.Box
	check     *gtk.DrawingArea
	dot       *gtk.Box
	label     *gtk.Label
	avatars   *gtk.Box
	avs       []*Avatar
	more      *gtk.Label
	count     *gtk.Label
	bar       *gtk.ProgressBar
}

func newPollPart(h *Host) BubblePart {
	p := &pollPart{h: h}
	p.question = gtk.NewLabel("")
	p.question.AddCSSClass("poll-question")
	p.question.SetXAlign(0)
	p.question.SetWrap(true)
	p.question.SetWrapMode(pango.WrapWordChar)

	p.subtitle = gtk.NewLabel("")
	p.subtitle.AddCSSClass("poll-subtitle")
	p.subtitle.SetXAlign(0)

	p.options = gtk.NewBox(gtk.OrientationVertical, 6)
	p.options.AddCSSClass("poll-options")

	p.errLabel = gtk.NewLabel("")
	p.errLabel.AddCSSClass("poll-error")
	p.errLabel.SetXAlign(0)
	p.errLabel.SetWrap(true)
	p.errLabel.SetWrapMode(pango.WrapWordChar)
	p.errLabel.SetVisible(false)

	p.viewBtn = gtk.NewButtonWithLabel(i18n.T("View votes"))
	p.viewBtn.AddCSSClass("poll-view-votes")
	p.viewBtn.ConnectClicked(func() {
		if p.bound {
			openPollVotes(p.h, p.chat, p.msg.ID)
		}
	})

	p.root = gtk.NewBox(gtk.OrientationVertical, 0)
	p.root.AddCSSClass("poll-card")
	p.root.SetSizeRequest(240, -1)
	p.root.Append(p.question)
	p.root.Append(p.subtitle)
	p.root.Append(p.options)
	p.moreOpts = gtk.NewLabel("")
	p.moreOpts.AddCSSClass("poll-more-options")
	p.moreOpts.SetXAlign(0)
	p.moreOpts.SetVisible(false)
	p.root.Append(p.moreOpts)
	p.root.Append(p.errLabel)
	p.root.Append(p.viewBtn)
	return p
}

func (p *pollPart) Root() gtk.Widgetter { return p.root }

// Bind shows b.Msg's poll; false when it has none (the placeholder text
// shows). Rebinding the same message keeps its vote in flight.
func (p *pollPart) Bind(b BubbleBinding) bool {
	if b.Msg.Poll == nil {
		p.Unbind()
		return false
	}
	p.bound, p.chat, p.msg = true, b.Chat, b.Msg
	if p.h != nil {
		pollStateOf(p.h).parts[p] = true
	}
	p.render()
	return true
}

// Unbind drops the message (row recycled or message changed). Votes in
// flight stay in the per-account state.
func (p *pollPart) Unbind() {
	if p.h != nil && p.bound {
		delete(pollStateOf(p.h).parts, p)
	}
	p.bound, p.chat, p.msg, p.shown = false, model.Chat{}, model.Message{}, nil
}

func (p *pollPart) key() string { return pollKey(p.msg.ChatID, p.msg.ID) }

// selection returns what the card shows as chosen and whether a vote is
// in flight.
func (p *pollPart) selection(st *pollState) (sel []int, sending bool) {
	k := p.key()
	if s, ok := st.inflight[k]; ok {
		return s, true
	}
	if s, ok := st.settled[k]; ok {
		if s.poll == p.msg.Poll {
			return s.sel, false
		}
		delete(st.settled, k) // the update arrived: the poll is the truth again
	}
	return view.MyPollChoice(*p.msg.Poll), false
}

// render redraws the bound poll.
func (p *pollPart) render() {
	if !p.bound || p.msg.Poll == nil {
		return
	}
	poll := *p.msg.Poll
	st := pollStateOf(p.h)
	sel, sending := p.selection(st)
	p.shown = sel
	tally := view.TallyPoll(poll)
	multi := poll.SelectableCount != 1

	p.question.SetText(poll.Question)
	p.subtitle.SetText(view.PollSubtitle(poll.SelectableCount))
	shown := min(len(poll.Options), pollMaxShownOptions) // a remote poll may have more than WhatsApp allows
	for len(p.rows) < shown {
		p.rows = append(p.rows, p.newOptionRow(len(p.rows)))
	}
	for i, r := range p.rows {
		gtk.BaseWidget(r.btn).SetVisible(i < shown)
		if i >= shown {
			continue
		}
		p.renderOption(r, poll.Options[i], slices.Contains(sel, i), multi, tally, i)
		r.btn.SetSensitive(!sending)
	}
	more := len(poll.Options) - shown
	p.moreOpts.SetText(fmt.Sprintf(i18n.N("%d more option", "%d more options", more), more))
	p.moreOpts.SetVisible(more > 0)
	msg := st.errs[p.key()]
	p.errLabel.SetText(msg)
	p.errLabel.SetVisible(msg != "")
	// The "View votes" message action's rule (pollHasResults).
	results := pollHasResults(p.h, p.msg)
	p.viewBtn.SetSensitive(results)
	if results {
		p.viewBtn.SetTooltipText("")
	} else {
		p.viewBtn.SetTooltipText(i18n.T("No votes yet"))
	}
}

func (p *pollPart) renderOption(r *pollOptionRow, text string, checked, multi bool, tally view.PollTally, i int) {
	r.label.SetText(text)
	setClass(gtk.BaseWidget(r.btn), "selected", checked)
	setClass(gtk.BaseWidget(r.indicator), "multi", multi)
	setClass(gtk.BaseWidget(r.indicator), "checked", checked)
	r.check.SetVisible(multi && checked)
	r.dot.SetVisible(!multi && checked)

	results := tally.Total > 0
	voters := tally.Voters[i]
	if !results {
		voters = nil
	}
	shown := min(len(voters), pollMaxVoterAvatars)
	for len(r.avs) < shown {
		a := NewAvatar(p.h.Context(), "", "", pollVoterAvatarSize)
		gtk.BaseWidget(a.Root).AddCSSClass("poll-voter-avatar")
		r.avatars.Append(a.Root)
		r.avs = append(r.avs, a)
	}
	for j, a := range r.avs {
		gtk.BaseWidget(a.Root).SetVisible(j < shown)
		if j < shown {
			if v := voters[j]; a.id != v.VoterID {
				a.Update(v.VoterID, pollVoterName(p.h, v))
			}
		}
	}
	r.avatars.SetVisible(shown > 0)
	more := len(voters) - shown
	r.more.SetText("+" + strconv.Itoa(more))
	r.more.SetVisible(more > 0)
	count := tally.Counts[i]
	r.count.SetText(strconv.Itoa(count))
	r.count.SetVisible(results && count > 0)
	r.bar.SetFraction(float64(tally.Percent[i]) / 100)
	r.bar.SetVisible(results)

	tip := text
	if results {
		tip += " — " + view.PollVoteCount(count)
	}
	r.btn.SetTooltipText(tip)
	pollA11yLabel(r.btn, tip)
	pollA11yPressed(r.btn, checked)
}

// newOptionRow builds option button i.
func (p *pollPart) newOptionRow(i int) *pollOptionRow {
	r := &pollOptionRow{}
	r.indicator = gtk.NewBox(gtk.OrientationHorizontal, 0)
	r.indicator.AddCSSClass("poll-indicator")
	r.indicator.SetVAlign(gtk.AlignCenter)
	r.indicator.SetHAlign(gtk.AlignCenter)
	r.check = newIcon(iconPollCheck, 13, "poll-check")
	r.check.SetHExpand(true)
	r.dot = gtk.NewBox(gtk.OrientationHorizontal, 0)
	r.dot.AddCSSClass("poll-dot")
	r.dot.SetHAlign(gtk.AlignCenter)
	r.dot.SetVAlign(gtk.AlignCenter)
	r.dot.SetHExpand(true)
	r.indicator.Append(r.check)
	r.indicator.Append(r.dot)

	r.label = gtk.NewLabel("")
	r.label.AddCSSClass("poll-option-text")
	r.label.SetXAlign(0)
	r.label.SetHExpand(true)
	r.label.SetWrap(true)
	r.label.SetWrapMode(pango.WrapWordChar)

	r.avatars = gtk.NewBox(gtk.OrientationHorizontal, 0)
	r.avatars.AddCSSClass("poll-voters")
	r.avatars.SetVAlign(gtk.AlignCenter)
	r.more = gtk.NewLabel("")
	r.more.AddCSSClass("poll-more")
	r.count = gtk.NewLabel("")
	r.count.AddCSSClass("poll-count")

	top := gtk.NewBox(gtk.OrientationHorizontal, 8)
	top.Append(r.indicator)
	top.Append(r.label)
	top.Append(r.avatars)
	top.Append(r.more)
	top.Append(r.count)

	r.bar = gtk.NewProgressBar()
	r.bar.AddCSSClass("poll-bar")
	r.bar.SetMarginStart(26) // React ml-6 under the indicator

	col := gtk.NewBox(gtk.OrientationVertical, 6)
	col.Append(top)
	col.Append(r.bar)

	r.btn = pollNewToggleButton()
	r.btn.AddCSSClass("poll-option")
	r.btn.SetChild(col)
	r.btn.ConnectClicked(func() { p.click(i) })
	p.options.Append(r.btn)
	return r
}

// click votes for option i (React toggleOption): ignored while a vote of
// this poll is in flight or when the selection limit is reached.
func (p *pollPart) click(i int) {
	if !p.bound || p.msg.Poll == nil || i >= len(p.msg.Poll.Options) {
		return
	}
	st := pollStateOf(p.h)
	k := p.key()
	if _, busy := st.inflight[k]; busy {
		return
	}
	cur, _ := p.selection(st)
	next, ok := view.NextPollSelection(p.msg.Poll.SelectableCount, cur, i)
	if !ok {
		return
	}
	if next == nil {
		next = []int{}
	}
	ps, ok := p.h.Backend().(model.PollService)
	if !ok {
		st.errs[k] = pollVoteError(model.ErrUnsupported)
		p.render()
		return
	}
	names := make([]string, len(next))
	for j, n := range next {
		names[j] = p.msg.Poll.Options[n]
	}
	st.inflight[k] = next
	delete(st.errs, k)
	delete(st.settled, k)
	refreshPollParts(st, k)

	c := p.h.Context()
	chatID, msgID := p.msg.ChatID, p.msg.ID
	go func() {
		ctx, cancel := context.WithTimeout(c.Ctx, pollVoteTimeout)
		defer cancel()
		err := ps.SendPollVote(ctx, chatID, msgID, names)
		c.Post(func() { pollVoteDone(p.h, chatID, msgID, next, err) })
	}()
}

// pollVoteDone ends a vote in flight: success keeps the selection until
// the update event changes the poll; failure reverts to the stored vote
// and shows why.
func pollVoteDone(h *Host, chatID, msgID string, sel []int, err error) {
	st := pollStateOf(h)
	k := pollKey(chatID, msgID)
	if _, ok := st.inflight[k]; !ok {
		return // logged out meanwhile (fresh state)
	}
	delete(st.inflight, k)
	if err != nil {
		st.errs[k] = pollVoteError(err)
	} else if p := pollShownPoll(h, st, k, chatID, msgID); p != nil {
		st.settled[k] = pollSent{sel: sel, poll: p}
	}
	refreshPollParts(st, k)
}

// pollHasResults reports whether m's results can be viewed: we voted or
// anyone voted (pollResultsVisible), or the backend confirmed a vote of
// ours whose update has not arrived yet.
func pollHasResults(h *Host, m model.Message) bool {
	if pollResultsVisible(m) {
		return true
	}
	if m.Poll == nil || h == nil {
		return false
	}
	s, ok := pollStateOf(h).settled[pollKey(m.ChatID, m.ID)]
	return ok && s.poll == m.Poll && len(s.sel) > 0
}

// pollShownPoll is the poll on screen for key: a bound card's, else the
// loaded message's; nil when neither is known.
func pollShownPoll(h *Host, st *pollState, key, chatID, msgID string) *model.Poll {
	for p := range st.parts {
		if p.bound && p.key() == key && p.msg.Poll != nil {
			return p.msg.Poll
		}
	}
	if m, ok := h.Message(chatID, msgID); ok {
		return m.Poll
	}
	return nil
}

// refreshPollParts redraws the bound cards of key.
func refreshPollParts(st *pollState, key string) {
	for p := range st.parts {
		if p.bound && p.key() == key {
			p.render()
		}
	}
}

// pollVoteError is the card's error line for a failed vote.
func pollVoteError(err error) string {
	switch {
	case errors.Is(err, model.ErrNotFound):
		return i18n.T("This poll is no longer available")
	case pollOffline(err):
		return i18n.T("You're offline")
	}
	return i18n.T("Couldn't send your vote")
}

// pollOffline reports whether err means the session is not connected
// (the backend's ErrNotReady, whatsmeow's "websocket not connected", a
// timeout). The UI cannot import the backend, so its errors are matched
// by text.
func pollOffline(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	s := strings.ToLower(err.Error())
	for _, sub := range []string{"not ready", "not connected", "offline", "no connection"} {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// pollVoterName names a voter: "You", else the known name, else
// "+digits", else the JID's user part.
func pollVoterName(h *Host, v model.PollVote) string {
	if v.FromMe {
		return i18n.T("You")
	}
	if n, ok := h.Name(v.VoterID); ok && strings.TrimSpace(n) != "" {
		return strings.TrimSpace(n)
	}
	return jidFallbackName(v.VoterID)
}

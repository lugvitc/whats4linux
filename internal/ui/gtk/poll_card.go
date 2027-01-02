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

// All poll variants share a card. The timeline places its usual timestamp
// and delivery controls between the last option and the results action.
const (
	pollMaxShownOptions = 12 // WhatsApp's limit; more (a remote poll) collapse into "N more options"
	pollMaxVoterAvatars = 2
	pollVoterAvatarSize = 16
	pollVoteTimeout     = 30 * time.Second
)

var iconPollSingle = iconDef{24, "M12 3a9 9 0 1 0 0 18 9 9 0 1 0 0-18Zm-1.5 13.5-4-4L8 11l2.5 2.5L16 8l1.5 1.5Z"}
var iconPollCheck = iconDef{24, "M9 16.17 4.83 12l-1.42 1.41L9 19 21 7l-1.41-1.41z"}
var iconPollMulti = iconDef{24, "M7.88 6.11a5.9 5.9 0 0 1 3.17.93A7.07 7.07 0 0 0 9.1 11l-2.05 2.05-1.26-1.25a.6.6 0 0 0-.85.85l1.68 1.68a.6.6 0 0 0 .85 0l1.6-1.6a7.01 7.01 0 0 0 1.98 4.23A5.89 5.89 0 1 1 7.87 6.11ZM16.12 6.11a5.89 5.89 0 1 1 0 11.78 5.89 5.89 0 0 1 0-11.78Zm2.92 4.03a.6.6 0 0 0-.85 0l-2.9 2.9-1.26-1.25a.6.6 0 0 0-.84.85l1.68 1.68a.6.6 0 0 0 .84 0l3.33-3.33a.6.6 0 0 0 0-.85Z"}
var iconPollHidden = iconDef{24, "m19.8 22.6-4.2-4.15A12 12 0 0 1 12 19c-2.52 0-4.76-.7-6.72-2.09A11.9 11.9 0 0 1 1 11.5 11.85 11.85 0 0 1 4.15 7L1.4 4.2l1.4-1.4 18.4 18.4-1.4 1.4ZM12 16a4.9 4.9 0 0 0 1.03-.13l-5.4-5.4a3.25 3.25 0 0 0-.13 1.03c0 1.25.44 2.31 1.31 3.19A4.34 4.34 0 0 0 12 16Zm7.3.45-3.18-3.15a4.2 4.2 0 0 0 .38-1.8c0-1.25-.44-2.31-1.31-3.19a4.34 4.34 0 0 0-4.13-1.21c-.29.07-.58.17-.86.3L7.65 4.85A11.08 11.08 0 0 1 12 4c2.52 0 4.76.7 6.73 2.09A11.9 11.9 0 0 1 23 11.5a11.7 11.7 0 0 1-3.7 4.95Zm-4.63-4.6-3-3c.47-.08.9-.05 1.3.11a2.84 2.84 0 0 1 1.62 1.73c.12.39.15.78.09 1.16Z"}
var iconPollSchedule = iconDef{24, "M13 11.6V8c0-.28-.1-.52-.29-.71A.97.97 0 0 0 12 7c-.28 0-.52.1-.71.29A.94.94 0 0 0 11 8v3.97a1.03 1.03 0 0 0 .3.73l3.3 3.3c.18.18.42.27.7.27.28 0 .52-.09.7-.27a.95.95 0 0 0 .27-.7.96.96 0 0 0-.27-.7l-3-3ZM12 22a10.1 10.1 0 0 1-9.21-6.1A9.74 9.74 0 0 1 2 12a10.1 10.1 0 0 1 6.1-9.21A9.74 9.74 0 0 1 12 2a10.1 10.1 0 0 1 9.21 6.1c.53 1.22.79 2.52.79 3.9s-.26 2.68-.79 3.9a10.1 10.1 0 0 1-5.31 5.31A9.74 9.74 0 0 1 12 22Z"}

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
	h                      *Host
	root                   *gtk.Box
	question               *gtk.Label
	subtitle               *gtk.Label
	singleIcon, multiIcon  *gtk.DrawingArea
	hiddenIcon             *gtk.DrawingArea
	hiddenLabel, separator *gtk.Label
	endRow                 *gtk.Box
	endLabel               *gtk.Label
	options                *gtk.Box
	moreOpts               *gtk.Label // "N more options" beyond pollMaxShownOptions
	rows                   []*pollOptionRow
	errLabel               *gtk.Label
	meta                   *gtk.Box
	viewBtn                *gtk.Button

	bound         bool
	chat          model.Chat
	msg           model.Message
	shown         []int // selection on screen
	cancelEnd     func()
	rendered      bool
	lastPoll      model.Poll
	lastTally     view.PollTally
	lastSending   bool
	lastEnded     bool
	lastEndStatus string
	lastErr       string
	lastResults   bool
}

// pollOptionRow is one option button of a card.
type pollOptionRow struct {
	btn       *gtk.Button
	indicator *gtk.Box
	check     *gtk.DrawingArea
	label     *gtk.Label
	avatars   *gtk.Box
	avs       []*senderAvatar
	more      *gtk.Label
	count     *gtk.Label
	bar       *gtk.ProgressBar
}

// layoutPoll lets the row layout size short and long questions alike. The
// quick reaction button sits outside the card’s measured width.
func (w *timelineRow) layoutPoll(poll, outgoing bool) int {
	setClass(&w.row.Widget, "poll-row", poll)
	setClass(&w.row.Widget, "poll-out", poll && outgoing)
	w.bubble.SetHExpand(poll)
	if poll {
		w.content.SetHAlign(gtk.AlignFill)
		if side := w.parts.box(SlotSide); side != nil && side.Visible() {
			_, width, _, _ := side.Measure(gtk.OrientationHorizontal, -1)
			return width
		}
	}
	return 0
}

func newPollPart(h *Host) BubblePart {
	p := &pollPart{h: h}
	p.question = gtk.NewLabel("")
	p.question.AddCSSClass("poll-question")
	p.question.SetXAlign(0)
	p.question.SetWrap(true)
	p.question.SetWrapMode(pango.WrapWordChar)

	p.subtitle = gtk.NewLabel("")
	p.subtitle.SetXAlign(0)
	p.singleIcon = newIcon(iconPollSingle, 16, "poll-subtitle-icon")
	p.multiIcon = newIcon(iconPollMulti, 20, "poll-subtitle-icon")
	p.hiddenIcon = newIcon(iconPollHidden, 12, "poll-subtitle-icon")
	p.hiddenLabel = gtk.NewLabel(i18n.T("Names hidden"))
	p.separator = gtk.NewLabel("·")
	subtitleRow := gtk.NewBox(gtk.OrientationHorizontal, 4)
	subtitleRow.AddCSSClass("poll-subtitle")
	subtitleRow.Append(p.singleIcon)
	subtitleRow.Append(p.multiIcon)
	subtitleRow.Append(p.subtitle)
	subtitleRow.Append(p.separator)
	subtitleRow.Append(p.hiddenIcon)
	subtitleRow.Append(p.hiddenLabel)
	p.endLabel = gtk.NewLabel("")
	p.endLabel.SetXAlign(0)
	p.endRow = gtk.NewBox(gtk.OrientationHorizontal, 4)
	p.endRow.AddCSSClass("poll-end-status")
	p.endRow.Append(newIcon(iconPollSchedule, 12, "poll-end-icon"))
	p.endRow.Append(p.endLabel)

	p.options = gtk.NewBox(gtk.OrientationVertical, 0)
	p.options.AddCSSClass("poll-options")

	p.errLabel = gtk.NewLabel("")
	p.errLabel.AddCSSClass("poll-error")
	p.errLabel.SetXAlign(0)
	p.errLabel.SetWrap(true)
	p.errLabel.SetWrapMode(pango.WrapWordChar)
	p.errLabel.SetVisible(false)

	p.meta = gtk.NewBox(gtk.OrientationHorizontal, 0)
	p.meta.AddCSSClass("poll-meta")
	p.meta.SetHAlign(gtk.AlignEnd)

	p.viewBtn = gtk.NewButtonWithLabel(i18n.T("View votes"))
	p.viewBtn.AddCSSClass("poll-view-votes")
	p.viewBtn.ConnectClicked(func() {
		if p.bound {
			openPollVotes(p.h, p.chat, p.msg.ID)
		}
	})

	p.root = gtk.NewBox(gtk.OrientationVertical, 0)
	p.root.AddCSSClass("poll-card")
	p.root.Append(p.question)
	p.root.Append(subtitleRow)
	p.root.Append(p.endRow)
	p.root.Append(p.options)
	p.moreOpts = gtk.NewLabel("")
	p.moreOpts.AddCSSClass("poll-more-options")
	p.moreOpts.SetXAlign(0)
	p.moreOpts.SetVisible(false)
	p.root.Append(p.moreOpts)
	p.root.Append(p.errLabel)
	p.root.Append(p.meta)
	p.root.Append(p.viewBtn)
	return p
}

func (p *pollPart) Root() gtk.Widgetter { return p.root }

func (p *pollPart) sameBinding(prev, next BubbleBinding) bool {
	return prev.Host == next.Host &&
		prev.Chat.ID == next.Chat.ID &&
		prev.Msg.ID == next.Msg.ID &&
		prev.Msg.ChatID == next.Msg.ChatID &&
		prev.Msg.Kind == next.Msg.Kind &&
		prev.Msg.Deleted == next.Msg.Deleted &&
		prev.Msg.Poll != nil && prev.Msg.Poll == next.Msg.Poll
}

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

func (p *pollPart) pictureChanged(jid string) {
	for _, r := range p.rows {
		for _, a := range r.avs {
			a.pictureChanged(jid)
		}
	}
}

// Unbind drops the message (row recycled or message changed). Votes in
// flight stay in the per-account state.
func (p *pollPart) Unbind() {
	if p.cancelEnd != nil {
		p.cancelEnd()
		p.cancelEnd = nil
	}
	if p.h != nil && p.bound {
		delete(pollStateOf(p.h).parts, p)
	}
	p.bound, p.chat, p.msg, p.shown = false, model.Chat{}, model.Message{}, nil
	p.rendered, p.lastPoll, p.lastTally = false, model.Poll{}, view.PollTally{}
	p.lastSending, p.lastEnded, p.lastEndStatus, p.lastErr, p.lastResults = false, false, "", "", false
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
	tally := view.TallyPoll(poll)
	now := time.Now()
	ended := !poll.EndTime.IsZero() && !poll.EndTime.After(now)
	var endStatus string
	if !poll.EndTime.IsZero() {
		endStatus = pollEndStatus(poll.EndTime, now)
	}
	msg := st.errs[p.key()]
	results := pollHasResults(p.h, p.msg)
	if p.rendered &&
		pollMetaSame(p.lastPoll, poll) &&
		slices.Equal(p.shown, sel) &&
		pollTallyEqual(p.lastTally, tally) &&
		p.lastSending == sending &&
		p.lastEnded == ended &&
		p.lastEndStatus == endStatus &&
		p.lastErr == msg &&
		p.lastResults == results {
		// Cache hit: nothing visible changed, but the end timer must be
		// re-armed or the expiry flip ("Poll ended", option sensitivity)
		// would never fire after the first wake.
		if !ended && !poll.EndTime.IsZero() {
			if p.cancelEnd != nil {
				p.cancelEnd()
				p.cancelEnd = nil
			}
			if remaining := poll.EndTime.Sub(now); remaining > 0 {
				wait := min(remaining, 24*time.Hour)
				if remaining > time.Hour {
					wait = min(remaining-time.Hour, 24*time.Hour)
				}
				p.cancelEnd = afterMain(wait, p.render)
			}
		}
		return
	}
	p.rendered = true
	p.lastPoll = poll
	p.lastTally = tally
	p.lastSending = sending
	p.lastEnded = ended
	p.lastEndStatus = endStatus
	p.lastErr = msg
	p.lastResults = results
	p.shown = slices.Clone(sel)
	multi := poll.SelectableCount != 1

	p.question.SetText(poll.Question)
	subtitle := view.PollSubtitle(poll.SelectableCount)
	p.subtitle.SetText(subtitle)
	p.singleIcon.SetVisible(!multi)
	p.multiIcon.SetVisible(multi)
	p.separator.SetVisible(poll.HideVoterNames)
	p.hiddenIcon.SetVisible(poll.HideVoterNames)
	p.hiddenLabel.SetVisible(poll.HideVoterNames)
	if p.cancelEnd != nil {
		p.cancelEnd()
		p.cancelEnd = nil
	}
	p.endRow.SetVisible(!poll.EndTime.IsZero())
	setClass(&p.endRow.Widget, "ended", ended)
	if !poll.EndTime.IsZero() {
		p.endLabel.SetText(endStatus)
		if remaining := poll.EndTime.Sub(now); remaining > 0 {
			wait := min(remaining, 24*time.Hour)
			if remaining > time.Hour {
				wait = min(remaining-time.Hour, 24*time.Hour)
			}
			p.cancelEnd = afterMain(wait, p.render)
		}
	}
	shown := min(len(poll.Options), pollMaxShownOptions) // a remote poll may have more than WhatsApp allows
	for len(p.rows) < shown {
		p.rows = append(p.rows, p.newOptionRow(len(p.rows)))
	}
	for i, r := range p.rows {
		gtk.BaseWidget(r.btn).SetVisible(i < shown)
		if i >= shown {
			continue
		}
		p.renderOption(r, poll.Options[i], slices.Contains(sel, i), tally, i)
		r.btn.SetSensitive(!sending && !ended)
	}
	more := len(poll.Options) - shown
	p.moreOpts.SetText(fmt.Sprintf(i18n.N("%d more option", "%d more options", more), more))
	p.moreOpts.SetVisible(more > 0)
	p.errLabel.SetText(msg)
	p.errLabel.SetVisible(msg != "")
	// The "View votes" message action's rule (pollHasResults).
	p.viewBtn.SetSensitive(results)
	if results {
		p.viewBtn.SetTooltipText("")
	} else {
		p.viewBtn.SetTooltipText(i18n.T("No votes yet"))
	}
}

func pollMetaSame(a, b model.Poll) bool {
	return a.Question == b.Question &&
		a.SelectableCount == b.SelectableCount &&
		a.HideVoterNames == b.HideVoterNames &&
		a.EndTime.Equal(b.EndTime) &&
		slices.Equal(a.Options, b.Options)
}

func pollTallyEqual(a, b view.PollTally) bool {
	if a.Total != b.Total || !slices.Equal(a.Counts, b.Counts) || !slices.Equal(a.Percent, b.Percent) || !slices.Equal(a.Winners, b.Winners) || len(a.Voters) != len(b.Voters) {
		return false
	}
	for i := range a.Voters {
		if len(a.Voters[i]) != len(b.Voters[i]) {
			return false
		}
		for j := range a.Voters[i] {
			// Options and At are part of the vote: a re-vote with the same
			// voter/FromMe but a different selection or time must re-render
			// (renderOption shows the avatars and the count from these).
			if a.Voters[i][j].VoterID != b.Voters[i][j].VoterID || a.Voters[i][j].FromMe != b.Voters[i][j].FromMe || !slices.Equal(a.Voters[i][j].Options, b.Voters[i][j].Options) || !a.Voters[i][j].At.Equal(b.Voters[i][j].At) {
				return false
			}
		}
	}
	return true
}

func pollEndStatus(end, now time.Time) string {
	remaining := end.Sub(now)
	if remaining <= 0 {
		return i18n.T("Poll ended")
	}
	if remaining <= time.Hour {
		return i18n.T("Ends in less than 1h")
	}
	return i18n.T("Ends on ") + view.Date(end.Local()) + ", " + view.Clock(end.Local())
}

func (p *pollPart) renderOption(r *pollOptionRow, text string, checked bool, tally view.PollTally, i int) {
	r.label.SetText(text)
	setClass(gtk.BaseWidget(r.btn), "selected", checked)
	setClass(gtk.BaseWidget(r.indicator), "checked", checked)
	r.check.SetVisible(checked)

	results := tally.Total > 0
	voters := tally.Voters[i]
	if !results || p.msg.Poll.HideVoterNames {
		voters = nil
	}
	shown := min(len(voters), pollMaxVoterAvatars)
	for len(r.avs) < shown {
		a := newSizedSenderAvatar(p.h.Context(), pollVoterAvatarSize)
		a.root.AddCSSClass("poll-voter-avatar")
		r.avatars.Append(a.root)
		r.avs = append(r.avs, a)
	}
	for j, a := range r.avs {
		a.root.SetVisible(j < shown)
		if j < shown {
			name := pollVoterName(p.h, voters[j])
			a.setLabel(name)
			if voters[j].FromMe {
				name = ""
			}
			a.set(voters[j].VoterID, name)
		} else {
			a.set("", "")
		}
	}
	r.avatars.SetVisible(shown > 0)
	more := len(voters) - shown
	r.more.SetText("+" + strconv.Itoa(more))
	r.more.SetVisible(more > 0)
	count := tally.Counts[i]
	r.count.SetText(strconv.Itoa(count))
	r.bar.SetFraction(float64(tally.Percent[i]) / 100)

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
	r.check = newIcon(iconPollCheck, 14, "poll-check")
	r.indicator.SetHExpand(false)
	r.indicator.Append(r.check)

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

	top := gtk.NewBox(gtk.OrientationHorizontal, 6)
	r.indicator.SetMarginEnd(5)
	top.Append(r.indicator)
	top.Append(r.label)
	top.Append(r.avatars)
	top.Append(r.more)
	top.Append(r.count)

	r.bar = gtk.NewProgressBar()
	r.bar.AddCSSClass("poll-bar")
	r.bar.SetMarginStart(29) // align the track with the option text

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
	if !p.msg.Poll.EndTime.IsZero() && !p.msg.Poll.EndTime.After(time.Now()) {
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
	case isOffline(err):
		return i18n.T("You're offline")
	}
	return i18n.T("Couldn't send your vote")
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

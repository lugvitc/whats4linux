package gtkui

import (
	"context"
	"errors"
	"slices"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Poll registrations (plan M6 Appendix A): the "poll" bubble part, the
// "poll-results" message action, the "poll" attach item, the
// EventMessageUpdate "poll-refresh" handler and the "poll-dialog" /
// "poll-votes" screenshot actions.

// Fixture IDs of the --fake m6 scenario the screenshot actions use
// (fake.M6GroupID, fake.M6MsgPollSingle; the UI does not import the fake).
const (
	pollShotGroupID = "120363025550060001@g.us"
	pollShotPollID  = "m6-poll-single"
)

// iconPollAttach is the attach menu's poll icon (Material "poll"; React's
// menu entry reads "📊 Poll").
var iconPollAttach = "M19 3H5c-1.1 0-2 .9-2 2v14c0 1.1.9 2 2 2h14c1.1 0 2-.9 2-2V5c0-1.1-.9-2-2-2zM9 17H7v-7h2v7zm4 0h-2V7h2v10zm4 0h-2v-4h2v4z"

func init() { registerPollExtensions() }

// registerPollExtensions registers every poll extension (init; tests call
// it after isolateExtensions).
func registerPollExtensions() {
	registerBubblePart(BubblePartSpec{
		ID: "poll", Slot: SlotContent, Kinds: []model.MessageKind{model.KindPoll},
		Caption: CaptionHidden, UsesNames: true, New: newPollPart, // voter initials use resolved names
	})
	registerMessageAction(MessageAction{
		ID: "poll-results", Label: "View votes", Order: 60,
		Visible:  func(a MessageActionCtx) bool { return pollHasResults(a.Host, a.Msg) },
		Activate: func(a MessageActionCtx) { openPollVotes(a.Host, a.Chat, a.Msg.ID) },
	})
	registerEventHandler(model.EventMessageUpdate, "poll-refresh", refreshPoll)
	registerEventHandler(model.EventLoggedOut, "poll-reset", pollReset)
	registerAttachMenuItem(AttachMenuItem{
		ID: "poll", Label: "Poll", Icon: iconPollAttach, Order: 30,
		Visible:  pollAttachVisible,
		Activate: func(h *Host, chatID string) { openPollDialog(h, pollChatFor(h, chatID)) },
	})
	registerScreenshotAction("poll-dialog", pollShotDialog)
	registerScreenshotAction("poll-votes", pollShotVotes)
}

// pollResultsVisible: "View votes" shows on polls we voted on or that
// have any vote.
func pollResultsVisible(m model.Message) bool {
	if m.Kind != model.KindPoll || m.Poll == nil {
		return false
	}
	return len(view.MyPollChoice(*m.Poll)) > 0 || pollAnyVote(*m.Poll)
}

func pollAnyVote(p model.Poll) bool {
	return slices.ContainsFunc(p.Votes, func(v model.PollVote) bool { return len(v.Options) > 0 })
}

// pollAttachVisible: the poll entry shows when the backend sends polls
// and the chat is not a channel or a broadcast list.
func pollAttachVisible(h *Host, chatID string) bool {
	if _, ok := h.Backend().(model.PollService); !ok {
		return false
	}
	switch pollChatFor(h, chatID).Kind {
	case model.ChatNewsletter, model.ChatBroadcast:
		return false
	}
	return true
}

// pollChatFor is the open chat when it is chatID, else a chat built from
// the JID.
func pollChatFor(h *Host, chatID string) model.Chat {
	if c, ok := h.OpenChat(); ok && c.ID == chatID {
		return c
	}
	return model.Chat{ID: chatID, Kind: chatKindOf(chatID)}
}

// refreshPoll re-reads polls whose votes changed. Edits (and the fake's
// votes) carry the message, which the timeline applies itself; it is the
// newest state, so reads started before it are dropped and only an open
// votes panel of it needs the new poll. An aux-only update (no Message)
// of a loaded poll, or of the poll in the open panel, is read with
// PollService.PollDetails off the main thread (pollRequestDetails), then
// the row and the panel are refreshed.
func refreshPoll(h *Host, ev model.Event) {
	if ev.Type != model.EventMessageUpdate {
		return
	}
	st := pollStateOf(h)
	if m := ev.Message; m != nil {
		if m.Poll != nil {
			st.reads.supersede(pollKey(m.ChatID, m.ID))
			if v := st.votes; v != nil && v.chat.ID == m.ChatID && v.msgID == m.ID {
				v.setPoll(*m.Poll)
			}
		}
		return
	}
	var panelChat, panelMsg string
	if st.votes != nil {
		panelChat, panelMsg = st.votes.chat.ID, st.votes.msgID
	}
	for _, id := range pollRefreshIDs(ev, h.Message, panelChat, panelMsg) {
		pollRequestDetails(h, ev.ChatID, id)
	}
}

// pollRequestDetails reads poll id of chatID off the main thread and
// applies it (pollDetailsDone). One read per poll is in flight at a time;
// a request meanwhile re-reads once after it. A result older than the
// last applied state is dropped. Without PollService nothing is read.
func pollRequestDetails(h *Host, chatID, id string) {
	ps, ok := h.Backend().(model.PollService)
	if !ok {
		return
	}
	st := pollStateOf(h)
	key := pollKey(chatID, id)
	seq, start := st.reads.start(key)
	if !start {
		return // coalesced into the read in flight
	}
	c := h.Context()
	go func() {
		ctx, cancel := context.WithTimeout(c.Ctx, pollDetailsTimeout)
		defer cancel()
		p, err := ps.PollDetails(ctx, chatID, id)
		c.Post(func() { pollDetailsDone(h, st, chatID, id, seq, p, err) })
	}()
}

// pollDetailsDone applies a finished read (unless a newer state was
// applied meanwhile, or the account changed) and starts the re-read a
// request asked for while it ran.
func pollDetailsDone(h *Host, st *pollState, chatID, id string, seq uint64, p model.Poll, err error) {
	if pollStateOf(h) != st {
		return // logged out meanwhile
	}
	key := pollKey(chatID, id)
	apply, again := st.reads.finish(key, seq, err == nil)
	if apply {
		pollApplyDetails(h, chatID, id, p)
	}
	if v := st.votes; v != nil && v.chat.ID == chatID && v.msgID == id {
		v.detailsDone(err)
	}
	if again {
		pollRequestDetails(h, chatID, id)
	}
}

// pollApplyDetails shows a re-read poll in its row and an open panel.
func pollApplyDetails(h *Host, chatID, id string, p model.Poll) {
	h.UpdateMessage(chatID, id, func(m model.Message) model.Message {
		pp := p
		m.Poll = &pp
		return m
	})
	st := pollStateOf(h)
	if v := st.votes; v != nil && v.chat.ID == chatID && v.msgID == id {
		v.setPoll(p)
	}
	refreshPollParts(st, pollKey(chatID, id))
}

// pollReads sequences PollDetails reads per poll key: every read and
// every state applied from elsewhere (an update carrying the message)
// takes the next number, so a result is applied only when it is newer
// than what is shown. Main thread only.
type pollReads struct{ m map[string]*pollRead }

type pollRead struct {
	seq      uint64 // last number handed out
	applied  uint64 // number of the state shown
	inflight uint64 // number of the read in flight; 0 = none
	again    bool   // requested while in flight: read once more after it
}

func (r *pollReads) get(key string) *pollRead {
	if r.m == nil {
		r.m = map[string]*pollRead{}
	}
	pr := r.m[key]
	if pr == nil {
		pr = &pollRead{}
		r.m[key] = pr
	}
	return pr
}

// start begins a read of key: its number and true, or false when one is
// in flight (it is then re-read once after that one).
func (r *pollReads) start(key string) (uint64, bool) {
	pr := r.get(key)
	if pr.inflight != 0 {
		pr.again = true
		return 0, false
	}
	pr.seq++
	pr.inflight = pr.seq
	return pr.seq, true
}

// finish ends read seq of key: apply reports whether its result (ok =
// read without error) is newer than the shown state; again whether to
// read once more. A finish for a read that is not in flight changes
// nothing but the applied check.
func (r *pollReads) finish(key string, seq uint64, ok bool) (apply, again bool) {
	pr := r.get(key)
	if pr.inflight != 0 && seq == pr.inflight {
		pr.inflight = 0
		again, pr.again = pr.again, false
	}
	if ok && seq > pr.applied {
		pr.applied = seq
		apply = true
	}
	return apply, again
}

// supersede records that a newer state of key was applied from
// elsewhere: reads started before now are stale.
func (r *pollReads) supersede(key string) {
	pr := r.get(key)
	pr.seq++
	pr.applied = pr.seq
}

// pollRefreshIDs returns the polls of an aux-only EventMessageUpdate to
// re-read: loaded KindPoll messages, plus the open panel's poll; none when
// the event carries its Message. Order kept, duplicates dropped.
func pollRefreshIDs(ev model.Event, loaded func(chatID, id string) (model.Message, bool), panelChat, panelMsg string) []string {
	if ev.Message != nil || ev.ChatID == "" {
		return nil
	}
	var out []string
	for _, id := range ev.MessageIDs {
		if id == "" || slices.Contains(out, id) {
			continue
		}
		if ev.ChatID == panelChat && id == panelMsg {
			out = append(out, id)
			continue
		}
		if m, ok := loaded(ev.ChatID, id); ok && m.Kind == model.KindPoll {
			out = append(out, id)
		}
	}
	return out
}

// pollReset closes the create-poll dialog on logout (the votes panel
// closes by itself).
func pollReset(h *Host, _ model.Event) {
	if st := pollStateOf(h); st.dialog != nil {
		st.dialog()
	}
}

// pollShotDialog (--show poll-dialog) opens the dialog over the m6 group
// with a question and three options filled in.
func pollShotDialog(h *Host, done func(error)) {
	h.SelectChat(pollShotGroupID)
	d := pollOpenDialog(h, pollChatFor(h, pollShotGroupID))
	if d == nil {
		done(errors.New("the poll dialog did not open"))
		return
	}
	d.question.SetText("Dinner on Saturday?")
	d.opts[0].entry.SetText("Pizza 🍕")
	d.opts[1].entry.SetText("Sushi 🍣")
	d.addOption(false)
	d.opts[2].entry.SetText("Tacos 🌮")
	d.multiple.SetActive(true)
	d.question.GrabFocus()
	done(nil)
}

// pollShotVotes (--show poll-votes) opens the votes panel of the m6
// single-choice poll.
func pollShotVotes(h *Host, done func(error)) {
	h.SelectChat(pollShotGroupID)
	chat := pollChatFor(h, pollShotGroupID)
	if pollOpenVotes(h, chat, pollShotPollID, func() { done(nil) }) == nil {
		done(errors.New("the votes panel did not open"))
	}
}

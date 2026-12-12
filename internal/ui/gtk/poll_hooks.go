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
		Caption: CaptionHidden, New: newPollPart,
	})
	registerMessageAction(MessageAction{
		ID: "poll-results", Label: "View votes", Order: 60,
		Visible:  func(a MessageActionCtx) bool { return pollResultsVisible(a.Msg) },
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
// votes) carry the message, which the timeline applies itself; only an
// open votes panel of it needs the new poll. An aux-only update (no
// Message) of a loaded poll, or of the poll in the open panel, is read
// with PollService.PollDetails off the main thread, then the row and the
// panel are refreshed.
func refreshPoll(h *Host, ev model.Event) {
	if ev.Type != model.EventMessageUpdate {
		return
	}
	st := pollStateOf(h)
	if m := ev.Message; m != nil {
		if m.Poll != nil && st.votes != nil && st.votes.chat.ID == m.ChatID && st.votes.msgID == m.ID {
			st.votes.setPoll(*m.Poll)
		}
		return
	}
	var panelChat, panelMsg string
	if st.votes != nil {
		panelChat, panelMsg = st.votes.chat.ID, st.votes.msgID
	}
	ids := pollRefreshIDs(ev, h.Message, panelChat, panelMsg)
	ps, ok := h.Backend().(model.PollService)
	if len(ids) == 0 || !ok {
		return
	}
	c, chatID := h.Context(), ev.ChatID
	for _, id := range ids {
		go func() {
			ctx, cancel := context.WithTimeout(c.Ctx, pollDetailsTimeout)
			defer cancel()
			p, err := ps.PollDetails(ctx, chatID, id)
			if err != nil {
				return
			}
			c.Post(func() { pollApplyDetails(h, chatID, id, p) })
		}()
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

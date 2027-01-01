package gtkui

// Group call helpers: who is in the call, in which order and in which words.
// Pure functions.

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// callTilesMax is how many people's pictures the card shows.
const callTilesMax = 4

// callVoiceChat reports whether c is the voice chat of a group.
func callVoiceChat(c model.Call) bool { return c.Group != nil && c.Group.VoiceChat }

// callIncomingTitle is what rings: "Incoming voice call" and so on.
func callIncomingTitle(c model.Call) string {
	group, video := c.Group != nil, c.Video
	switch {
	case callVoiceChat(c):
		return i18n.T("Voice chat invitation")
	case group && video:
		return i18n.T("Incoming group video call")
	case group:
		return i18n.T("Incoming group call")
	case video:
		return i18n.T("Incoming video call")
	}
	return i18n.T("Incoming voice call")
}

// callGroupStatus is the card's status line while a group call rings here or
// runs ("" otherwise: as in any call).
func callGroupStatus(c model.Call) string {
	switch {
	case c.Group == nil:
	case callRinging(c) && c.Group.VoiceChat && c.Group.Caller != "":
		return i18n.Tf("%s invites you to the voice chat", c.Group.Caller)
	case callRinging(c) && c.Group.JID != "" && c.Group.Caller != "":
		if c.Video {
			return i18n.Tf("Group video call from %s", c.Group.Caller)
		}
		return i18n.Tf("Group call from %s", c.Group.Caller)
	case callRinging(c):
		return callIncomingTitle(c)
	case c.Group.VoiceChat && (c.State == model.CallStateCalling || c.State == model.CallStateRinging):
		if c.Group.Open { // the call itself begins with the first who joins
			return i18n.T("Waiting for others")
		}
		return i18n.T("Starting the voice chat")
	case c.State == model.CallStateActive:
		if n := c.Group.Joined(); n > 0 && c.Group.VoiceChat {
			return i18n.Tf("%d in the voice chat", n+1)
		} else if n > 0 {
			return i18n.Tf("%d in the call", n+1) // and we
		}
		return i18n.T("Waiting for others")
	}
	return ""
}

// callWithOthers names a call among hand-picked people, who have no group to
// name it after: "Ana and 2 others", name being whoever called.
func callWithOthers(c model.Call, name string) string {
	n := 0
	for _, p := range c.Group.People {
		caller := callSameUser(p.JID, c.PeerJID) || callSameUser(p.ID, c.PeerJID)
		if p.State != model.CallPersonLeft && !caller {
			n++
		}
	}
	if n == 0 {
		return name
	}
	return fmt.Sprintf(i18n.N("%s and %d other", "%s and %d others", n), name, n)
}

// callNameOf is the name that find has for c's chat, else for its peer. A group
// is not named after who called.
func callNameOf(c model.Call, find func(jid string) string) string {
	jids := []string{c.ChatJID, c.PeerJID}
	if c.Group != nil && c.Group.JID != "" {
		jids = jids[:1]
	}
	for _, jid := range jids {
		if jid == "" {
			continue
		}
		if n := find(jid); n != "" {
			return n
		}
	}
	return ""
}

// callPersonName is p's name, else their number.
func callPersonName(p model.CallPerson) string {
	if p.Guest {
		return callGuestName(p)
	}
	return callDisplayName(model.Call{Name: p.Name, PeerJID: p.JID}, "")
}

func callPersonState(p model.CallPerson) string {
	switch {
	case p.State == model.CallPersonRinging:
		return i18n.T("Ringing…")
	case p.State != model.CallPersonJoined:
		return i18n.T("Not in the call")
	case p.VideoError:
		return i18n.T("Can't show their video")
	case p.Video:
		return i18n.T("Camera on")
	}
	return i18n.T("In the call")
}

// callPeopleSorted lists who is in the call, raised hands first, then who is
// called, then who left, each by name: the server's order changes with every
// update.
func callPeopleSorted(g *model.CallGroup) []model.CallPerson {
	if g == nil {
		return nil
	}
	rank := map[string]int{model.CallPersonJoined: 0, model.CallPersonRinging: 1}
	of := func(p model.CallPerson) int {
		if p.HandRaised && p.State == model.CallPersonJoined {
			return -1
		}
		if r, ok := rank[p.State]; ok {
			return r
		}
		return 2
	}
	out := slices.Clone(g.People)
	slices.SortFunc(out, func(a, b model.CallPerson) int {
		if (a.Name == "") != (b.Name == "") && of(a) == of(b) {
			return cmp.Compare(b.Name, a.Name) // numbers last
		}
		return cmp.Or(cmp.Compare(of(a), of(b)), view.CompareNames(callPersonName(a), callPersonName(b)), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// callPeopleLine sums up who is in the call and who is called.
func callPeopleLine(g *model.CallGroup) string {
	var in, ringing []string
	for _, p := range callPeopleSorted(g) {
		switch p.State {
		case model.CallPersonJoined:
			in = append(in, callHandMark(p)+callPersonName(p))
		case model.CallPersonRinging:
			ringing = append(ringing, callPersonName(p))
		}
	}
	calls := ""
	if len(ringing) > 0 {
		calls = i18n.Tf("Ringing: %s", strings.Join(ringing, ", "))
	}
	if s := joinNonEmpty(" · ", strings.Join(in, ", "), calls); s != "" {
		return s
	}
	if g != nil && g.VoiceChat {
		return i18n.T("Others can join at any time")
	}
	return i18n.T("Nobody else is in the call")
}

// callTileIDs is whose pictures to show, callTilesMax at most: those shown
// before (prev) stay where they are, and who cannot be shown gives way to who
// can.
func callTileIDs(prev []string, g *model.CallGroup) []string {
	var on []model.CallPerson
	for _, p := range callPeopleSorted(g) {
		if p.State == model.CallPersonJoined && p.Video && !p.VideoWaits {
			on = append(on, p)
		}
	}
	keep := slices.Clone(on)
	if len(keep) > callTilesMax {
		slices.SortStableFunc(keep, func(a, b model.CallPerson) int {
			rank := func(p model.CallPerson) int {
				switch {
				case p.VideoError:
					return 2
				case slices.Contains(prev, p.ID):
					return 0
				}
				return 1
			}
			return cmp.Compare(rank(a), rank(b))
		})
		keep = keep[:callTilesMax]
	}
	var out []string
	in := func(id string) bool {
		return slices.ContainsFunc(keep, func(p model.CallPerson) bool { return p.ID == id })
	}
	for _, id := range prev {
		if in(id) {
			out = append(out, id)
		}
	}
	for _, p := range on {
		if in(p.ID) && !slices.Contains(out, p.ID) {
			out = append(out, p.ID)
		}
	}
	return out
}

// callPeopleNews says who joined or left since was (nothing without one).
func callPeopleNews(was, now *model.CallGroup) []string {
	if was == nil {
		return nil
	}
	before := map[string]string{}
	for _, p := range was.People {
		before[p.ID] = p.State
	}
	var joined, left []string
	for _, p := range callPeopleSorted(now) {
		switch in := before[p.ID] == model.CallPersonJoined; {
		case !in && p.State == model.CallPersonJoined:
			joined = append(joined, i18n.Tf("%s joined the call", callPersonName(p)))
		case in && p.State != model.CallPersonJoined:
			left = append(left, i18n.Tf("%s left the call", callPersonName(p)))
		}
	}
	return append(joined, left...)
}

// callNoticeText is the notification about a call that rings on the phone only,
// or about somebody's voice chat, which we may be able to join here.
func callNoticeText(n model.CallNotice, join bool) (title, body string) {
	caller := n.Caller
	if caller == n.Name {
		caller = ""
	}
	if n.VoiceChat {
		where := i18n.T("Join on your phone")
		if join {
			where = ""
		}
		return i18n.T("Voice chat started"), joinNonEmpty(" · ", n.Name, caller, where)
	}
	return callIncomingTitle(model.Call{Group: &model.CallGroup{}, Video: n.Video}), joinNonEmpty(" · ", n.Name, caller, i18n.T("Answer on your phone"))
}

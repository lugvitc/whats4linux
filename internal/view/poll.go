package view

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Poll derivations for the poll card and the votes panel (React
// PollCard.tsx, PollVotesSidebar.tsx, PollDialog.tsx).

// PollTally is what a poll's votes add up to.
type PollTally struct {
	Counts  []int              // per option: valid votes (≥ 1 option) naming it
	Total   int                // voters with ≥ 1 option
	Percent []int              // round(100*count/Total); all 0 when Total == 0
	Voters  [][]model.PollVote // per option, ordered by (At, VoterID)
	Winners []bool             // count == max && max > 0
}

// TallyPoll counts p's votes. A withdrawn vote (no options) counts for
// nothing; a vote naming an unknown option is ignored for that option (it
// still counts towards Total when it names at least one option, like
// React's validVotes). A voter listed twice counts once (the latest vote,
// by At); an option named twice in one vote counts once. p is not mutated.
func TallyPoll(p model.Poll) PollTally {
	n := len(p.Options)
	t := PollTally{
		Counts:  make([]int, n),
		Percent: make([]int, n),
		Voters:  make([][]model.PollVote, n),
		Winners: make([]bool, n),
	}
	index := make(map[string]int, n)
	for i, o := range p.Options {
		if _, dup := index[o]; !dup {
			index[o] = i
		}
	}
	for _, v := range latestVotes(p.Votes) {
		if len(v.Options) == 0 {
			continue
		}
		t.Total++
		seen := map[int]bool{}
		for _, o := range v.Options {
			i, ok := index[o]
			if !ok || seen[i] {
				continue
			}
			seen[i] = true
			t.Counts[i]++
			t.Voters[i] = append(t.Voters[i], v)
		}
	}
	top := 0
	for _, c := range t.Counts {
		top = max(top, c)
	}
	for i, c := range t.Counts {
		if t.Total > 0 {
			t.Percent[i] = (200*c + t.Total) / (2 * t.Total) // round half up
		}
		t.Winners[i] = top > 0 && c == top
	}
	return t
}

// latestVotes returns votes with one entry per voter (the latest by At;
// a tie keeps the later one), ordered by (At, VoterID). votes is not
// mutated.
func latestVotes(votes []model.PollVote) []model.PollVote {
	byVoter := make(map[string]int, len(votes))
	out := make([]model.PollVote, 0, len(votes))
	for _, v := range votes {
		if i, ok := byVoter[v.VoterID]; ok {
			if !v.At.Before(out[i].At) {
				out[i] = v
			}
			continue
		}
		byVoter[v.VoterID] = len(out)
		out = append(out, v)
	}
	slices.SortStableFunc(out, func(a, b model.PollVote) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		return cmp.Compare(a.VoterID, b.VoterID)
	})
	return out
}

// MyPollChoice returns the option indexes of our (FromMe) vote, ascending
// and without duplicates; nil when we have not voted (or withdrew).
func MyPollChoice(p model.Poll) []int {
	var mine *model.PollVote
	for i := range p.Votes {
		if v := &p.Votes[i]; v.FromMe && (mine == nil || !v.At.Before(mine.At)) {
			mine = v
		}
	}
	if mine == nil {
		return nil
	}
	var out []int
	for _, o := range mine.Options {
		if i := slices.Index(p.Options, o); i >= 0 && !slices.Contains(out, i) {
			out = append(out, i)
		}
	}
	slices.Sort(out)
	return out
}

// NextPollSelection applies React's toggleOption: single choice
// (selectable == 1) toggles between {i} and {}; multi adds/removes;
// adding beyond selectable (> 1) → ok=false. A negative clicked → ok=false
// (the caller bounds it by the option count). The result is ascending and
// current is not mutated; an empty selection (a withdrawn vote) is nil.
func NextPollSelection(selectable int, current []int, clicked int) (next []int, ok bool) {
	if clicked < 0 {
		return nil, false
	}
	has := slices.Contains(current, clicked)
	if selectable == 1 {
		if has {
			return nil, true
		}
		return []int{clicked}, true
	}
	if has {
		next = slices.DeleteFunc(slices.Clone(current), func(i int) bool { return i == clicked })
	} else {
		if selectable > 1 && len(current) >= selectable {
			return nil, false
		}
		next = append(slices.Clone(current), clicked)
	}
	if len(next) == 0 {
		return nil, true
	}
	slices.Sort(next)
	return slices.Compact(next), true
}

// PollOrderByCount returns the option indexes ordered by count, highest
// first; equal counts keep option order.
func PollOrderByCount(counts []int) []int {
	order := make([]int, len(counts))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(counts[b], counts[a]) })
	return order
}

// PollSubtitle is the hint under a poll's question.
func PollSubtitle(selectable int) string {
	if selectable == 1 {
		return i18n.T("Select one")
	}
	return i18n.T("Select one or more")
}

// PollVotesSummary is the votes panel's summary line: "N of M members
// voted" when the member count is known, else "N votes" when anyone voted,
// else "".
func PollVotesSummary(total, members int) string {
	switch {
	case members > 0:
		return i18n.Tf("%d of %d members voted", total, members)
	case total > 0:
		return PollVoteCount(total)
	}
	return ""
}

// PollVoteCount is "1 vote" / "N votes".
func PollVoteCount(n int) string {
	return fmt.Sprintf(i18n.N("%d vote", "%d votes", n), n)
}

// VoteTimeLabel labels when a vote was cast: "Today at 3:04 pm",
// "Yesterday at 3:04 pm", else "2/1/2006 3:04 pm" (React formatVoteTime;
// the time of day is Clock, the date Date). The day is compared in at's
// location (callers pass local times); the zero time yields "".
func VoteTimeLabel(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	clock := Clock(at)
	switch daysAgo(at, now) {
	case 0:
		return i18n.Tf("Today at %s", clock)
	case 1:
		return i18n.Tf("Yesterday at %s", clock)
	}
	return Date(at) + " " + clock
}

// PollDraft builds the poll to send from the dialog fields: trims, drops
// empty options, SelectableCount 0 when multiple else 1, then
// NewPoll.Validate (its error wraps model.ErrInvalid). The returned poll
// is the trimmed one even when it is invalid.
func PollDraft(question string, options []string, multiple bool) (model.NewPoll, error) {
	p := model.NewPoll{Question: strings.TrimSpace(question), SelectableCount: 1}
	if multiple {
		p.SelectableCount = 0
	}
	for _, o := range options {
		if o = strings.TrimSpace(o); o != "" {
			p.Options = append(p.Options, o)
		}
	}
	return p, p.Validate()
}

// PollDuplicateOptions reports whether two options are the same after
// trimming (empty options are ignored): the dialog's "Options must be
// different".
func PollDuplicateOptions(options []string) bool {
	seen := make(map[string]bool, len(options))
	for _, o := range options {
		if o = strings.TrimSpace(o); o == "" {
			continue
		}
		if seen[o] {
			return true
		}
		seen[o] = true
	}
	return false
}

package view

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

var pollT0 = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

func pv(voter string, min int, opts ...string) model.PollVote {
	return model.PollVote{VoterID: voter, Options: opts, At: pollT0.Add(time.Duration(min) * time.Minute)}
}

func TestTallyPoll(t *testing.T) {
	t.Run("no votes", func(t *testing.T) {
		tl := TallyPoll(model.Poll{Options: []string{"a", "b"}})
		if tl.Total != 0 || !slices.Equal(tl.Counts, []int{0, 0}) || !slices.Equal(tl.Percent, []int{0, 0}) ||
			slices.Contains(tl.Winners, true) || len(tl.Voters) != 2 || tl.Voters[0] != nil {
			t.Fatalf("%+v", tl)
		}
	})
	t.Run("no options", func(t *testing.T) {
		tl := TallyPoll(model.Poll{Votes: []model.PollVote{pv("x", 1, "a")}})
		if tl.Total != 1 || len(tl.Counts) != 0 {
			t.Fatalf("%+v", tl)
		}
	})
	t.Run("withdrawn and unknown", func(t *testing.T) {
		p := model.Poll{Options: []string{"a", "b", "c"}, Votes: []model.PollVote{
			pv("w", 1), // withdrawn
			pv("u", 2, "zzz"),
			pv("m", 3, "a", "zzz", "a"),
		}}
		tl := TallyPoll(p)
		if tl.Total != 2 || !slices.Equal(tl.Counts, []int{1, 0, 0}) || !slices.Equal(tl.Percent, []int{50, 0, 0}) {
			t.Fatalf("%+v", tl)
		}
		if !slices.Equal(tl.Winners, []bool{true, false, false}) || len(tl.Voters[0]) != 1 || tl.Voters[0][0].VoterID != "m" {
			t.Fatalf("%+v", tl)
		}
	})
	t.Run("ties and rounding", func(t *testing.T) {
		p := model.Poll{Options: []string{"a", "b", "c"}, Votes: []model.PollVote{
			pv("z", 5, "b"), pv("y", 1, "a"), pv("x", 1, "c"),
		}}
		tl := TallyPoll(p)
		if !slices.Equal(tl.Percent, []int{33, 33, 33}) || !slices.Equal(tl.Winners, []bool{true, true, true}) {
			t.Fatalf("%+v", tl)
		}
		p.Votes = append(p.Votes, pv("w", 9, "a"))
		tl = TallyPoll(p)
		if !slices.Equal(tl.Percent, []int{50, 25, 25}) || !slices.Equal(tl.Winners, []bool{true, false, false}) {
			t.Fatalf("%+v", tl)
		}
		// 2/3 rounds up.
		tl = TallyPoll(model.Poll{Options: []string{"a", "b"}, Votes: []model.PollVote{pv("1", 1, "a"), pv("2", 2, "a"), pv("3", 3, "b")}})
		if !slices.Equal(tl.Percent, []int{67, 33}) {
			t.Fatalf("%+v", tl.Percent)
		}
	})
	t.Run("voter order and duplicates", func(t *testing.T) {
		p := model.Poll{Options: []string{"a", "b"}, Votes: []model.PollVote{
			pv("c", 2, "a"), pv("b", 1, "a"), pv("a", 1, "a"),
			pv("d", 1, "a"), pv("d", 4, "b"), // d changed its vote
		}}
		tl := TallyPoll(p)
		var ids []string
		for _, v := range tl.Voters[0] {
			ids = append(ids, v.VoterID)
		}
		if !slices.Equal(ids, []string{"a", "b", "c"}) || tl.Total != 4 || tl.Counts[1] != 1 {
			t.Fatalf("voters %v %+v", ids, tl)
		}
		// An older duplicate does not replace a newer vote.
		p.Votes = append(p.Votes, pv("d", 0, "a"))
		if tl2 := TallyPoll(p); tl2.Counts[0] != 3 || tl2.Counts[1] != 1 {
			t.Fatalf("%+v", tl2)
		}
	})
	t.Run("input not mutated", func(t *testing.T) {
		votes := []model.PollVote{pv("b", 2, "a"), pv("a", 1, "a")}
		p := model.Poll{Options: []string{"a"}, Votes: votes}
		TallyPoll(p)
		if votes[0].VoterID != "b" {
			t.Fatal("votes reordered")
		}
	})
	t.Run("duplicate option names", func(t *testing.T) {
		tl := TallyPoll(model.Poll{Options: []string{"a", "a"}, Votes: []model.PollVote{pv("x", 1, "a")}})
		if !slices.Equal(tl.Counts, []int{1, 0}) {
			t.Fatalf("%+v", tl.Counts)
		}
	})
}

func TestMyPollChoice(t *testing.T) {
	opts := []string{"a", "b", "c"}
	me := func(min int, o ...string) model.PollVote { v := pv("me", min, o...); v.FromMe = true; return v }
	cases := []struct {
		name  string
		votes []model.PollVote
		want  []int
	}{
		{"none", nil, nil},
		{"others only", []model.PollVote{pv("x", 1, "a")}, nil},
		{"withdrawn", []model.PollVote{me(1)}, nil},
		{"multi sorted dedup unknown", []model.PollVote{me(1, "c", "a", "c", "zz")}, []int{0, 2}},
		{"latest wins", []model.PollVote{me(5, "b"), me(1, "a")}, []int{1}},
	}
	for _, c := range cases {
		if got := MyPollChoice(model.Poll{Options: opts, Votes: c.votes}); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestNextPollSelection(t *testing.T) {
	cases := []struct {
		name       string
		selectable int
		current    []int
		clicked    int
		want       []int
		ok         bool
	}{
		{"single on", 1, nil, 2, []int{2}, true},
		{"single off", 1, []int{2}, 2, nil, true},
		{"single switch", 1, []int{1}, 3, []int{3}, true},
		{"multi add", 0, []int{3}, 1, []int{1, 3}, true},
		{"multi remove", 0, []int{1, 3}, 3, []int{1}, true},
		{"multi remove last", 0, []int{1}, 1, nil, true},
		{"limit reached", 2, []int{0, 1}, 2, nil, false},
		{"limit remove ok", 2, []int{0, 1}, 1, []int{0}, true},
		{"limit add under", 2, []int{0}, 3, []int{0, 3}, true},
		{"unlimited many", 0, []int{0, 1, 2, 3, 4}, 5, []int{0, 1, 2, 3, 4, 5}, true},
		{"negative selectable unlimited", -1, []int{0, 1}, 2, []int{0, 1, 2}, true},
		{"out of range", 1, nil, -1, nil, false},
		{"duplicates compacted", 0, []int{2, 2}, 0, []int{0, 2}, true},
	}
	for _, c := range cases {
		cur := slices.Clone(c.current)
		got, ok := NextPollSelection(c.selectable, cur, c.clicked)
		if ok != c.ok || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v %v, want %v %v", c.name, got, ok, c.want, c.ok)
		}
		if !slices.Equal(cur, c.current) {
			t.Errorf("%s: current mutated to %v", c.name, cur)
		}
	}
}

func TestPollOrderByCount(t *testing.T) {
	if got := PollOrderByCount([]int{1, 3, 1, 3, 0}); !slices.Equal(got, []int{1, 3, 0, 2, 4}) {
		t.Fatal(got)
	}
	if got := PollOrderByCount(nil); len(got) != 0 {
		t.Fatal(got)
	}
	counts := []int{2, 1}
	PollOrderByCount(counts)
	if counts[0] != 2 {
		t.Fatal("mutated")
	}
}

func TestPollSubtitleAndCounts(t *testing.T) {
	if PollSubtitle(1) != "Select one" || PollSubtitle(0) != "Select one or more" || PollSubtitle(3) != "Select one or more" {
		t.Fatal("subtitle")
	}
	if PollVoteCount(1) != "1 vote" || PollVoteCount(0) != "0 votes" || PollVoteCount(12) != "12 votes" {
		t.Fatal("vote count")
	}
}

func TestPollVotesSummary(t *testing.T) {
	cases := []struct {
		total, members int
		want           string
	}{
		{3, 5, "3 of 5 members voted"},
		{0, 2, "0 of 2 members voted"},
		{1, 0, "1 vote"},
		{4, 0, "4 votes"},
		{0, 0, ""},
		{2, -1, "2 votes"},
	}
	for _, c := range cases {
		if got := PollVotesSummary(c.total, c.members); got != c.want {
			t.Errorf("%d/%d: %q", c.total, c.members, got)
		}
	}
}

func TestVoteTimeLabel(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 30, 0, 0, time.UTC)
	cases := []struct {
		at   time.Time
		want string
	}{
		{time.Time{}, ""},
		{time.Date(2026, 12, 12, 0, 5, 0, 0, time.UTC), "Today at " + hm(0, 5)},
		{time.Date(2026, 12, 11, 23, 59, 0, 0, time.UTC), "Yesterday at " + hm(23, 59)},
		{time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC), "10/12/2026 " + hm(8, 0)},
		{time.Date(2025, 1, 2, 15, 4, 0, 0, time.UTC), "2/1/2025 " + hm(15, 4)},
		{time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC), "13/12/2026 " + hm(1, 0)}, // future
	}
	for _, c := range cases {
		if got := VoteTimeLabel(c.at, now); got != c.want {
			t.Errorf("%v: %q, want %q", c.at, got, c.want)
		}
	}
	// DST: Berlin 2026-03-29 is 23 h long; yesterday is still yesterday.
	berlin := mustLoc(t, "Europe/Berlin")
	n := time.Date(2026, 3, 30, 0, 30, 0, 0, berlin)
	if got := VoteTimeLabel(time.Date(2026, 3, 29, 0, 10, 0, 0, berlin), n); got != "Yesterday at "+hm(0, 10) {
		t.Errorf("dst: %q", got)
	}
	if got := VoteTimeLabel(time.Date(2026, 3, 29, 23, 50, 0, 0, berlin), time.Date(2026, 3, 29, 23, 55, 0, 0, berlin)); got != "Today at "+hm(23, 50) {
		t.Errorf("dst today: %q", got)
	}
	// now in another zone is read in at's zone.
	if got := VoteTimeLabel(time.Date(2026, 3, 29, 23, 50, 0, 0, berlin), time.Date(2026, 3, 29, 21, 0, 0, 0, time.UTC)); got != "Today at "+hm(23, 50) {
		t.Errorf("zone: %q", got)
	}
}

func TestPollDraft(t *testing.T) {
	rep := func(s string, n int) string { return strings.Repeat(s, n) }
	opts12 := make([]string, 12)
	for i := range opts12 {
		opts12[i] = fmt.Sprintf("o%d", i)
	}
	opts13 := append(slices.Clone(opts12), "o12")
	cases := []struct {
		name     string
		q        string
		opts     []string
		multiple bool
		ok       bool
		want     model.NewPoll
	}{
		{"trim and drop empty", "  Lunch? ", []string{" a ", "", "  ", "b"}, false, true,
			model.NewPoll{Question: "Lunch?", Options: []string{"a", "b"}, SelectableCount: 1}},
		{"multiple", "q", []string{"a", "b"}, true, true, model.NewPoll{Question: "q", Options: []string{"a", "b"}}},
		{"blank question", "   ", []string{"a", "b"}, false, false, model.NewPoll{Options: []string{"a", "b"}, SelectableCount: 1}},
		{"one option", "q", []string{"a", " "}, false, false, model.NewPoll{Question: "q", Options: []string{"a"}, SelectableCount: 1}},
		{"no options", "q", nil, false, false, model.NewPoll{Question: "q", SelectableCount: 1}},
		{"12 options", "q", opts12, false, true, model.NewPoll{Question: "q", Options: opts12, SelectableCount: 1}},
		{"13 options", "q", opts13, false, false, model.NewPoll{Question: "q", Options: opts13, SelectableCount: 1}},
		{"duplicates after trim", "q", []string{"a", " a"}, false, false, model.NewPoll{Question: "q", Options: []string{"a", "a"}, SelectableCount: 1}},
		{"255 runes", rep("é", 255), []string{"a", "b"}, false, true, model.NewPoll{Question: rep("é", 255), Options: []string{"a", "b"}, SelectableCount: 1}},
		{"256 runes", rep("é", 256), []string{"a", "b"}, false, false, model.NewPoll{Question: rep("é", 256), Options: []string{"a", "b"}, SelectableCount: 1}},
		{"option 100 emoji", "q", []string{rep("🗳", 100), "b"}, false, true, model.NewPoll{Question: "q", Options: []string{rep("🗳", 100), "b"}, SelectableCount: 1}},
		{"option 101", "q", []string{rep("x", 101), "b"}, false, false, model.NewPoll{Question: "q", Options: []string{rep("x", 101), "b"}, SelectableCount: 1}},
		{"invalid utf8", "q\xff", []string{"a", "b"}, false, false, model.NewPoll{Question: "q\xff", Options: []string{"a", "b"}, SelectableCount: 1}},
		{"devanagari", "कहाँ?", []string{"गोवा", "मनाली"}, false, true, model.NewPoll{Question: "कहाँ?", Options: []string{"गोवा", "मनाली"}, SelectableCount: 1}},
	}
	for _, c := range cases {
		got, err := PollDraft(c.q, c.opts, c.multiple)
		if (err == nil) != c.ok {
			t.Errorf("%s: err %v", c.name, err)
		}
		if err != nil && !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: %v not ErrInvalid", c.name, err)
		}
		if got.Question != c.want.Question || !slices.Equal(got.Options, c.want.Options) || got.SelectableCount != c.want.SelectableCount {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	in := []string{" a "}
	PollDraft("q", in, false)
	if in[0] != " a " {
		t.Fatal("options mutated")
	}
}

func TestPollDuplicateOptions(t *testing.T) {
	cases := []struct {
		opts []string
		want bool
	}{
		{nil, false},
		{[]string{"", "", " "}, false},
		{[]string{"a", "b"}, false},
		{[]string{"a", " a "}, true},
		{[]string{"A", "a"}, false},
		{[]string{"x", "", "y", "x"}, true},
	}
	for _, c := range cases {
		if got := PollDuplicateOptions(c.opts); got != c.want {
			t.Errorf("%q: %v", c.opts, got)
		}
	}
}

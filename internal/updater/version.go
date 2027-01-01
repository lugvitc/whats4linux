package updater

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

// version is a parsed version number: "1.2.3", "1.2.3-rc.1" or a nightly
// build's "2027.01.02.130" (date and run number; older ones have no run
// number).
type version struct {
	nums []uint64
	pre  []string
}

func parseVersion(s string) (version, bool) {
	s, _, _ = strings.Cut(strings.TrimPrefix(s, "v"), "+")
	core, pre, hasPre := strings.Cut(s, "-")
	var v version
	for p := range strings.SplitSeq(core, ".") {
		n, err := strconv.ParseUint(p, 10, 32)
		if err != nil {
			return version{}, false
		}
		v.nums = append(v.nums, n)
	}
	if len(v.nums) < 2 || len(v.nums) > 4 {
		return version{}, false
	}
	if hasPre {
		if v.pre = strings.Split(pre, "."); slices.Contains(v.pre, "") {
			return version{}, false
		}
	}
	return v, true
}

// compare returns -1, 0 or 1 in the order of SemVer 2.0.0.
func (v version) compare(w version) int {
	for i := range max(len(v.nums), len(w.nums)) {
		if c := cmpAt(v.nums, w.nums, i); c != 0 {
			return c
		}
	}
	switch {
	case len(v.pre) == 0 && len(w.pre) == 0:
		return 0
	case len(v.pre) == 0:
		return 1 // 1.2.3 comes after 1.2.3-rc.1
	case len(w.pre) == 0:
		return -1
	}
	return slices.CompareFunc(v.pre, w.pre, func(a, b string) int {
		x, xerr := strconv.ParseUint(a, 10, 64)
		y, yerr := strconv.ParseUint(b, 10, 64)
		switch {
		case xerr == nil && yerr == nil:
			return cmpAt([]uint64{x}, []uint64{y}, 0)
		case xerr == nil:
			return -1
		case yerr == nil:
			return 1
		}
		return strings.Compare(a, b)
	})
}

// cmpAt compares the i-th numbers; missing ones count as 0.
func cmpAt(a, b []uint64, i int) int {
	var x, y uint64
	if i < len(a) {
		x = a[i]
	}
	if i < len(b) {
		y = b[i]
	}
	switch {
	case x < y:
		return -1
	case x > y:
		return 1
	}
	return 0
}

// nightlyDay is the day (UTC) of a nightly build.
func nightlyDay(s string) (time.Time, bool) {
	v, ok := parseVersion(s)
	if !ok || len(v.nums) < 3 || v.nums[0] < 2000 {
		return time.Time{}, false
	}
	return time.Date(int(v.nums[0]), time.Month(v.nums[1]), int(v.nums[2]), 0, 0, 0, 0, time.UTC), true
}

// Offer is what a release means for the running build.
type Offer int

const (
	NoOffer Offer = iota // nothing newer
	Update               // a newer build of the same channel
	Switch               // the other channel, which the user picked
	Older                // like Switch, but older than the running build
)

// offerFor compares rel with the running build.
func offerFor(buildVersion string, build Channel, rel Release) Offer {
	if rel.Channel == build {
		cur, ok1 := parseVersion(buildVersion)
		next, ok2 := parseVersion(rel.Version)
		if ok1 && ok2 && cur.compare(next) < 0 {
			return Update
		}
		return NoOffer
	}
	// A date and a version number cannot be compared, but days can. In
	// doubt (same day) call it older: that only adds a question.
	if build == Nightly {
		day, ok := nightlyDay(buildVersion)
		if !ok || rel.Published.Before(day.AddDate(0, 0, 1)) {
			return Older
		}
	}
	return Switch
}

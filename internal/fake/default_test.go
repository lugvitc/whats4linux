package fake

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"sort"
	"testing"
)

// m2Fingerprint hashes the M2-era fields of a scenario (chats, messages,
// members, avatars). Aux fields added later must stay nil in the default
// fixtures and are checked separately.
func m2Fingerprint(t *testing.T, sc scenario) string {
	t.Helper()
	h := sha256.New()
	w := func(h hash.Hash, f string, a ...any) { fmt.Fprintf(h, f, a...) }
	for _, c := range sc.chats {
		w(h, "chat|%s|%s|%d|%q|%d|%q|%v|%d|%s|%d|%v|%v|%v|%s|%v|%v|%s|%s|%v\n",
			c.ID, c.Name, c.Kind, c.LastMessage, c.LastKind, c.LastSender, c.LastFromMe, c.LastStatus,
			c.LastAt.UTC().Format("2006-01-02T15:04:05.000"), c.Unread, c.Pinned, c.Muted, c.Archived,
			c.ParentJID, c.IsParent, c.IsDefaultSub, c.PinnedAt.UTC(), c.MutedUntil.UTC(), c.LastEntities)
	}
	ids := make([]string, 0, len(sc.msgs))
	for id := range sc.msgs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		for _, m := range sc.msgs[id] {
			w(h, "msg|%s|%s|%s|%s|%v|%s|%d|%q|%q|%d|%v|%v|%v|%s|%s|%v\n",
				m.ID, m.ChatID, m.SenderID, m.SenderName, m.FromMe, m.At.UTC().Format("2006-01-02T15:04:05.000"),
				m.Kind, m.Text, m.FileName, m.Status, m.Edited, m.Forwarded, m.Entities, m.ReplyToID, m.ReplyToSender, m.Deleted)
			if m.Quote != nil || m.Media != nil || m.Poll != nil || m.Contact != nil || m.LinkPreview != nil || m.Reactions != nil {
				t.Errorf("default fixture message %s/%s has aux data", id, m.ID)
			}
		}
	}
	gids := make([]string, 0, len(sc.members))
	for id := range sc.members {
		gids = append(gids, id)
	}
	sort.Strings(gids)
	for _, id := range gids {
		w(h, "members|%s|%+v\n", id, sc.members[id])
	}
	aids := make([]string, 0, len(sc.avatar))
	for id := range sc.avatar {
		aids = append(aids, id)
	}
	sort.Strings(aids)
	for _, id := range aids {
		w(h, "avatar|%s|%d\n", id, sc.avatar[id])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// m2DefaultFingerprints were recorded from the M2 fixtures (commit 59bb21a)
// before the M3–M6 scenarios existed; they guard the M2 screenshots.
// Re-recorded once (2026-12-13) when unsupported rows became hidden: the
// "Chen Wei" chat lost its newest (unsupported) message and previews the
// one before it; nothing else changed.
var m2DefaultFingerprints = map[int64]string{
	1: "56afe960bd2298ecea940e0c2ec92b4c8c929b7a8d467b6d15633920771fcecf",
	7: "8ad61b3fbc474f65e380b08ae6e6d77fa35b5846f0b86b649aa7bf3e6b5bca21",
}

func TestDefaultScenarioUnchanged(t *testing.T) {
	for seed, want := range m2DefaultFingerprints {
		for _, name := range []string{"default", "", "live", "login", "offline"} {
			sc, err := buildScenario(name, seed, fixedNow, "")
			if err != nil {
				t.Fatal(err)
			}
			if got := m2Fingerprint(t, sc); got != want {
				t.Errorf("scenario %q seed %d fingerprint %s, want %s", name, seed, got, want)
			}
		}
	}
}

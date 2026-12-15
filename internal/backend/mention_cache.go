package backend

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// These snapshots are suggestions only. Never use disk data to authorize
// group actions, determine admin rights or calculate receipt counts.
const mentionCacheDir = "mentions"
const mentionCacheTTL = 24 * time.Hour

type mentionSnapshot struct {
	At      time.Time
	Members []model.Member
}

func (b *Backend) mentionPath(id string) string {
	self := b.self().PN
	if b.paths.mentions == "" || self.IsEmpty() {
		return ""
	}
	key := sha256.Sum256([]byte(self.String() + "\x00" + id))
	return filepath.Join(b.paths.mentions, fmt.Sprintf("%x.json", key))
}

func (b *Backend) saveSuggestions(id string, r groupRoster) {
	path := b.mentionPath(id)
	if path == "" {
		return
	}
	if len(r.Members) == 0 || !r.SelfMember {
		_ = os.Remove(path)
		return
	}
	members := make([]model.Member, 0, len(r.Members))
	for _, m := range r.Members {
		members = append(members, model.Member{JID: m.JID, Name: m.Name, Phone: m.Phone})
	}
	if data, err := json.Marshal(mentionSnapshot{r.FetchedAt, members}); err == nil {
		if err = writeFileAtomic(path, data); err != nil {
			b.log.Debugf("cache mention suggestions: %v", err)
		}
	}
}

// CachedGroupMembers is a local-only first result. GroupMembers refreshes it.
func (b *Backend) CachedGroupMembers(ctx context.Context, id string) []model.Member {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return nil
	}
	defer done()
	j, err := parseGroupJID(id)
	if err != nil || ctx.Err() != nil {
		return nil
	}
	id = j.String()
	c, s := b.rosters()
	if r, ok := c.get(id); ok {
		if r.FetchedAt.IsZero() || b.clock().Sub(r.FetchedAt) > mentionCacheTTL {
			return nil
		}
		return append([]model.Member(nil), r.Members...)
	}
	var members []model.Member
	if info, ok := adminsOf(s).details(id, b.clock()); ok {
		members = info.Members
	} else {
		path := b.mentionPath(id)
		if path == "" {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		var snapshot mentionSnapshot
		st, err := f.Stat()
		if err != nil || st.Size() > 4<<20 || json.NewDecoder(f).Decode(&snapshot) != nil {
			return nil
		}
		if age := b.clock().Sub(snapshot.At); age < 0 || age > mentionCacheTTL {
			return nil
		}
		members = snapshot.Members
	}
	// A selection may be sent before the live roster arrives. Keep LID-only
	// identities available for mention encoding, separate from permissions.
	hints := groupRoster{Members: members, LIDUsers: map[string]string{}}
	for _, m := range members {
		if user, ok := strings.CutSuffix(m.JID, "@lid"); ok {
			hints.LIDUsers[user] = m.JID
		}
	}
	lids := mentionLIDs(hints)
	c.mu.Lock()
	if _, live := c.m[id]; !live && len(lids) > 0 {
		if c.mentionHints == nil {
			c.mentionHints = make(map[string]map[string]string)
		}
		c.mentionHints[id] = lids
	}
	c.mu.Unlock()
	return members
}

// Forget membership hints promptly, including when another device leaves.
func (b *Backend) forgetSuggestions(s *session, id string) {
	rosterCacheOf(s).markStale(id)
	if b.cur() == s {
		if path := b.mentionPath(id); path != "" {
			_ = os.Remove(path)
		}
	}
}

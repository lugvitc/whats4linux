package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func explainPlan(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("explain %q: %v", query, err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatalf("scan explain: %v", err)
		}
		lines = append(lines, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("explain rows: %v", err)
	}
	return strings.Join(lines, "\n")
}

func TestStartupQueriesUseIndexes(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	maxSeqPlan := explainPlan(t, s, `SELECT COALESCE(MAX(seq), 0) FROM messages`)
	if !strings.Contains(maxSeqPlan, "messages_max_seq") {
		t.Fatalf("MAX(seq) did not use messages_max_seq index:\n%s", maxSeqPlan)
	}

	pendingQ := fmt.Sprintf("UPDATE messages SET status=? WHERE from_me=1 AND status=%d", model.StatusPending)
	pendingPlan := explainPlan(t, s, pendingQ, model.StatusUnconfirmed)
	if !strings.Contains(pendingPlan, "messages_pending_send") {
		t.Fatalf("MarkInterruptedSends did not use messages_pending_send index:\n%s", pendingPlan)
	}
}

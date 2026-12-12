package view

import (
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Equal times order by arrival sequence, then ID when a sequence is
// unknown; an update without a sequence keeps the known one.
func TestTimelineSeqOrder(t *testing.T) {
	at := time.Unix(100, 0)
	m := func(id string, seq int64) model.Message { return model.Message{ID: id, At: at, Seq: seq} }
	page := []model.Message{m("z", 1), m("a", 3), m("m", 2)}
	merged := MergeMessages(nil, page)
	if got := tlIDs(merged); !slices.Equal(got, []string{"z", "m", "a"}) {
		t.Fatalf("merge order %v", got)
	}
	var live []model.Message
	for _, x := range []model.Message{m("a", 3), m("z", 1), m("m", 2)} {
		live = AppendNew(live, x)
	}
	if got := tlIDs(live); !slices.Equal(got, []string{"z", "m", "a"}) {
		t.Fatalf("append order %v", got)
	}
	// An update of "z" without Seq (a status change) keeps its place.
	upd := m("z", 0)
	upd.Status = model.StatusRead
	live = AppendNew(live, upd)
	if got := tlIDs(live); !slices.Equal(got, []string{"z", "m", "a"}) || live[0].Seq != 1 || live[0].Status != model.StatusRead {
		t.Fatalf("after update %v %+v", got, live[0])
	}
	merged = MergeMessages(merged, []model.Message{m("a", 0)})
	if merged[2].ID != "a" || merged[2].Seq != 3 {
		t.Fatalf("merge lost seq: %+v", merged)
	}
	// Unknown sequences fall back to ID order.
	if got := tlIDs(MergeMessages(nil, []model.Message{m("b", 0), m("a", 0)})); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("no-seq order %v", got)
	}
}

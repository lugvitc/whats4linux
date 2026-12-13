package store

import (
	"os"
	"runtime"
	"testing"
)

// TestStoreLoadMemory measures the Go heap of opening a database copy and
// loading what the UI shows first: the chat list, then the newest page of
// the 20 busiest chats. Skipped unless W4L_STORE_BENCH_DB names a copy of
// a data.db (never the live one: the store writes its schema):
//
//	sqlite3 -readonly ~/.config/whats4linux/data.db ".backup /tmp/x/data.db"
//	W4L_STORE_BENCH_DB=/tmp/x/data.db go test ./internal/store/ -run TestStoreLoadMemory -v
func TestStoreLoadMemory(t *testing.T) {
	path := os.Getenv("W4L_STORE_BENCH_DB")
	if path == "" {
		t.Skip("W4L_STORE_BENCH_DB not set")
	}
	snap := func() runtime.MemStats {
		var ms runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&ms)
		return ms
	}
	base := snap()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	opened := snap()
	chats, err := s.Chats()
	if err != nil {
		t.Fatal(err)
	}
	listed := snap()
	pages := 0
	for i := range min(20, len(chats)) {
		msgs, err := s.Messages(chats[i].ID, 50, nil)
		if err != nil {
			t.Fatal(err)
		}
		pages += len(msgs)
	}
	paged := snap()
	runtime.KeepAlive(chats)
	mib := func(n uint64) float64 { return float64(int64(n)) / (1 << 20) }
	t.Logf("open: +%.1f MiB live, %.1f MiB allocated", mib(opened.HeapAlloc-base.HeapAlloc), mib(opened.TotalAlloc-base.TotalAlloc))
	t.Logf("chat list (%d chats): +%.1f MiB live, %.1f MiB allocated", len(chats), mib(listed.HeapAlloc-opened.HeapAlloc), mib(listed.TotalAlloc-opened.TotalAlloc))
	t.Logf("20 newest pages (%d messages): %.1f MiB allocated", pages, mib(paged.TotalAlloc-listed.TotalAlloc))
	t.Logf("heap in use %.1f MiB, from the OS %.1f MiB", mib(paged.HeapInuse), mib(paged.HeapSys))
}

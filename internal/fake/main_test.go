package fake

import (
	"os"
	"testing"
)

// TestMain keeps the pictures of the demo out of the cache folder of whoever
// runs the tests.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "w4l-fake")
	if err != nil {
		panic(err)
	}
	userCacheDir = func() (string, error) { return dir, nil }
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

package screencast

import (
	"errors"
	"os"
	"testing"
)

// TestMain keeps every test away from the real portal and the real screen.
func TestMain(m *testing.M) {
	forbidReality()
	os.Exit(m.Run())
}

var errReal = errors.New("tests must not ask the real portal or film the real screen")

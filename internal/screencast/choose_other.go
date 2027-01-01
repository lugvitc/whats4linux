//go:build !linux && !windows

package screencast

import "context"

// Possible: this system may be able to film the screen.
const Possible = false

// Choose fails: nothing here films the screen.
func Choose(context.Context, bool) (*Source, error) { return nil, ErrUnsupported }

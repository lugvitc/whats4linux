package screencast

import "context"

// Possible: this system may be able to film the screen.
const Possible = true

// Choose returns the whole desktop once the user agreed to show it.
func Choose(ctx context.Context, agreed bool) (*Source, error) {
	return wholeScreen(ctx, "gdigrab", "desktop", agreed)
}

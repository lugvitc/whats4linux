package cmd

import (
	"fmt"

	"github.com/urfave/cli"
)

// exitNotWired is the exit code used when the real backend is requested;
// it is not wired to the GTK UI yet (milestone 1, task 7).
const exitNotWired = 2

// errNotWired is printed to stderr when the binary runs without --fake.
const errNotWired = "real backend not wired yet"

func run() cli.ActionFunc {
	return func(ctx *cli.Context) error {
		cfg, err := gtkConfigFrom(ctx)
		if err != nil {
			return cli.NewExitError(fmt.Sprintf("%s: %v", APP_NAME, err), exitUsage)
		}
		if cfg.scenario != "" {
			return exitErr(runFake(cfg))
		}
		// TODO(task7): run the GTK UI against the real whatsmeow backend.
		return cli.NewExitError(fmt.Sprintf("%s: %s", APP_NAME, errNotWired), exitNotWired)
	}
}

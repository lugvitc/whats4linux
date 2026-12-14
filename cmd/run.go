package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/urfave/cli"

	"github.com/lugvitc/whats4linux/internal/settings"
)

// Seam for tests: the real run path (it touches the user's data dirs).
var startReal = func(cfg gtkConfig) int {
	dirs, err := defaultDataDirs()
	if err != nil {
		fmt.Fprintf(cli.ErrWriter, "%s: %v\n", APP_NAME, err)
		return 1
	}
	bootRealOptions(&cfg)
	log := newTextLogger(os.Stderr, "Main", settings.GetLogLevel())
	applyGLDisable(&cfg.opts, filepath.Join(dirs.cache, rendererHintFile), lookupEnv, setEnv, log.Debugf)
	return runReal(cfg, dirs, log)
}

func run() cli.ActionFunc {
	return func(ctx *cli.Context) error {
		cfg, err := gtkConfigFrom(ctx)
		if err != nil {
			return cli.NewExitError(fmt.Sprintf("%s: %v", APP_NAME, err), exitUsage)
		}
		cfg.opts.AutoRenderer = autoRenderer(lookupEnv)
		stopProfiling := startProfiling(lookupEnv, cli.ErrWriter) // W4L_PPROF
		defer stopProfiling()
		if cfg.scenario != "" {
			return exitErr(runFake(cfg))
		}
		return exitErr(startReal(cfg))
	}
}

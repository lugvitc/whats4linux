package cmd

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"

	"github.com/urfave/cli"

	"github.com/lugvitc/whats4linux/internal/desktop"
	"github.com/lugvitc/whats4linux/internal/logredact"
	"github.com/lugvitc/whats4linux/internal/settings"
)

// logOutput is where the log goes (a seam for tests).
var logOutput io.Writer = os.Stderr

// Seam for tests: desktop entry/icon integration.
var integrateDesktop = desktop.Integrate

// Seam for tests: the real run path (it touches the user's data dirs).
var startReal = func(cfg gtkConfig) int {
	dirs, err := defaultDataDirs()
	if err != nil {
		fmt.Fprintf(cli.ErrWriter, "%s: %v\n", APP_NAME, err)
		return 1
	}
	bootRealOptions(&cfg)
	log := newTextLogger(logOutput, "Main", settings.GetLogLevel())
	if err := integrateDesktop(); err != nil {
		log.Warnf("%v", err)
	}
	applyGLDisable(&cfg.opts, filepath.Join(dirs.cache, rendererHintFile), lookupEnv, setEnv, log.Debugf)
	return runReal(cfg, dirs, log)
}

func run() cli.ActionFunc {
	return func(ctx *cli.Context) error {
		log.SetOutput(logredact.NewWriter(logOutput)) // the UI and libraries log chat IDs, also in errors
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

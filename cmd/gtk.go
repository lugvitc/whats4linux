package cmd

// gtk.go: the flags of the GTK4 UI and the action that runs it. Without
// --fake the UI runs on the real WhatsApp backend (real.go); with it:
//
//	whats4linux --fake default --theme dark
//	whats4linux --fake default --screenshot out.png --size 1280x800 --select alice@s.whatsapp.net

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/urfave/cli"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	gtkui "github.com/lugvitc/whats4linux/internal/ui/gtk"
	"github.com/lugvitc/whats4linux/internal/updater"
)

const maxSide = 8192

// Exit code for invalid flags or an unknown fake scenario.
const exitUsage = 2

// Flag names.
const (
	flagStartInTray = "start-in-tray"
	flagFake        = "fake"
	flagTheme       = "theme"
	flagCSSDev      = "css-dev"
	flagScreenshot  = "screenshot"
	flagSize        = "size"
	flagSelect      = "select"
	flagPage        = "page"
	flagIncoming    = "incoming"
	flagSeed        = "seed"
	flagShow        = "show"
)

// gtkConfig is the parsed GTK UI configuration.
type gtkConfig struct {
	opts     gtkui.Options
	scenario string // fake backend scenario; "" = real backend
	seed     int64
	incoming time.Duration
}

// gtkFlags are the root command's flags.
func gtkFlags() []cli.Flag {
	return []cli.Flag{
		cli.BoolFlag{Name: flagStartInTray, Usage: "start in the system tray on Linux"},
		cli.StringFlag{Name: flagFake, Usage: "run against the fake backend with this `scenario` (" + strings.Join(fake.Scenarios(), ", ") + ")"},
		cli.StringFlag{Name: flagTheme, Value: "system", Usage: "system | light | dark"},
		cli.StringFlag{Name: flagCSSDev, Usage: "load CSS from this `dir` and live-reload it"},
		cli.StringFlag{Name: flagScreenshot, Usage: "write a PNG to this `path` and exit"},
		cli.StringFlag{Name: flagSize, Value: "1280x800", Usage: "window size WxH"},
		cli.StringFlag{Name: flagSelect, Usage: "open this `chatID` after chats load"},
		cli.StringFlag{Name: flagPage, Usage: "force page: login | main"},
		cli.DurationFlag{Name: flagIncoming, Value: 8 * time.Second, Usage: "fake incoming message interval (0 = off)"},
		cli.Int64Flag{Name: flagSeed, Value: 1, Usage: "fake fixture seed"},
		cli.StringFlag{Name: flagShow, Usage: "with --screenshot: drive the UI to this registered `state` first (" + strings.Join(gtkui.ScreenshotActions(), ", ") + ")"},
	}
}

// parseSize parses "WxH" (1..8192 per side).
func parseSize(s string) (int, int, error) {
	ws, hs, ok := strings.Cut(strings.ToLower(s), "x")
	if !ok {
		return 0, 0, fmt.Errorf("size %q: want WxH", s)
	}
	w, err1 := parseSide(ws)
	h, err2 := parseSide(hs)
	if err := errors.Join(err1, err2); err != nil {
		return 0, 0, fmt.Errorf("size %q: %w", s, err)
	}
	return w, h, nil
}

func parseSide(s string) (int, error) {
	if s == "" || strings.TrimLeft(s, "0123456789") != "" {
		return 0, fmt.Errorf("%q is not a positive integer", s)
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > maxSide {
		return 0, fmt.Errorf("%q out of range 1..%d", s, maxSide)
	}
	return n, nil
}

// gtkConfigFrom validates the parsed flags of ctx.
func gtkConfigFrom(ctx *cli.Context) (gtkConfig, error) {
	cfg := gtkConfig{
		scenario: ctx.String(flagFake),
		seed:     ctx.Int64(flagSeed),
		incoming: ctx.Duration(flagIncoming),
		opts: gtkui.Options{
			StartInTray: ctx.Bool(flagStartInTray),
			Theme:       ctx.String(flagTheme),
			CSSDevDir:   ctx.String(flagCSSDev),
			Screenshot:  ctx.String(flagScreenshot),
			SelectChat:  ctx.String(flagSelect),
			Page:        ctx.String(flagPage),
			Show:        ctx.String(flagShow),
		},
	}
	if ctx.NArg() > 0 {
		return cfg, fmt.Errorf("unexpected arguments: %v", []string(ctx.Args()))
	}
	var err error
	if cfg.opts.Width, cfg.opts.Height, err = parseSize(ctx.String(flagSize)); err != nil {
		return cfg, err
	}
	if !gtkui.ValidTheme(cfg.opts.Theme) {
		return cfg, fmt.Errorf("invalid --theme %q (system|light|dark)", cfg.opts.Theme)
	}
	if !gtkui.ValidPage(cfg.opts.Page) {
		return cfg, fmt.Errorf("invalid --page %q (login|main)", cfg.opts.Page)
	}
	if err := gtkui.ValidShowFor(cfg.opts.Show, cfg.opts.Screenshot); err != nil {
		return cfg, err
	}
	if cfg.incoming < 0 {
		return cfg, fmt.Errorf("invalid --incoming %v", cfg.incoming)
	}
	if cfg.opts.Screenshot != "" {
		cfg.incoming = 0 // screenshots must be deterministic
	}
	return cfg, nil
}

// newFakeBackend builds the fake backend for --fake.
func newFakeBackend(scenario string, seed int64, incoming time.Duration) (model.Backend, error) {
	b, err := fake.New(fake.Options{Scenario: scenario, Seed: seed, IncomingEvery: incoming})
	if err != nil {
		return nil, err
	}
	return b, nil
}

// runFakeUI runs the GTK UI on a backend (a seam for tests).
var runFakeUI = gtkui.Run

// runFake runs the GTK UI against the fake backend and returns the exit code.
func runFake(cfg gtkConfig) int {
	b, err := newFakeBackend(cfg.scenario, cfg.seed, cfg.incoming)
	if err != nil {
		fmt.Fprintf(cli.ErrWriter, "%s: %v\n", APP_NAME, err)
		return exitUsage
	}
	defer b.Close()
	cfg.opts.Updates = updater.NewManager(&fake.Updates{Step: 150 * time.Millisecond, Steps: 40}, "0.1.0", updater.Stable)
	applyGLDisable(&cfg.opts, "", lookupEnv, setEnv, newTextLogger(logOutput, "Main", settings.GetLogLevel()).Debugf)
	return runFakeUI(b, cfg.opts)
}

// exitErr turns a non-zero exit code into a cli.ExitCoder.
func exitErr(code int) error {
	if code == 0 {
		return nil
	}
	return cli.NewExitError("", code)
}

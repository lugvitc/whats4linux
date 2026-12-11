// Command native-mock runs the experimental native GTK4 UI against a fake
// backend, for UI development and screenshot checkpoints.
//
//	cd native && go run ./cmd/native-mock --theme dark
//	go run ./cmd/native-mock --page main --screenshot out.png --size 1280x800
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/native/fake"
	"github.com/lugvitc/whats4linux/native/gtkui"
	"github.com/lugvitc/whats4linux/native/model"
)

const maxSide = 8192

type config struct {
	opts     gtkui.Options
	scenario string
	seed     int64
	incoming time.Duration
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

func parseFlags(args []string) (config, error) {
	var cfg config
	fs := flag.NewFlagSet("native-mock", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&cfg.scenario, "scenario", "default", "fake data scenario")
	fs.StringVar(&cfg.opts.Theme, "theme", "system", "system | light | dark")
	fs.StringVar(&cfg.opts.CSSDevDir, "css-dev", "", "load CSS from this dir and live-reload it")
	fs.StringVar(&cfg.opts.Screenshot, "screenshot", "", "write a PNG to this path and exit")
	size := fs.String("size", "1280x800", "window size WxH")
	fs.StringVar(&cfg.opts.SelectChat, "select", "", "open this chat ID after chats load")
	fs.StringVar(&cfg.opts.Page, "page", "", "force page: login | main")
	fs.DurationVar(&cfg.incoming, "incoming", 8*time.Second, "simulated incoming message interval (0 = off)")
	fs.Int64Var(&cfg.seed, "seed", 1, "fixture seed")
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	if fs.NArg() > 0 {
		return cfg, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	var err error
	if cfg.opts.Width, cfg.opts.Height, err = parseSize(*size); err != nil {
		return cfg, err
	}
	if !gtkui.ValidTheme(cfg.opts.Theme) {
		return cfg, fmt.Errorf("invalid --theme %q (system|light|dark)", cfg.opts.Theme)
	}
	if !gtkui.ValidPage(cfg.opts.Page) {
		return cfg, fmt.Errorf("invalid --page %q (login|main)", cfg.opts.Page)
	}
	if cfg.incoming < 0 {
		return cfg, fmt.Errorf("invalid --incoming %v", cfg.incoming)
	}
	if cfg.opts.Screenshot != "" {
		cfg.incoming = 0 // screenshots must be deterministic
	}
	return cfg, nil
}

// newBackend builds the fake backend for the mock binary.
func newBackend(scenario string, seed int64, incoming time.Duration) (model.Backend, error) {
	b, err := fake.New(fake.Options{Scenario: scenario, Seed: seed, IncomingEvery: incoming})
	if err != nil {
		return nil, err
	}
	return b, nil
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	cfg, err := parseFlags(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "usage: native-mock [--scenario s] [--theme system|light|dark] [--css-dev dir]\n"+
			"  [--screenshot out.png] [--size WxH] [--select chatID] [--page login|main] [--incoming 8s] [--seed n]")
		return 0
	}
	if err != nil {
		log.Printf("native-mock: %v", err)
		return 2
	}
	b, err := newBackend(cfg.scenario, cfg.seed, cfg.incoming)
	if err != nil {
		log.Printf("native-mock: %v", err)
		return 2
	}
	defer b.Close()
	return gtkui.Run(b, cfg.opts)
}

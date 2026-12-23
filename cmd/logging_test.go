package cmd

import (
	"bytes"
	"log"
	"log/slog"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	gtkui "github.com/lugvitc/whats4linux/internal/ui/gtk"
)

// The logger given to the backend and the WhatsApp library, and those derived
// from it, write no IDs, not even inside an error text.
func TestTextLoggerHidesIDs(t *testing.T) {
	var b strings.Builder
	l := newTextLogger(&b, "Main", "DEBUG")
	l.Warnf("mark read %s", "919876543210@s.whatsapp.net")
	l.Sub("Client").Debugf("%s", "from 120363041234567890@g.us")
	for _, want := range []string{"[Main WARN] mark read [contact]\n", "[Main/Client DEBUG] from [group]\n"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q in %q", want, b.String())
		}
	}
	if strings.Contains(b.String(), "9876543210") || strings.Contains(b.String(), "120363041234567890") {
		t.Errorf("logged %q", b.String())
	}
}

// Package log, which the UI, the calls and slog use, is filtered from the
// start of a run on, with the real backend and with --fake.
func TestRunHidesIDsInPackageLog(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	for _, args := range [][]string{nil, {"--fake", "empty"}} {
		var b bytes.Buffer
		prev, prevOut, prevReal, prevFake := log.Writer(), logOutput, startReal, runFakeUI
		t.Cleanup(func() {
			log.SetOutput(prev)
			logOutput, startReal, runFakeUI = prevOut, prevReal, prevFake
		})
		logOutput = &b
		use := func() int {
			log.Printf("chat %s: send: timeout", "919876543210@s.whatsapp.net")
			slog.Info("widget 120363041234567890@newsletter")
			return 0
		}
		startReal = func(gtkConfig) int { return use() }
		stub := stubFakeUI(t, 0)
		inner := runFakeUI
		runFakeUI = func(m model.Backend, o gtkui.Options) int { inner(m, o); return use() }
		if err := runRoot(t, args...); err != nil {
			t.Fatal(err)
		}
		if wantFake := len(args) > 0; (len(*stub) == 1) != wantFake {
			t.Errorf("%q: fake UI ran %d times", args, len(*stub))
		}
		got := b.String()
		if !strings.Contains(got, "chat [contact]: send: timeout\n") || !strings.Contains(got, "widget [channel]\n") {
			t.Errorf("%q: logged %q", args, got)
		}
	}
}

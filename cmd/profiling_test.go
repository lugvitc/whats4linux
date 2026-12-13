package cmd

import (
	"bytes"
	"io"
	"math"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

func envOf(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestProfilingAddr(t *testing.T) {
	good := map[string]string{
		"127.0.0.1:6060":   "127.0.0.1:6060",
		"localhost:6060":   "127.0.0.1:6060",
		"LOCALHOST:7000":   "127.0.0.1:7000",
		"[::1]:6060":       "[::1]:6060",
		"127.0.0.2:6060":   "127.0.0.2:6060",
		" 127.0.0.1:6060 ": "127.0.0.1:6060",
		"127.0.0.1:0":      "127.0.0.1:0",
		"127.0.0.1:65535":  "127.0.0.1:65535",
	}
	for in, want := range good {
		got, err := profilingAddr(in)
		if err != nil || got != want {
			t.Errorf("profilingAddr(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"", "6060", ":6060", "0.0.0.0:6060", "[::]:6060", "192.168.1.2:6060",
		"10.0.0.1:6060", "example.com:6060", "127.0.0.1", "127.0.0.1:",
		"127.0.0.1:65536", "127.0.0.1:-1", "127.0.0.1:http", "[::ffff:127.0.0.1]:6060x",
		"localhost.evil.com:6060", "127.0.0.1:6060/x", "\x00:1", strings.Repeat("1", 5000),
		"127.0.0.1:\n6060", "[fe80::1%lo]:6060",
	}
	for _, in := range bad {
		if got, err := profilingAddr(in); err == nil {
			t.Errorf("profilingAddr(%q) = %q, want an error", in, got)
		}
	}
}

func TestParseMemLimit(t *testing.T) {
	good := map[string]int64{
		"16777216": 16 << 20,
		"512MiB":   512 << 20,
		"512mib":   512 << 20,
		"512MB":    512 << 20,
		"512M":     512 << 20,
		"1GiB":     1 << 30,
		"1.5GiB":   3 << 29,
		"2G":       2 << 30,
		"16384KiB": 16 << 20,
		"16384k":   16 << 20,
		" 300MiB ": 300 << 20,
		"300 MiB":  300 << 20,
		"1TiB":     1 << 40,
		"16MiB":    16 << 20,
	}
	for in, want := range good {
		got, err := parseMemLimit(in)
		if err != nil || got != want {
			t.Errorf("parseMemLimit(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	bad := []string{"", "0", "-1", "-5MiB", "abc", "12XB", "MiB", "1e3", "NaN", "Inf",
		"99999999999999999999", "9999999TiB", "1.2.3MiB", "0.0000001", strings.Repeat("9", 400),
		"100B", "64KiB", "15MiB", "1048576"} // below the 16 MiB floor
	for _, in := range bad {
		if got, err := parseMemLimit(in); err == nil {
			t.Errorf("parseMemLimit(%q) = %d, want an error", in, got)
		}
	}
}

// restoreMemLimit puts the process's memory limit back after a test.
func restoreMemLimit(t *testing.T) {
	prev := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(prev) })
}

func TestStartProfilingOffByDefault(t *testing.T) {
	restoreMemLimit(t)
	var log bytes.Buffer
	stop := startProfiling(envOf(nil), &log)
	defer stop()
	if log.Len() != 0 {
		t.Errorf("logged %q with nothing set", log.String())
	}
	if got := debug.SetMemoryLimit(-1); got != math.MaxInt64 {
		t.Errorf("memory limit changed to %d", got)
	}
}

func TestStartProfilingRefusesNonLoopback(t *testing.T) {
	var log bytes.Buffer
	stop := startProfiling(envOf(map[string]string{envPprof: "0.0.0.0:6060"}), &log)
	defer stop()
	if !strings.Contains(log.String(), envPprof) || !strings.Contains(log.String(), "loopback") {
		t.Errorf("log = %q, want a refusal naming %s", log.String(), envPprof)
	}
}

func TestStartProfilingServesPprof(t *testing.T) {
	var log bytes.Buffer
	stop := startProfiling(envOf(map[string]string{envPprof: "127.0.0.1:0"}), &log)
	defer stop()
	addr := profilingListenAddr()
	if addr == "" {
		t.Fatalf("not listening; log %q", log.String())
	}
	if !strings.Contains(log.String(), addr) {
		t.Errorf("log %q does not name the address %s", log.String(), addr)
	}
	c := &http.Client{Timeout: 10 * time.Second}
	for _, path := range []string{"/debug/pprof/", "/debug/pprof/heap?debug=1", "/debug/pprof/cmdline"} {
		resp, err := c.Get("http://" + addr + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || len(body) == 0 {
			t.Errorf("GET %s: %d (%d bytes)", path, resp.StatusCode, len(body))
		}
	}
	// Nothing but pprof is served.
	resp, err := c.Get("http://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /: %d, want 404", resp.StatusCode)
	}
	stop()
	stop() // idempotent
	if _, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		t.Errorf("still listening after stop")
	}
	if profilingListenAddr() != "" {
		t.Errorf("listen address kept after stop")
	}
}

func TestStartProfilingBusyPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var log bytes.Buffer
	stop := startProfiling(envOf(map[string]string{envPprof: ln.Addr().String()}), &log)
	defer stop()
	if !strings.Contains(log.String(), envPprof) {
		t.Errorf("log %q: want the listen error", log.String())
	}
	if profilingListenAddr() != "" {
		t.Errorf("listening although the port is taken")
	}
}

func TestStartProfilingMemLimit(t *testing.T) {
	restoreMemLimit(t)
	var log bytes.Buffer
	stop := startProfiling(envOf(map[string]string{envMemLimit: "300MiB"}), &log)
	defer stop()
	if got := debug.SetMemoryLimit(-1); got != 300<<20 {
		t.Errorf("memory limit %d, want %d", got, 300<<20)
	}
	if !strings.Contains(log.String(), envMemLimit) {
		t.Errorf("log %q does not mention %s", log.String(), envMemLimit)
	}
}

func TestStartProfilingBadMemLimit(t *testing.T) {
	restoreMemLimit(t)
	var log bytes.Buffer
	stop := startProfiling(envOf(map[string]string{envMemLimit: "lots"}), &log)
	defer stop()
	if got := debug.SetMemoryLimit(-1); got != math.MaxInt64 {
		t.Errorf("memory limit changed to %d", got)
	}
	if !strings.Contains(log.String(), envMemLimit) {
		t.Errorf("log %q: want the parse error", log.String())
	}
}

// The root action starts profiling (from the environment) for the run
// and stops it afterwards.
func TestRootRunsWithProfiling(t *testing.T) {
	restoreMemLimit(t)
	prevLookup, prevReal := lookupEnv, startReal
	t.Cleanup(func() { lookupEnv, startReal = prevLookup, prevReal })
	lookupEnv = envOf(map[string]string{envPprof: "127.0.0.1:0", envMemLimit: "256MiB"})
	var during string
	var limit int64
	startReal = func(gtkConfig) int {
		during, limit = profilingListenAddr(), debug.SetMemoryLimit(-1)
		return 0
	}
	if err := runRoot(t); err != nil {
		t.Fatal(err)
	}
	if during == "" || limit != 256<<20 {
		t.Errorf("during the run: pprof %q, memory limit %d", during, limit)
	}
	if a := profilingListenAddr(); a != "" {
		t.Errorf("pprof still on %s after the run", a)
	}
}

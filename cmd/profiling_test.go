package cmd

import (
	"bytes"
	"io"
	"net"
	"net/http"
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

func TestStartProfilingOffByDefault(t *testing.T) {
	var log bytes.Buffer
	stop := startProfiling(envOf(nil), &log)
	defer stop()
	if log.Len() != 0 || profilingListenAddr() != "" {
		t.Errorf("logged %q / listening on %q with nothing set", log.String(), profilingListenAddr())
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
	if !strings.Contains(log.String(), addr) || !strings.Contains(log.String(), "warning") {
		t.Errorf("log %q: want a warning naming the address %s", log.String(), addr)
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

// The root action starts profiling (from the environment) for the run
// and stops it afterwards.
func TestRootRunsWithProfiling(t *testing.T) {
	prevLookup, prevReal := lookupEnv, startReal
	t.Cleanup(func() { lookupEnv, startReal = prevLookup, prevReal })
	lookupEnv = envOf(map[string]string{envPprof: "127.0.0.1:0"})
	var during string
	startReal = func(gtkConfig) int {
		during = profilingListenAddr()
		return 0
	}
	if err := runRoot(t); err != nil {
		t.Fatal(err)
	}
	if during == "" {
		t.Error("pprof not on during the run")
	}
	if a := profilingListenAddr(); a != "" {
		t.Errorf("pprof still on %s after the run", a)
	}
}

// DNS rebinding: a web page whose host name resolves to 127.0.0.1 makes
// the browser send its own name as Host; only loopback names are served.
func TestProfilingRejectsForeignHost(t *testing.T) {
	var log bytes.Buffer
	stop := startProfiling(envOf(map[string]string{envPprof: "127.0.0.1:0"}), &log)
	defer stop()
	addr := profilingListenAddr()
	if addr == "" {
		t.Fatalf("not listening; log %q", log.String())
	}
	_, port, _ := net.SplitHostPort(addr)
	c := &http.Client{Timeout: 10 * time.Second}
	for host, want := range map[string]int{
		"evil.example:" + port: http.StatusForbidden,
		"evil.example":         http.StatusForbidden,
		"127.0.0.1.nip.io":     http.StatusForbidden,
		"localhost.evil.com":   http.StatusForbidden,
		"10.0.0.1:" + port:     http.StatusForbidden,
		"localhost:" + port:    http.StatusOK,
		"LOCALHOST:" + port:    http.StatusOK,
		"127.0.0.1:" + port:    http.StatusOK,
		"127.0.0.1":            http.StatusOK,
		"[::1]:" + port:        http.StatusOK,
	} {
		req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/debug/pprof/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("Host %q: %d, want %d", host, resp.StatusCode, want)
		}
	}
}

func TestLoopbackHost(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "localhost:1": true, "127.0.0.1": true, "127.5.6.7:80": true, "[::1]:9": true, "::1": true,
		"": false, "evil.example": false, "0.0.0.0:1": false, "[::]:1": false, "localhost.": false, "[fe80::1%lo]:1": false,
	} {
		if got := loopbackHost(host); got != want {
			t.Errorf("loopbackHost(%q) = %v, want %v", host, got, want)
		}
	}
}

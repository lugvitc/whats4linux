package cmd

// profiling.go: opt-in runtime profiling for memory investigations.
//
//	W4L_PPROF=127.0.0.1:6060 whats4linux   # net/http/pprof on loopback only
//	W4L_MEMLIMIT=400MiB whats4linux        # runtime/debug.SetMemoryLimit
//
// Both are off by default. The pprof server only accepts a loopback
// address (anyone who can reach it can read heap contents) and serves
// nothing but /debug/pprof/.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/pprof"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Environment variables of the profiling hooks.
const (
	envPprof    = "W4L_PPROF"
	envMemLimit = "W4L_MEMLIMIT"
)

// minMemLimit is the smallest W4L_MEMLIMIT accepted: below it the GC
// would run continuously.
const minMemLimit = 16 << 20

// profilingAddr validates a W4L_PPROF value: host:port where host is
// "localhost" or a loopback IP (no zone) and port is 0..65535.
func profilingAddr(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 256 || strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", fmt.Errorf("%s: want host:port", envPprof)
	}
	host, port, err := net.SplitHostPort(v)
	if err != nil {
		return "", fmt.Errorf("%s=%q: %w", envPprof, v, err)
	}
	if port == "" || strings.TrimLeft(port, "0123456789") != "" {
		return "", fmt.Errorf("%s=%q: invalid port", envPprof, v)
	}
	if n, err := strconv.Atoi(port); err != nil || n > 65535 {
		return "", fmt.Errorf("%s=%q: invalid port", envPprof, v)
	}
	if strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return "", fmt.Errorf("%s=%q: only a loopback address is allowed", envPprof, v)
	}
	return net.JoinHostPort(ip.String(), port), nil
}

var memLimitRE = regexp.MustCompile(`^([0-9]{1,20})(\.[0-9]{1,9})?\s*([A-Za-z]{0,3})$`)

// parseMemLimit parses a W4L_MEMLIMIT value: a number of bytes with an
// optional binary unit (K/KB/KiB, M/MB/MiB, G/GB/GiB, T/TB/TiB; B),
// case-insensitive, at least 16 MiB.
func parseMemLimit(v string) (int64, error) {
	m := memLimitRE.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return 0, fmt.Errorf("%s=%q: want a size such as 512MiB", envMemLimit, v)
	}
	var unit float64
	switch strings.ToLower(m[3]) {
	case "", "b":
		unit = 1
	case "k", "kb", "kib":
		unit = 1 << 10
	case "m", "mb", "mib":
		unit = 1 << 20
	case "g", "gb", "gib":
		unit = 1 << 30
	case "t", "tb", "tib":
		unit = 1 << 40
	default:
		return 0, fmt.Errorf("%s=%q: unknown unit %q", envMemLimit, v, m[3])
	}
	f, err := strconv.ParseFloat(m[1]+m[2], 64)
	if err != nil {
		return 0, fmt.Errorf("%s=%q: %w", envMemLimit, v, err)
	}
	n := f * unit
	if n >= math.MaxInt64 {
		return 0, fmt.Errorf("%s=%q: too large", envMemLimit, v)
	}
	if n < minMemLimit {
		return 0, fmt.Errorf("%s=%q: below the %d MiB minimum", envMemLimit, v, minMemLimit>>20)
	}
	return int64(n), nil
}

// profiling is the running pprof server (one per process).
var profiling struct {
	mu   sync.Mutex
	srv  *http.Server
	addr string
}

// profilingListenAddr is the address the pprof server listens on ("" when
// it does not run).
func profilingListenAddr() string {
	profiling.mu.Lock()
	defer profiling.mu.Unlock()
	return profiling.addr
}

// startProfiling applies W4L_MEMLIMIT and starts the W4L_PPROF server
// when they are set (problems are reported to log; the app runs anyway).
// stop (idempotent) shuts the server down.
func startProfiling(lookup func(string) (string, bool), log io.Writer) (stop func()) {
	if v, ok := lookup(envMemLimit); ok {
		if n, err := parseMemLimit(v); err != nil {
			fmt.Fprintf(log, "%s: %v (ignored)\n", APP_NAME, err)
		} else {
			debug.SetMemoryLimit(n)
			fmt.Fprintf(log, "%s: %s: Go memory limit %d MiB\n", APP_NAME, envMemLimit, n>>20)
		}
	}
	v, ok := lookup(envPprof)
	if !ok {
		return func() {}
	}
	addr, err := profilingAddr(v)
	if err != nil {
		fmt.Fprintf(log, "%s: %v (profiling off)\n", APP_NAME, err)
		return func() {}
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintf(log, "%s: %s: %v (profiling off)\n", APP_NAME, envPprof, err)
		return func() {}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	profiling.mu.Lock()
	profiling.srv, profiling.addr = srv, ln.Addr().String()
	profiling.mu.Unlock()
	fmt.Fprintf(log, "%s: %s: pprof on http://%s/debug/pprof/\n", APP_NAME, envPprof, ln.Addr())
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintf(log, "%s: %s: %v\n", APP_NAME, envPprof, err)
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = srv.Shutdown(ctx)
			profiling.mu.Lock()
			if profiling.srv == srv {
				profiling.srv, profiling.addr = nil, ""
			}
			profiling.mu.Unlock()
		})
	}
}

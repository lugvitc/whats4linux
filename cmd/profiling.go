package cmd

// profiling.go: opt-in runtime profiling for memory investigations.
//
//	W4L_PPROF=127.0.0.1:6060 whats4linux   # net/http/pprof on loopback only
//
// Off by default. The pprof server only listens on a loopback address,
// answers only requests addressed to a loopback name (a DNS-rebinding web
// page sends its own) and serves nothing but /debug/pprof/: profiles show
// goroutine stacks, allocation sites and the command line. The Go
// runtime's own GOMEMLIMIT bounds the heap.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/pprof"
	"strconv"
	"strings"
	"sync"
	"time"
)

// envPprof is the environment variable of the profiling hook.
const envPprof = "W4L_PPROF"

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

// loopbackHost reports whether a request's Host (name or IP, optional
// port) is localhost or a loopback address.
func loopbackHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else {
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// loopbackOnly refuses requests whose Host is not a loopback name.
func loopbackOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r.Host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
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

// startProfiling starts the W4L_PPROF server when it is set (problems are
// reported to log; the app runs anyway). stop (idempotent) shuts it down.
func startProfiling(lookup func(string) (string, bool), log io.Writer) (stop func()) {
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
	srv := &http.Server{Handler: loopbackOnly(mux), ReadHeaderTimeout: 10 * time.Second}
	profiling.mu.Lock()
	profiling.srv, profiling.addr = srv, ln.Addr().String()
	profiling.mu.Unlock()
	fmt.Fprintf(log, "%s: warning: %s: profiling server on http://%s/debug/pprof/ "+
		"(local programs can read goroutine stacks, allocation sites and the command line)\n", APP_NAME, envPprof, ln.Addr())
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

package desktop

import (
	"path/filepath"
	"strings"
)

// TemporaryExecutable reports whether p lies in the temp dir or is a
// `go run` binary.
func TemporaryExecutable(p string, getenv func(string) string) bool {
	if goRun(p) {
		return true
	}
	tmp := getenv("TMPDIR")
	if !filepath.IsAbs(tmp) {
		tmp = "/tmp"
	}
	tmps := []string{filepath.Clean(tmp)}
	if r, err := filepath.EvalSymlinks(tmp); err == nil {
		tmps = append(tmps, r)
	}
	for _, t := range tmps {
		if rel, err := filepath.Rel(t, p); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			return true
		}
	}
	return false
}

// goRun reports whether p has the layout `go run` builds into:
// a "go-build<digits>" work directory (under GOTMPDIR or the temp dir),
// then the binary as <…>/exe/<name>. A directory merely named
// "go-build…" (go-build-tools, go-builder, the build cache "go-build")
// does not count.
func goRun(p string) bool {
	els := strings.Split(filepath.ToSlash(p), "/")
	n := len(els)
	if n < 3 || els[n-2] != "exe" || els[n-1] == "" {
		return false
	}
	for _, el := range els[:n-2] {
		if digits, ok := strings.CutPrefix(el, "go-build"); ok && digits != "" && strings.Trim(digits, "0123456789") == "" {
			return true
		}
	}
	return false
}

// execReserved are the characters that force quoting in an Exec argument
// (Desktop Entry spec, "The Exec key").
const execReserved = " \t\n\"'\\><~|&;$*?#()`"

// ExecCommand returns a desktop Exec value for an absolute executable.
// GLib checks the program exists before expanding %% into %, and the
// desktop spec forbids '=' in the program name. In those two cases only,
// pass the path as a separate argument to a fixed command. Never splice
// the filename into shell code.
func ExecCommand(path string) string {
	arg := QuoteExecArg(path)
	if strings.ContainsAny(path, "%=") {
		return "/bin/sh -c " + QuoteExecArg(`exec "$0"`) + " " + arg
	}
	return arg
}

// QuoteExecArg encodes one Exec argument: quoted when it has reserved
// characters (inside quotes " ` $ \ are backslash-escaped), then every %
// doubled (field codes), then string-escaped for the key file (\ → \\,
// newline/tab/CR → \n \t \r).
func QuoteExecArg(s string) string {
	if s == "" {
		s = `""`
	} else if strings.ContainsAny(s, execReserved) {
		var q strings.Builder
		q.WriteByte('"')
		for i := 0; i < len(s); i++ { // bytes: the escaped characters are ASCII
			if strings.IndexByte("\"`$\\", s[i]) >= 0 {
				q.WriteByte('\\')
			}
			q.WriteByte(s[i])
		}
		q.WriteByte('"')
		s = q.String()
	}
	s = strings.ReplaceAll(s, "%", "%%")
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\t", `\t`, "\r", `\r`).Replace(s)
}

package i18n

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// lintDirs are the packages whose T/Tf/N calls must name their msgid
// literally; usedDirs also contribute msgids (string literals) for the
// stale-key check.
var (
	lintDirs = []string{"../ui/gtk", "../view", "../notify"}
	usedDirs = []string{"../ui/gtk", "../view", "../notify", "../backend"}
)

// msgidFields are struct fields that carry msgids by contract (the gtkui
// registry: registrations pass English source strings which the UI
// translates when it renders them), so i18n.T(x.Label) is fine.
var msgidFields = map[string]bool{
	"Label": true, "Title": true, "Tooltip": true, "SearchPlaceholder": true,
	"Description": true, "Placeholder": true, "Detail": true, "OnLabel": true,
}

// dynamicMsgids are reviewed call sites that pass a msgid computed at run
// time from a fixed set of literals (file → expressions as printed).
var dynamicMsgids = map[string][]string{
	"app.go": {"logoutFailureToast(err)"},
}

// lintSource is one parsed package directory.
type lintSource struct {
	fset   *token.FileSet
	files  map[string]*ast.File // path → file (non-test .go files)
	consts map[string]string    // package-level string constants
}

func parseLintDir(t *testing.T, dir string) lintSource {
	t.Helper()
	src := lintSource{fset: token.NewFileSet(), files: map[string]*ast.File{}, consts: map[string]string{}}
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatalf("no Go files in %s", dir)
	}
	for _, p := range paths {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(src.fset, p, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", p, err)
		}
		src.files[p] = f
	}
	// Package-level constants (two passes so constants defined from
	// other constants resolve regardless of file order).
	for range 2 {
		for _, f := range src.files {
			for _, d := range f.Decls {
				gd, ok := d.(*ast.GenDecl)
				if !ok || gd.Tok != token.CONST {
					continue
				}
				for _, spec := range gd.Specs {
					vs := spec.(*ast.ValueSpec)
					for i, name := range vs.Names {
						if i < len(vs.Values) {
							if s, ok := src.constString(vs.Values[i]); ok {
								src.consts[name.Name] = s
							}
						}
					}
				}
			}
		}
	}
	return src
}

// constString evaluates a msgid expression made of string literals,
// package constants and "+".
func (s lintSource) constString(e ast.Expr) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind != token.STRING {
			return "", false
		}
		str, err := strconv.Unquote(v.Value)
		return str, err == nil
	case *ast.Ident:
		str, ok := s.consts[v.Name]
		return str, ok
	case *ast.ParenExpr:
		return s.constString(v.X)
	case *ast.BinaryExpr:
		if v.Op != token.ADD {
			return "", false
		}
		a, ok1 := s.constString(v.X)
		b, ok2 := s.constString(v.Y)
		return a + b, ok1 && ok2
	}
	return "", false
}

// i18nCall reports whether call is i18n.T/Tf/N and how many leading
// arguments are msgids.
func i18nCall(call *ast.CallExpr) (string, int) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", 0
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != "i18n" {
		return "", 0
	}
	switch sel.Sel.Name {
	case "T", "Tf":
		return sel.Sel.Name, 1
	case "N":
		return "N", 2
	}
	return "", 0
}

func exprString(fset *token.FileSet, e ast.Expr) string {
	var b strings.Builder
	_ = printer.Fprint(&b, fset, e)
	return b.String()
}

// lintFile returns the problems of one file: non-literal msgids that are
// neither registered-label fields nor reviewed dynamic call sites.
func (s lintSource) lintFile(path string, f *ast.File) []string {
	var probs []string
	base := filepath.Base(path)
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		name, nids := i18nCall(call)
		if nids == 0 {
			return true
		}
		if len(call.Args) < nids {
			probs = append(probs, s.fset.Position(call.Pos()).String()+": i18n."+name+" without a msgid")
			return true
		}
		for _, arg := range call.Args[:nids] {
			if _, ok := s.constString(arg); ok {
				continue
			}
			if sel, ok := arg.(*ast.SelectorExpr); ok && msgidFields[sel.Sel.Name] {
				continue
			}
			if slices.Contains(dynamicMsgids[base], exprString(s.fset, arg)) {
				continue
			}
			probs = append(probs, s.fset.Position(arg.Pos()).String()+": i18n."+name+" msgid is not a literal: "+exprString(s.fset, arg))
		}
		return true
	})
	return probs
}

// usedStrings collects every string literal and string constant value
// of the source (a superset of the msgids).
func (s lintSource) usedStrings(into map[string]bool) {
	for _, v := range s.consts {
		into[v] = true
	}
	for _, f := range s.files {
		ast.Inspect(f, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if str, err := strconv.Unquote(lit.Value); err == nil {
					into[str] = true
				}
			}
			return true
		})
	}
}

// staleKeys lists the catalog keys no source string uses (a plural key
// is used when both forms are).
func staleKeys(catalog map[string]string, used map[string]bool) []string {
	var stale []string
	for k := range catalog {
		if one, other, plural := strings.Cut(k, pluralSep); plural {
			if used[one] && used[other] {
				continue
			}
		} else if used[k] {
			continue
		}
		stale = append(stale, k)
	}
	slices.Sort(stale)
	return stale
}

// catalogKeys collects the catalog keys of the i18n calls in f: the msgid,
// or both forms of i18n.N.
func (s lintSource) catalogKeys(f *ast.File, into map[string]bool) {
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		_, nids := i18nCall(call)
		if nids == 0 || len(call.Args) < nids {
			return true
		}
		ids := make([]string, nids)
		for i, a := range call.Args[:nids] {
			if ids[i], ok = s.constString(a); !ok {
				return true
			}
		}
		into[strings.Join(ids, pluralSep)] = true
		return true
	})
}

// A catalog may be incomplete: a missing text shows in English. go test -v
// lists what each language lacks.
func TestCatalogLint(t *testing.T) {
	var probs []string
	keys := map[string]bool{} // of the lint dirs
	for _, dir := range lintDirs {
		src := parseLintDir(t, dir)
		for p, f := range src.files {
			probs = append(probs, src.lintFile(p, f)...)
			src.catalogKeys(f, keys)
		}
	}
	slices.Sort(probs)
	for _, p := range probs {
		t.Error(p)
	}

	used := map[string]bool{}
	for _, dir := range usedDirs {
		parseLintDir(t, dir).usedStrings(used)
	}
	for tag, l := range langs {
		if l == english {
			continue
		}
		if stale := staleKeys(l.catalog, used); len(stale) > 0 {
			t.Errorf("catalog %q has stale keys (no source uses them): %q", tag, stale)
		}
		var missing []string
		for id := range keys {
			if l.catalog[id] == "" {
				missing = append(missing, id)
			}
		}
		slices.Sort(missing)
		t.Logf("catalog %q translates %d of %d texts; missing: %q", tag, len(keys)-len(missing), len(keys), missing)
	}
}

// TestCatalogLintRules checks the lint itself on synthetic source.
func TestCatalogLintRules(t *testing.T) {
	dir := t.TempDir()
	src := `package x
const a = "A"
const b = a + " B"
type item struct{ Label string; Other string }
func f(it item, s string, err error) {
	_ = i18n.T("ok")
	_ = i18n.T(a)
	_ = i18n.T(b + "!")
	_ = i18n.T(("p"))
	_ = i18n.Tf("%d x", 1)
	_ = i18n.N("one", "many", 2)
	_ = i18n.T(it.Label)
	_ = i18n.T(s)
	_ = i18n.T(it.Other)
	_ = i18n.N("one", s, 2)
	_ = i18n.T(1)
	_ = i18n.T("a" - "b")
	_ = i18n.T()
	_ = i18n.Other(s)
	_ = other.T(s)
	_ = i18n.T(logoutFailureToast(err))
	_ = T(s)
}
`
	if err := os.WriteFile(filepath.Join(dir, "app.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skip_test.go"), []byte("package x\nfunc g(s string) { i18n.T(s) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := parseLintDir(t, dir)
	var probs []string
	for p, f := range s.files {
		probs = append(probs, s.lintFile(p, f)...)
	}
	want := []string{"i18n.T msgid is not a literal: s", "i18n.T msgid is not a literal: it.Other",
		"i18n.N msgid is not a literal: s", "i18n.T msgid is not a literal: 1",
		`i18n.T msgid is not a literal: "a" - "b"`, "i18n.T without a msgid"}
	if len(probs) != len(want) {
		t.Fatalf("got %d problems %q, want %d", len(probs), probs, len(want))
	}
	for _, w := range want {
		if !slices.ContainsFunc(probs, func(p string) bool { return strings.HasSuffix(p, w) }) {
			t.Errorf("missing %q in %q", w, probs)
		}
	}
	if s.consts["b"] != "A B" {
		t.Fatalf("consts %v", s.consts)
	}

	keys := map[string]bool{}
	s.catalogKeys(s.files[filepath.Join(dir, "app.go")], keys)
	if got := slices.Sorted(maps.Keys(keys)); !slices.Equal(got, []string{"%d x", "A", "A B!", "ok", "one\x00many", "p"}) {
		t.Fatalf("catalog keys %q", got)
	}

	used := map[string]bool{}
	s.usedStrings(used)
	cat := map[string]string{"ok": "x", "gone": "y", "one\x00many": "z", "one\x00lost": "w"}
	if got := staleKeys(cat, used); !slices.Equal(got, []string{"gone", "one\x00lost"}) {
		t.Fatalf("stale %q", got)
	}
}

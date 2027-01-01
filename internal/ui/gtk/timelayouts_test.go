package gtkui

import (
	"go/ast"
	"go/build"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The check behind TestNoPrivateTimeLayouts: it reads the Go sources of a
// package with their types and lists every place that writes a time of
// day or a date in a form of its own, instead of view.Clock and view.Date:
//
//   - a call of time.Time's Format or AppendFormat, whatever holds the
//     layout (a literal, a constant, a variable, a constant of package time);
//   - the same call on a value whose type the check cannot resolve (a field
//     of a type from a package it does not load), when the layout is a
//     constant that time.Time.Format would rewrite;
//   - a call of time.Time's Hour, Minute or Clock: a clock taken apart to
//     be written by hand (fmt.Sprintf("%02d:%02d", t.Hour(), t.Minute()));
//   - String of a time.Weekday or time.Month: always English, unlike
//     view.WeekdayName and view.MonthName.
//
// Format functions and methods of anything else (textfmt.Format,
// currency.Format, a Format method of an own type) are not its business.

// tlFinding is one such place.
type tlFinding struct {
	file string // base name of the source file
	fn   string // the function it is in ("" outside functions)
	what string // the layout, the expression that holds it, or the method called
}

func (f tlFinding) String() string { return f.file + ": " + f.fn + ": " + f.what }

// tlLoader type-checks packages from source for the check. It resolves
// what the check needs (package time, and the packages of this module)
// and gives every other import an empty stand-in. What then cannot be
// resolved has no type; the type errors are dropped.
type tlLoader struct {
	fset   *token.FileSet
	module string // the module's import path
	root   string // the module's directory
	pkgs   map[string]*types.Package
}

// tlTimeSource is the outline of package time the check works with: its
// types with every method they have, the functions that make a Time and
// the layout constants with their values. It is built from the real
// package, so the check needs neither the Go sources nor the go command
// when the test runs (a test binary built with -trimpath knows no GOROOT).
func tlTimeSource() string {
	var b strings.Builder
	b.WriteString("package time\n\n")
	b.WriteString("type (\n\tTime struct{}\n\tLocation struct{}\n\tDuration int64\n\tMonth int\n\tWeekday int\n)\n\n")
	for name, v := range map[string]string{
		"Layout": time.Layout, "ANSIC": time.ANSIC, "UnixDate": time.UnixDate, "RubyDate": time.RubyDate,
		"RFC822": time.RFC822, "RFC822Z": time.RFC822Z, "RFC850": time.RFC850, "RFC1123": time.RFC1123, "RFC1123Z": time.RFC1123Z,
		"RFC3339": time.RFC3339, "RFC3339Nano": time.RFC3339Nano, "Kitchen": time.Kitchen,
		"Stamp": time.Stamp, "StampMilli": time.StampMilli, "StampMicro": time.StampMicro, "StampNano": time.StampNano,
		"DateTime": time.DateTime, "DateOnly": time.DateOnly, "TimeOnly": time.TimeOnly,
	} {
		b.WriteString("const " + name + " = " + strconv.Quote(v) + "\n")
	}
	b.WriteString("\nconst (\n\tNanosecond Duration = 1\n\tMicrosecond = 1000 * Nanosecond\n\tMillisecond = 1000 * Microsecond\n\tSecond = 1000 * Millisecond\n\tMinute = 60 * Second\n\tHour = 60 * Minute\n)\n\n")
	b.WriteString("var UTC, Local *Location\n\n")
	b.WriteString("func Now() Time\nfunc Date(year int, month Month, day, hour, min, sec, nsec int, loc *Location) Time\n")
	b.WriteString("func Unix(sec, nsec int64) Time\nfunc UnixMilli(msec int64) Time\nfunc UnixMicro(usec int64) Time\n")
	b.WriteString("func Since(t Time) Duration\nfunc Until(t Time) Duration\n")
	b.WriteString("func Parse(layout, value string) (Time, error)\nfunc ParseInLocation(layout, value string, loc *Location) (Time, error)\n")
	b.WriteString("func FixedZone(name string, offset int) *Location\nfunc LoadLocation(name string) (*Location, error)\n\n")
	// Methods of T keep their value receiver: a chain like t.Local().Format
	// calls them on values that have no address.
	for _, typ := range []reflect.Type{
		reflect.TypeFor[time.Time](), reflect.TypeFor[*time.Time](), reflect.TypeFor[*time.Location](),
		reflect.TypeFor[time.Duration](), reflect.TypeFor[time.Month](), reflect.TypeFor[time.Weekday](),
	} {
		recv := typ.String()
		for i := range typ.NumMethod() {
			m := typ.Method(i)
			if typ.Kind() == reflect.Pointer {
				if _, onValue := typ.Elem().MethodByName(m.Name); onValue {
					continue
				}
			}
			var in, out []string
			for j := 1; j < m.Type.NumIn(); j++ { // 0 is the receiver
				in = append(in, m.Type.In(j).String())
			}
			for j := range m.Type.NumOut() {
				out = append(out, m.Type.Out(j).String())
			}
			b.WriteString(strings.ReplaceAll("func ("+recv+") "+m.Name+"("+strings.Join(in, ", ")+") ("+strings.Join(out, ", ")+")\n", "time.", ""))
		}
	}
	return b.String()
}

// newTLLoader is a loader for the module the test runs in (its package
// directory is three levels below the module's).
func newTLLoader(t *testing.T) *tlLoader {
	t.Helper()
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^module\s+(\S+)`).FindSubmatch(mod)
	if m == nil {
		t.Fatal("go.mod names no module")
	}
	l := &tlLoader{fset: token.NewFileSet(), module: string(m[1]), root: root, pkgs: map[string]*types.Package{}}
	f, err := parser.ParseFile(l.fset, "time.go", tlTimeSource(), parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("outline of package time: %v", err)
	}
	var errs []error
	conf := types.Config{Importer: l, Error: func(err error) { errs = append(errs, err) }, IgnoreFuncBodies: true}
	if l.pkgs["time"], _ = conf.Check("time", l.fset, []*ast.File{f}, nil); len(errs) > 0 {
		t.Fatalf("outline of package time: %v", errs)
	}
	return l
}

// Import implements types.Importer.
func (l *tlLoader) Import(p string) (*types.Package, error) {
	if pkg, ok := l.pkgs[p]; ok {
		return pkg, nil
	}
	var pkg *types.Package
	switch {
	case p == "unsafe":
		pkg = types.Unsafe
	case strings.HasPrefix(p, l.module+"/"):
		files, err := l.parseDir(filepath.Join(l.root, strings.TrimPrefix(p, l.module+"/")))
		if err == nil && len(files) > 0 {
			pkg, _ = l.check(p, files, false)
		}
	}
	if pkg == nil {
		pkg = tlStandIn(p)
	}
	l.pkgs[p] = pkg
	return pkg, nil
}

// tlStandIn is an empty package for an import the check does not look
// into. Its name is the last element of the path (the one before a
// version element: ".../gtk/v4" is gtk).
func tlStandIn(p string) *types.Package {
	name := path.Base(p)
	if regexp.MustCompile(`^v[0-9]+$`).MatchString(name) {
		name = path.Base(path.Dir(p))
	}
	pkg := types.NewPackage(p, name)
	pkg.MarkComplete()
	return pkg
}

// parseDir parses the Go files of dir that belong to this build, without
// the tests.
func (l *tlLoader) parseDir(dir string) ([]*ast.File, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if ok, err := build.Default.MatchFile(dir, name); err != nil || !ok {
			continue
		}
		f, err := parser.ParseFile(l.fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, nil
}

// check type-checks files as package importPath; bodies says whether the
// function bodies are checked too (they are not needed of a package that
// is only imported).
func (l *tlLoader) check(importPath string, files []*ast.File, bodies bool) (*types.Package, *types.Info) {
	info := &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	conf := types.Config{Importer: l, Error: func(error) {}, FakeImportC: true, IgnoreFuncBodies: !bodies}
	pkg, _ := conf.Check(importPath, l.fset, files, info)
	return pkg, info
}

// scanDir lists the findings in the package in dir (a directory of this
// module).
func (l *tlLoader) scanDir(t *testing.T, dir string) []tlFinding {
	t.Helper()
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(l.root, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("%s is not in the module %s", dir, l.root)
	}
	files, err := l.parseDir(abs)
	if err != nil || len(files) == 0 {
		t.Fatalf("%s: %d Go files (%v)", dir, len(files), err)
	}
	_, info := l.check(l.module+"/"+filepath.ToSlash(rel), files, true)
	return l.findings(files, info)
}

// scanSource lists the findings in one source file given as text.
func (l *tlLoader) scanSource(t *testing.T, name, src string) []tlFinding {
	t.Helper()
	f, err := parser.ParseFile(l.fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	_, info := l.check("example.org/"+strings.TrimSuffix(name, ".go"), []*ast.File{f}, true)
	return l.findings([]*ast.File{f}, info)
}

func (l *tlLoader) findings(files []*ast.File, info *types.Info) []tlFinding {
	var out []tlFinding
	for _, f := range files {
		name := filepath.Base(l.fset.Position(f.Pos()).Filename)
		for _, d := range f.Decls {
			fn := ""
			if fd, ok := d.(*ast.FuncDecl); ok {
				fn = fd.Name.Name
			}
			ast.Inspect(d, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if what, found := tlPrivateLayout(info, call); found {
						out = append(out, tlFinding{name, fn, what})
					}
				}
				return true
			})
		}
	}
	return out
}

// tlPrivateLayout reports whether call writes a time in a form of its own
// (see the top of the file), and what it is written with.
func tlPrivateLayout(info *types.Info, call *ast.CallExpr) (what string, found bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	name := sel.Sel.Name
	if name != "Format" && name != "AppendFormat" && name != "Hour" && name != "Minute" && name != "Clock" && name != "String" {
		return "", false
	}
	if id, ok := sel.X.(*ast.Ident); ok {
		if _, pkg := info.Uses[id].(*types.PkgName); pkg {
			return "", false // a function of a package (textfmt.Format), not a method
		}
	}
	// The method the selector resolved to, if the check could resolve it.
	resolved, ofTime := false, ""
	if s := info.Selections[sel]; s != nil {
		if m, ok := s.Obj().(*types.Func); ok {
			resolved = true
			if recv := m.Type().(*types.Signature).Recv(); recv != nil {
				ofTime = tlTimeType(recv.Type())
			}
		}
	}
	if name == "String" {
		return ofTime + ".String()", ofTime == "Weekday" || ofTime == "Month"
	}
	if resolved && ofTime != "Time" {
		return "", false // the method of another type
	}
	switch name {
	case "Hour", "Minute", "Clock":
		// A resolved method of time.Time, or one of these names on a
		// value of an unresolved type.
		return name + "()", len(call.Args) == 0
	}
	i := 0 // the layout argument
	if name == "AppendFormat" {
		i = 1
	}
	if len(call.Args) <= i {
		return "", false
	}
	layout, isConst := "", false
	if tv, ok := info.Types[call.Args[i]]; ok && tv.Value != nil && tv.Value.Kind() == constant.String {
		layout, isConst = constant.StringVal(tv.Value), true
	}
	switch {
	case resolved && isConst:
		return strconv.Quote(layout), true
	case resolved:
		return types.ExprString(call.Args[i]), true
	case isConst && tlIsLayout(layout):
		return strconv.Quote(layout), true
	}
	return "", false
}

// tlTimeType is the name of t (or of what it points to) in package time, ""
// for any other type.
func tlTimeType(t types.Type) string {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || n.Obj().Pkg() == nil || n.Obj().Pkg().Path() != "time" {
		return ""
	}
	return n.Obj().Name()
}

// tlIsLayout reports whether s is a layout for time.Time.Format: whether
// formatting a time with it gives anything but s itself. (Two times: "PM"
// is a layout that an afternoon leaves as it is.)
func tlIsLayout(s string) bool {
	z := time.FixedZone("X", 9*3600)
	return time.Date(2001, time.February, 3, 16, 5, 7, 8, z).Format(s) != s || time.Date(2001, time.February, 3, 4, 5, 7, 8, z).Format(s) != s
}

// TestTimeLayoutCheck: the check finds private time layouts and leaves
// every other Format alone.
func TestTimeLayoutCheck(t *testing.T) {
	const head = `package p

import (
	"fmt"
	"strconv"
	"time"

	"example.org/currency"
	"example.org/model"
	"example.org/phonenumbers"
	"example.org/textfmt"
	"example.org/view"
)

var _, _ = fmt.Sprint, strconv.Itoa

`
	cases := []struct {
		name string
		src  string
		want []string // the findings' "function: what", in source order
	}{
		// --- private layouts: found ---
		{"a literal layout", `func f(t time.Time) string { return t.Format("15:04") }`, []string{`f: "15:04"`}},
		{"a 12-hour literal", `func f(t time.Time) string { return t.Format("3:04 PM") }`, []string{`f: "3:04 PM"`}},
		{"a date literal", `func f(t time.Time) string { return t.Format("02/01/2006") }`, []string{`f: "02/01/2006"`}},
		{"a layout constant of package time", `func f(t time.Time) string { return t.Format(time.Kitchen) }`, []string{`f: "3:04PM"`}},
		{"a named constant", "const stampFmt = \"15:04\"\nfunc f(t time.Time) string { return t.Format(stampFmt) }", []string{`f: "15:04"`}},
		{"a constant built from parts", "const hm = \"15\" + \":04\"\nfunc f(t time.Time) string { return t.Format(hm) }", []string{`f: "15:04"`}},
		{"a variable that holds the layout", "var stampFmt = \"15:04\"\nfunc f(t time.Time) string { return t.Format(stampFmt) }", []string{`f: stampFmt`}},
		{"a layout passed in", `func f(t time.Time, layout string) string { return t.Format(layout) }`, []string{`f: layout`}},
		{"AppendFormat", `func f(t time.Time) []byte { return t.AppendFormat(nil, "15:04") }`, []string{`f: "15:04"`}},
		{"a pointer to a time", `func f(t *time.Time) string { return t.Format("Jan 2") }`, []string{`f: "Jan 2"`}},
		{"a chain of time methods", `func f() string { return time.Now().Local().Format("Mon 15:04") }`, []string{`f: "Mon 15:04"`}},
		{"a chain ending in AppendFormat with a variable", `func f(t time.Time, layout string) []byte { return t.UTC().Add(time.Hour).AppendFormat(nil, layout) }`, []string{`f: layout`}},
		{"a time made inside a call the check cannot resolve", `func f(m model.Message, layout string) { m.Show(string(time.Unix(m.Sec, 0).In(time.UTC).AppendFormat(nil, layout))) }`, []string{`f: layout`}},
		{"a time embedded in an own type", "type stamp struct{ time.Time }\nfunc f(s stamp) string { return s.Format(\"15:04\") }", []string{`f: "15:04"`}},
		{"a field of an own type", "type row struct{ at time.Time }\nfunc f(r row) string { return r.at.Format(\"2 Jan\") }", []string{`f: "2 Jan"`}},
		{"a field of a type the check cannot resolve", `func f(m model.Message) string { return m.At.Format("2 Jan 2006") }`, []string{`f: "2 Jan 2006"`}},
		{"the same with a constant of package time", `func f(m model.Message) string { return m.At.Format(time.RFC1123) }`, []string{`f: "Mon, 02 Jan 2006 15:04:05 MST"`}},
		{"the same with AppendFormat", `func f(m model.Message) []byte { return m.At.AppendFormat(nil, "15:04") }`, []string{`f: "15:04"`}},
		{"outside a function", `var show = func(t time.Time) string { return t.Format("15:04") }`, []string{`: "15:04"`}},
		{"hour and minute written by hand", `func f(t time.Time) string { return fmt.Sprintf("%02d:%02d", t.Hour(), t.Minute()) }`, []string{`f: Hour()`, `f: Minute()`}},
		{"the same through variables", "func f(t time.Time) string {\n\th, m := t.Hour(), t.Minute()\n\treturn strconv.Itoa(h) + \":\" + strconv.Itoa(m)\n}", []string{`f: Hour()`, `f: Minute()`}},
		{"the same with Clock", "func f(t time.Time) string {\n\th, m, _ := t.Clock()\n\treturn fmt.Sprint(h, \":\", m)\n}", []string{`f: Clock()`}},
		{"the same on a type the check cannot resolve", `func f(m model.Message) string { return fmt.Sprintf("%d:%02d", m.At.Hour(), m.At.Minute()) }`, []string{`f: Hour()`, `f: Minute()`}},

		// --- not a private time layout: left alone ---
		{"a Format function of a text package", `func f(shipment model.Message, ents []model.Entity) string { return textfmt.Format(shipment.Text, ents) }`, nil},
		{"a Format function taking money", `func f(amountMoney int) string { return currency.Format(amountMoney) }`, nil},
		{"a Format function taking a named format", `func f(num string) string { return phonenumbers.Format(num, phonenumbers.RFC3966) }`, nil},
		{"a Format method of an own type", "type grid struct{}\nfunc (grid) Format(col string) string { return col }\nfunc f(table grid, cols [20]string) string { return table.Format(cols[15]) }", nil},
		{"the same with a literal that looks like a layout", "type grid struct{}\nfunc (grid) Format(col string) string { return col }\nfunc f(table grid) string { return table.Format(\"15:04\") }", nil},
		{"a Format method of an unresolved type, no layout", `func f(m model.Message) string { return m.Template.Format("%d items") }`, nil},
		{"the same with a format that is not constant", `func f(m model.Message, pattern string) string { return m.Template.Format(pattern) }`, nil},
		{"a duration written by hand", `func f(d time.Duration) string { return fmt.Sprintf("%d:%02d", int(d.Minutes()), int(d.Seconds())%60) }`, nil},
		{"seconds as minutes and seconds", `func f(secs int) string { return fmt.Sprintf("%d:%02d", secs/60, secs%60) }`, nil},
		{"numbers", `func f(n int64) string { return strconv.FormatInt(n, 10) + strconv.Itoa(15) }`, nil},
		{"reading a time", `func f(s string) (time.Time, error) { return time.Parse("2006-01-02", s) }`, nil},
		{"a weekday's name", `func f(t time.Time) string { return t.Weekday().String() }`, []string{`f: Weekday.String()`}},
		{"a month's name", `func f(m time.Month) string { return m.String()[:3] }`, []string{`f: Month.String()`}},
		{"String of a duration, an own type, an unresolved one", "type day int\nfunc (day) String() string { return \"\" }\nfunc f(d time.Duration, o day, m model.Message) string { return d.String() + o.String() + m.At.String() }", nil},
		{"the shared formatters", `func f(t time.Time) string { return view.Date(t) + " " + view.Clock(t) }`, nil},
		{"arithmetic on times", `func f(t, u time.Time) float64 { return t.Add(time.Hour).Sub(u).Hours() + float64(t.Unix()) }`, nil},
		{"an Hour method of an own type", "type shift struct{}\nfunc (shift) Hour() int { return 8 }\nfunc f(s shift) int { return s.Hour() }", nil},
		{"an Hour function of a package", `func f() int { return view.Hour() }`, nil},
		{"Minute with an argument", `func f(m model.Message) int { return m.Plan.Minute(3) }`, nil},
	}
	l := newTLLoader(t)
	for i, c := range cases {
		var got []string
		for _, f := range l.scanSource(t, "case"+strconv.Itoa(i)+".go", head+c.src+"\n") {
			got = append(got, f.fn+": "+f.what)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s:\n\t%s\n\tfound %q, want %q", c.name, strings.ReplaceAll(c.src, "\n", "\n\t"), got, c.want)
		}
	}
	for s, want := range map[string]bool{
		"15:04": true, "3:04 pm": true, "2/1/2006": true, "Mon, Jan 2": true, "PM": true, "03": true, "2006-01-02T15:04:05Z07:00": true,
		"": false, "%d items": false, "hello": false, "%s (%s)": false,
	} {
		if tlIsLayout(s) != want {
			t.Errorf("tlIsLayout(%q) = %v", s, !want)
		}
	}
}

// TestNoPrivateTimeLayouts: no UI, formatting or backend source writes a
// time of day or a date in a form of its own: they call view.Clock and
// view.Date, so the form can be changed in one place
// (view.TwentyFourHourClock). The places that may are listed with their
// reason, and must still exist.
func TestNoPrivateTimeLayouts(t *testing.T) {
	allowed := map[string]string{
		`view/time.go: clock: "3:04 pm"`: "view.Clock itself",
		`view/time.go: clock: "15:04"`:   "view.Clock itself",
		`view/time.go: Date: "2/1/2006"`: "view.Date itself",

		`view/rows.go: DaySeparator: "2006-01-02"`: "the key of a day-separator row, never shown",

		// The end-time editor of the poll dialog: an hour field, a minute
		// field and an AM/PM button to type into, not a time that is shown.
		`gtk/poll_dialog.go: build: "03"`:     "poll end-time editor, hour field",
		`gtk/poll_dialog.go: build: "04"`:     "poll end-time editor, minute field",
		`gtk/poll_dialog.go: build: "PM"`:     "poll end-time editor, AM/PM button",
		`gtk/poll_dialog.go: build: Hour()`:   "poll end-time editor, reading the fields back",
		`gtk/poll_dialog.go: build: Minute()`: "poll end-time editor, reading the fields back",

		// Event date picker, editable clock fields and calendar export.
		`gtk/events_create.go: defaultEventStart: Hour()`:          "round the suggested start to the next hour",
		`gtk/events_create.go: read: Hour()`:                       "validate the event time, including DST gaps",
		`gtk/events_create.go: read: Minute()`:                     "validate the event time, including DST gaps",
		`gtk/events_create.go: timePicker: Hour()`:                 "set the picker hour",
		`gtk/events_create.go: timePicker: Minute()`:               "set the picker minute",
		`gtk/event_calendar.go: eventCalendar: "20060102T150405Z"`: "RFC 5545 iCalendar UTC timestamp",

		// Event invites and scheduled calls are persisted as text.
		`backend/convert_extra.go: eventTime: "Mon, Jan 2 · 3:04 PM"`: "stored text of a scheduled call",
	}
	l := newTLLoader(t)
	found := map[string]bool{}
	for _, dir := range []string{".", "../../view", "../../backend"} {
		abs, _ := filepath.Abs(dir)
		for _, f := range l.scanDir(t, dir) {
			key := filepath.Base(abs) + "/" + f.String()
			found[key] = true
			if allowed[key] == "" {
				t.Errorf("%s writes a time in a form of its own: use view.Clock, Date, WeekdayName or MonthName", key)
			}
		}
	}
	for key, why := range allowed {
		if !found[key] {
			t.Errorf("%s (%s) is allowed but no longer there: drop it from the list", key, why)
		}
	}
}

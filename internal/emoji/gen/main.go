//go:build ignore

// Command gen converts the Unicode emoji-test.txt (Emoji 15.1) and the CLDR 44
// English annotations into internal/emoji/data/emoji.tsv.
//
// Usage (from the repository root):
//
//	go run ./internal/emoji/gen/main.go          # download from unicode.org / unicode-org GitHub
//	go run ./internal/emoji/gen/main.go -src DIR # use emoji-test.txt, en.xml, en-derived.xml in DIR
//
// Every input is verified against the pinned SHA-256 sums below before it is
// parsed; a mismatch aborts without writing anything. Inputs are untrusted:
// they are size-capped and every output field is validated.
//
// Output (one emoji per line, emoji-test order):
//
//	category \t char \t name \t keywords (|-separated) \t toned (5 |-separated sequences or empty)
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type source struct {
	file   string // name inside -src
	url    string
	sha256 string
}

var (
	srcEmojiTest = source{
		"emoji-test.txt",
		"https://www.unicode.org/Public/emoji/15.1/emoji-test.txt",
		"d876ee249aa28eaa76cfa6dfaa702847a8d13b062aa488d465d0395ee8137ed9",
	}
	srcAnnotations = source{
		"en.xml",
		"https://raw.githubusercontent.com/unicode-org/cldr/release-44/common/annotations/en.xml",
		"13db8bb0a85a1ab9c46dd70f6170d72e7938063eb04cb2ee65e46d0378cfebf6",
	}
	srcDerived = source{
		"en-derived.xml",
		"https://raw.githubusercontent.com/unicode-org/cldr/release-44/common/annotationsDerived/en.xml",
		"cfcadefede165fdad566f32894d4a7975a0bce76ca3d6758a5f8f448e550e6b2",
	}
)

const maxInput = 8 << 20 // generous cap; real inputs are < 1 MiB

// Category numbers match emoji.Category (Recent = 0 is never written).
var groupCategory = map[string]int{
	"Smileys & Emotion": 1,
	"People & Body":     1,
	"Animals & Nature":  2,
	"Food & Drink":      3,
	"Travel & Places":   4,
	"Activities":        5,
	"Objects":           6,
	"Symbols":           7,
	"Flags":             8,
}

func main() {
	src := flag.String("src", "", "directory with pre-downloaded inputs (optional)")
	out := flag.String("out", filepath.Join("internal", "emoji", "data", "emoji.tsv"), "output file")
	flag.Parse()
	if err := run(*src, *out); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}

func run(srcDir, out string) error {
	testData, err := fetch(srcDir, srcEmojiTest)
	if err != nil {
		return err
	}
	ann, err := fetch(srcDir, srcAnnotations)
	if err != nil {
		return err
	}
	der, err := fetch(srcDir, srcDerived)
	if err != nil {
		return err
	}
	names, keywords := map[string]string{}, map[string][]string{}
	for _, b := range [][]byte{ann, der} {
		if err := parseAnnotations(b, names, keywords); err != nil {
			return err
		}
	}
	list, err := parseEmojiTest(testData)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	missing := 0
	for _, e := range list {
		key := strings.ReplaceAll(e.char, "️", "")
		name := names[key]
		if name == "" {
			name = e.testName
			missing++
		}
		name = strings.ToLower(name)
		var kws []string
		for _, k := range keywords[key] {
			k = strings.ToLower(k)
			if k != name && !slices.Contains(kws, k) {
				kws = append(kws, k)
			}
		}
		for _, f := range append([]string{e.char, name}, append(kws, e.toned[:]...)...) {
			if !validField(f) {
				return fmt.Errorf("invalid field %q for %q", f, e.char)
			}
		}
		toned := ""
		if e.toned[0] != "" {
			toned = strings.Join(e.toned[:], "|")
		}
		fmt.Fprintf(&buf, "%d\t%s\t%s\t%s\t%s\n", e.cat, e.char, name, strings.Join(kws, "|"), toned)
	}
	if len(list) < 1800 {
		return fmt.Errorf("only %d emojis parsed", len(list))
	}
	tmp := out + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, out); err != nil {
		return err
	}
	fmt.Printf("wrote %s: %d emojis, %d bytes, %d without CLDR name\n", out, len(list), buf.Len(), missing)
	return nil
}

func validField(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsAny(s, "\t\n\r|")
}

func fetch(dir string, s source) ([]byte, error) {
	var b []byte
	var err error
	if dir != "" {
		b, err = readCapped(filepath.Join(dir, s.file))
	} else {
		b, err = download(s.url)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.file, err)
	}
	sum := sha256.Sum256(b)
	if got := hex.EncodeToString(sum[:]); got != s.sha256 {
		return nil, fmt.Errorf("%s: sha256 %s, want %s", s.file, got, s.sha256)
	}
	return b, nil
}

func readCapped(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return capRead(f)
}

func capRead(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxInput+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxInput {
		return nil, errors.New("input too large")
	}
	return b, nil
}

func download(url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return capRead(resp.Body)
}

type xmlAnnotation struct {
	CP   string `xml:"cp,attr"`
	Type string `xml:"type,attr"`
	Text string `xml:",chardata"`
}

type xmlLDML struct {
	Annotations []xmlAnnotation `xml:"annotations>annotation"`
}

func parseAnnotations(b []byte, names map[string]string, keywords map[string][]string) error {
	var doc xmlLDML
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = true
	// The DTD reference is not resolved; entities are the XML built-ins only.
	if err := dec.Decode(&doc); err != nil {
		return fmt.Errorf("annotations: %w", err)
	}
	for _, a := range doc.Annotations {
		cp := strings.ReplaceAll(a.CP, "️", "")
		text := strings.TrimSpace(a.Text)
		if cp == "" || text == "" {
			continue
		}
		if a.Type == "tts" {
			names[cp] = text
			continue
		}
		for _, k := range strings.Split(text, "|") {
			if k = strings.TrimSpace(k); k != "" {
				keywords[cp] = append(keywords[cp], k)
			}
		}
	}
	return nil
}

type entry struct {
	cat      int
	char     string
	testName string
	toned    [5]string
}

func isModifier(r rune) bool { return r >= 0x1F3FB && r <= 0x1F3FF }

// tone reports the single skin tone (1..5) used by seq, 0 when none, -1 when mixed.
func tone(seq string) int {
	t := 0
	for _, r := range seq {
		if !isModifier(r) {
			continue
		}
		n := int(r-0x1F3FB) + 1
		if t != 0 && t != n {
			return -1
		}
		t = n
	}
	return t
}

func strip(seq string) string {
	var sb strings.Builder
	for _, r := range seq {
		if r != 0xFE0F && !isModifier(r) {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func parseEmojiTest(b []byte) ([]*entry, error) {
	var list []*entry
	byKey := map[string]*entry{}
	type tonedSeq struct {
		seq string
		t   int
	}
	var toned []tonedSeq
	cat := -1
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := sc.Text()
		if g, ok := strings.CutPrefix(line, "# group: "); ok {
			c, known := groupCategory[strings.TrimSpace(g)]
			cat = -1
			if known {
				cat = c
			}
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields, comment, ok := strings.Cut(line, "#")
		if !ok {
			return nil, fmt.Errorf("malformed line %q", line)
		}
		cps, status, ok := strings.Cut(fields, ";")
		if !ok {
			return nil, fmt.Errorf("malformed line %q", line)
		}
		if strings.TrimSpace(status) != "fully-qualified" || cat < 0 {
			continue // Component group and non-RGI forms are dropped
		}
		var sb strings.Builder
		for _, h := range strings.Fields(cps) {
			v, err := strconv.ParseUint(h, 16, 32)
			if err != nil || !utf8.ValidRune(rune(v)) {
				return nil, fmt.Errorf("bad code point %q", h)
			}
			sb.WriteRune(rune(v))
		}
		seq := sb.String()
		switch t := tone(seq); {
		case t < 0:
			continue // mixed tones are not offered by the picker
		case t > 0:
			toned = append(toned, tonedSeq{seq, t})
			continue
		}
		// comment: " 😀 E1.0 grinning face"
		parts := strings.Fields(comment)
		if len(parts) < 3 {
			return nil, fmt.Errorf("malformed comment %q", comment)
		}
		e := &entry{cat: cat, char: seq, testName: strings.Join(parts[2:], " ")}
		key := strip(seq)
		if byKey[key] != nil {
			return nil, fmt.Errorf("duplicate base key for %q", seq)
		}
		byKey[key] = e
		list = append(list, e)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	dropped := 0
	for _, ts := range toned {
		e := byKey[strip(ts.seq)]
		if e == nil {
			dropped++
			continue
		}
		if e.toned[ts.t-1] != "" {
			return nil, fmt.Errorf("duplicate tone %d for %q", ts.t, e.char)
		}
		e.toned[ts.t-1] = ts.seq
	}
	for _, e := range list {
		n := 0
		for _, s := range e.toned {
			if s != "" {
				n++
			}
		}
		if n != 0 && n != 5 {
			return nil, fmt.Errorf("%q has %d of 5 tones", e.char, n)
		}
	}
	if dropped > 0 {
		fmt.Printf("dropped %d uniform-tone sequences without a base\n", dropped)
	}
	return list, nil
}

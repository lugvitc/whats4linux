// Package i18n translates user-visible UI strings.
//
// Message IDs are the English texts; English is built in with an empty
// catalog, so a missing translation shows the English text. Catalogs are
// registered at init time (internal/i18n/catalog_<tag>.go) and the active
// language is chosen once at startup with SetLanguage (a change applies
// after a restart; widgets are not relabelled live).
//
// All functions are safe for concurrent use: the current catalog sits
// behind an atomic pointer, so T/Tf/N never lock.
package i18n

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	xlanguage "golang.org/x/text/language"
)

// Language is a registered UI language.
type Language struct{ Tag, Name string } // Name in its own language

// ErrUnknownLanguage reports a SetLanguage tag that was never registered.
var ErrUnknownLanguage = errors.New("i18n: unknown language")

// pluralSep separates the singular and plural msgids (and translations) of
// a plural catalog entry: "singular\x00plural".
const pluralSep = "\x00"

// maxTagLen matches model.Settings.Validate's language limit.
const maxTagLen = 35

type language struct {
	Language
	catalog map[string]string // read-only after registration
}

var (
	english = &language{Language: Language{Tag: "en", Name: "English"}}

	mu      sync.Mutex // guards langs
	langs   = map[string]*language{"en": english}
	current atomic.Pointer[language]
)

func init() { current.Store(english) }

// T returns the translation of msgid (the English text) in the current
// language; a missing or empty translation returns msgid.
func T(msgid string) string {
	if s := current.Load().catalog[msgid]; s != "" {
		return s
	}
	return msgid
}

// Tf is fmt.Sprintf(T(msgid), args...).
func Tf(msgid string, args ...any) string { return fmt.Sprintf(T(msgid), args...) }

// N returns the form of a countable text for n: the catalog entry
// "singular\x00plural" holds "translatedSingular\x00translatedPlural"
// (an entry without the separator is used for every n). Without an entry
// the English rule applies: singular for n == 1, plural otherwise.
//
// Limitation: only two forms exist and the choice is always English's
// (n == 1). Languages with other rules (no plural, dual, Slavic
// few/many, Arabic's six forms) cannot be expressed exactly; their
// catalogs pick the best two forms or phrase texts to avoid counts
// ("Messages: %d"). Plural rules per language are a later extension.
func N(singular, plural string, n int) string {
	if s := current.Load().catalog[singular+pluralSep+plural]; s != "" {
		one, other, ok := strings.Cut(s, pluralSep)
		if !ok {
			return s
		}
		singular, plural = one, other
	}
	if n == 1 {
		return singular
	}
	return plural
}

// Register adds a language at init time. The catalog maps English msgids
// (and "singular\x00plural" keys, see N) to translations and is copied. It
// panics on an empty, invalid ([A-Za-z0-9-], at most 35 bytes) or duplicate
// tag, and on an empty name.
func Register(tag, name string, catalog map[string]string) {
	if !validTag(tag) {
		panic(fmt.Sprintf("i18n: invalid language tag %q", tag))
	}
	if name == "" {
		panic(fmt.Sprintf("i18n: language %q has no name", tag))
	}
	mu.Lock()
	defer mu.Unlock()
	if _, dup := langs[tag]; dup {
		panic(fmt.Sprintf("i18n: language %q registered twice", tag))
	}
	langs[tag] = &language{Language: Language{Tag: tag, Name: name}, catalog: maps.Clone(catalog)}
}

func validTag(tag string) bool {
	if tag == "" || len(tag) > maxTagLen {
		return false
	}
	for i := 0; i < len(tag); i++ {
		c := tag[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// SetLanguage switches to a registered language (exact tag match). An
// unknown tag returns ErrUnknownLanguage and keeps the current language.
func SetLanguage(tag string) error {
	mu.Lock()
	l, ok := langs[tag]
	mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownLanguage, tag)
	}
	current.Store(l)
	return nil
}

// DefaultTag is the built-in language (English), used when a setting is
// empty or names no registered language.
const DefaultTag = "en"

// englishNames maps English language names (lower case) to their tags:
// the old React app saved "English", "Spanish" or "French" as the
// language setting, and a hand-edited file may hold a name too.
var englishNames = map[string]string{
	"english": "en", "spanish": "es", "french": "fr", "german": "de", "italian": "it",
	"portuguese": "pt", "hindi": "hi", "arabic": "ar", "russian": "ru", "turkish": "tr",
}

// Normalize returns the language tag a saved setting means: a registered
// tag in any letter case is that tag, a registered language's own name
// or an English language name (any case) is its tag, and anything else
// comes back unchanged. Surrounding spaces are trimmed; "" stays "".
func Normalize(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	mu.Lock()
	defer mu.Unlock()
	if _, ok := langs[v]; ok {
		return v
	}
	for tag, l := range langs {
		if strings.EqualFold(tag, v) || strings.EqualFold(l.Name, v) {
			return tag
		}
	}
	if tag, ok := englishNames[strings.ToLower(v)]; ok {
		return tag
	}
	return v
}

// Resolve returns the registered language a saved language setting selects
// (Normalize, then an exact registered tag). Empty selects DefaultTag;
// a value naming no registered language returns DefaultTag and false.
func Resolve(v string) (tag string, ok bool) {
	tag = Normalize(v)
	if tag == "" {
		return DefaultTag, true
	}
	mu.Lock()
	_, ok = langs[tag]
	mu.Unlock()
	if !ok {
		return DefaultTag, false
	}
	return tag, true
}

// Match returns the registered language for locale names, the preferred one
// first ("de_AT.UTF-8", "pt_BR", "C"): the best for the first that has any. A
// close relative counts ("de_CH" finds "de", "nb_NO" finds "no"). Without any
// it is DefaultTag.
func Match(locales []string) string {
	known := Languages()
	tags := make([]xlanguage.Tag, len(known))
	for i, l := range known {
		tags[i] = xlanguage.Make(l.Tag)
	}
	matcher := xlanguage.NewMatcher(tags)
	for _, locale := range locales {
		if i := strings.IndexAny(locale, ".@"); i >= 0 {
			locale = locale[:i] // encoding, variant
		}
		tag, err := xlanguage.Parse(locale)
		if err != nil {
			continue // "C"
		}
		if _, i, confidence := matcher.Match(tag); confidence >= xlanguage.High {
			return known[i].Tag
		}
	}
	return DefaultTag
}

// Current returns the tag of the current language.
func Current() string { return current.Load().Tag }

// Languages lists the registered languages: "en" first, then by tag.
func Languages() []Language {
	mu.Lock()
	out := make([]Language, 0, len(langs))
	for _, l := range langs {
		if l != english {
			out = append(out, l.Language)
		}
	}
	mu.Unlock()
	slices.SortFunc(out, func(a, b Language) int { return strings.Compare(a.Tag, b.Tag) })
	return append([]Language{english.Language}, out...)
}

package i18n

// Adding a language
//
// English is built in: its message IDs (msgids) are the English texts
// written in the source, so nothing needs registering for it. Another
// language is one file, internal/i18n/catalog_<tag>.go, for example
// catalog_es.go:
//
//	package i18n
//
//	func init() {
//		Register("es", "Español", map[string]string{
//			"Settings":        "Ajustes",
//			"Search settings": "Buscar ajustes",
//			// Plural entries: "singular\x00plural" → "uno\x00varios".
//			"%d message\x00%d messages": "%d mensaje\x00%d mensajes",
//		})
//	}
//
// Rules:
//
//   - The tag is a BCP 47 tag of [A-Za-z0-9-], at most 35 bytes; the name
//     is the language's own name (it is shown as is in Settings → General
//     → Language, which lists every registered language).
//   - Keys are msgids exactly as written in the source (string literals
//     passed to T, Tf and N, or the msgid constants and registered labels
//     that reach them); a missing key shows the English text.
//   - Tf keys keep their verbs: the translation must use the same verbs
//     ("%d of %d" → "%d de %d"). To change their order, number them
//     ("%d of %s" → "%[2]s: %[1]d").
//   - The language is chosen at startup: the one the user picked in
//     Settings → General → Language, or else the system's (Match). A change
//     takes effect after a restart.
//
// catalog_lint_test.go checks the source and the catalogs: T, Tf and N
// must get a literal (or msgid constant) as msgid, so every text can be
// found, and a catalog may hold no key that no source file uses any more
// (stale). With go test -v it lists the texts each language lacks.
// catalog_test.go compares every translation with its msgid: same verbs,
// same markup.

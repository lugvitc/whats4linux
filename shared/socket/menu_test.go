package socket

import (
	"strings"
	"testing"
)

func TestMenuTextsRoundTrip(t *testing.T) {
	for _, want := range []MenuTexts{
		{"Open", "Hide", "Notifications", "Quit"},
		{"Öffnen", "Ausblenden", "Benachrichtigungen", "Beenden"},
		{"افتح", "إخفاء", "الإشعارات", "إنهاء"},
		{`a "b" \ =c`, "two\nlines", "<&>", strings.Repeat("長", 5000)},
	} {
		key, value, _ := strings.Cut(want.Env(), "=")
		if key != EnvMenu || strings.ContainsAny(value, "\n\x00") {
			t.Fatalf("entry %q", want.Env())
		}
		got, err := HelperMenuTexts(func(k string) string {
			if k != EnvMenu {
				t.Fatalf("asked for %q", k)
			}
			return value
		})
		if err != nil || got != want {
			t.Errorf("got %q, %v; want %q", got, err, want)
		}
	}
}

func TestHelperMenuTextsRejects(t *testing.T) {
	for _, v := range []string{
		"", " ", "{", "null", "[]", `"Open"`, `{}`, `{"Open":1}`,
		`{"Hide":"b","Notifications":"c","Quit":"d"}`,
		`{"Open":"a","Notifications":"c","Quit":"d"}`,
		`{"Open":"a","Hide":"b","Quit":"d"}`,
		`{"Open":"a","Hide":"b","Notifications":"c"}`,
	} {
		if got, err := HelperMenuTexts(func(string) string { return v }); err == nil || got != (MenuTexts{}) {
			t.Errorf("%q: %q, %v", v, got, err)
		}
	}
}

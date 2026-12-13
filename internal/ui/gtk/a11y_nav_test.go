package gtkui

import "testing"

func TestJoinNonEmpty(t *testing.T) {
	cases := []struct {
		parts []string
		want  string
	}{
		{nil, ""},
		{[]string{""}, ""},
		{[]string{"a"}, "a"},
		{[]string{"a", ""}, "a"},
		{[]string{"", "b"}, "b"},
		{[]string{"a", "", "c"}, "a, c"},
		{[]string{"a", "b"}, "a, b"},
	}
	for _, c := range cases {
		if got := joinNonEmpty(", ", c.parts...); got != c.want {
			t.Errorf("joinNonEmpty(%q) = %q, want %q", c.parts, got, c.want)
		}
	}
	parts := []string{"x", "", "y"}
	joinNonEmpty("-", parts...)
	if parts[1] != "" || parts[2] != "y" {
		t.Fatal("input modified")
	}
}

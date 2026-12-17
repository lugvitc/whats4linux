package model

import "testing"

func TestGroupInviteCode(t *testing.T) {
	const code = "Abcdefghij0123456789KL"
	for _, raw := range []string{"https://chat.whatsapp.com/" + code, "https://CHAT.WHATSAPP.COM/invite/" + code + "/?mode=ac_t", " chat.whatsapp.com/" + code + "#ok ", "http://chat.whatsapp.com/" + code} {
		if got := GroupInviteCode(raw, false); got != code {
			t.Errorf("%q: got %q", raw, got)
		}
	}
	if GroupInviteCode(code, false) != "" || GroupInviteCode(code, true) != code {
		t.Fatal("raw codes only accepted for paste")
	}
	for _, raw := range []string{"https://chat.whatsapp.com.other.com/" + code, "https://chat.whatsapp.com@bad.invalid/" + code, "https://bad@chat.whatsapp.com/" + code, "https://chat.whatsapp.com:2222/" + code, "https://chat.whatsapp.com/other/" + code, "https://chat.whatsapp.com/" + code + "/more", "ftp://chat.whatsapp.com/" + code, code + "x", code[1:], code[1:] + "-", "https://chat.whatsapp.com/" + code + "%2F"} {
		if got := GroupInviteCode(raw, true); got != "" {
			t.Errorf("%q parsed as %q", raw, got)
		}
	}
}

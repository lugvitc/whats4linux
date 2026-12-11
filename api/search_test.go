package api

import "testing"

func TestCanonicalSearchSenderRemovesDeviceSuffix(t *testing.T) {
	a := &Api{}
	if got := a.canonicalSearchSender("12345:7@s.whatsapp.net"); got != "12345@s.whatsapp.net" {
		t.Fatalf("device sender normalized to %q", got)
	}
}

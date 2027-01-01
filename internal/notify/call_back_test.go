package notify

import "testing"

// A missed call offers the call back, by the kind it was, and says so when that
// turns the camera on.
func TestToastXMLMissedCall(t *testing.T) {
	for kind, label := range map[Kind]string{CallBack: "Call back", CallBackVideo: "Call back with video"} {
		d := parseToast(t, Options{Title: "Missed", Body: "Ana", Session: "s1", ChatID: "1@s.whatsapp.net", CallBack: kind})
		if d.Duration != "" || len(d.Inputs) != 0 || len(d.Actions) != 2 || d.Actions[0].Content != "Open" || d.Actions[1].Content != label {
			t.Fatalf("%s: %+v", kind, d)
		}
		want := Action{Kind: kind, Session: "s1", ChatID: "1@s.whatsapp.net"}
		if a, ok := parseActivation(d.Actions[1].Args, ""); !ok || a != want {
			t.Errorf("round-trip = %+v %v", a, ok)
		}
		if a, ok := parseActivation("action="+string(kind), ""); ok {
			t.Errorf("nobody to call: %+v", a)
		}
	}
}

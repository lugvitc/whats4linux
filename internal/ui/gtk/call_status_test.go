package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestCallQualityText(t *testing.T) {
	group := &model.CallGroup{}
	for _, tc := range []struct {
		state, quality string
		group          *model.CallGroup
		want           string
	}{
		{model.CallStateActive, model.CallQualityGood, nil, ""},
		{model.CallStateActive, model.CallQualityWeak, nil, "Weak connection"},
		{model.CallStateActive, model.CallQualityReconnecting, group, "Reconnecting…"},
		{model.CallStateActive, model.CallQualitySilent, nil, "No sound arrives from the other side"},
		{model.CallStateActive, model.CallQualitySilent, group, "No sound arrives from the others"},
		{model.CallStateActive, "something new", nil, ""},
		{model.CallStateEnded, model.CallQualityReconnecting, nil, ""},
	} {
		if got := callQualityText(model.Call{State: tc.state, Quality: tc.quality, Group: tc.group}); got != tc.want {
			t.Errorf("%s %q: %q, want %q", tc.state, tc.quality, got, tc.want)
		}
	}
}

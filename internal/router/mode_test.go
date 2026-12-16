package router

import "testing"

func TestModeAllowedTable(t *testing.T) {
	cases := []struct {
		name         string
		isModel      bool
		profile, app string
		want         bool
	}{
		{"model on model_only profile", true, "model_only", "any", true},
		{"agent on model_only profile", false, "model_only", "any", false},
		{"agent on agent_only profile", false, "agent_only", "any", true},
		{"model on agent_only profile", true, "agent_only", "any", false},
		{"mixed profile, any app: model", true, "mixed", "any", true},
		{"mixed profile, any app: agent", false, "mixed", "any", true},
		{"mixed profile, model_only app: agent denied", false, "mixed", "model_only", false},
		{"mixed profile, model_only app: model", true, "mixed", "model_only", true},
		{"agent_only profile, model_only app: nothing runs (intersection)", false, "agent_only", "model_only", false},
		{"legacy empty values behave as mixed/any", false, "", "", true},
	}
	for _, c := range cases {
		if got := ModeAllowed(c.isModel, c.profile, c.app); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

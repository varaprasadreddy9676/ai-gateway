package admission

import "testing"

func TestEffectiveLimit(t *testing.T) {
	cases := []struct {
		name, env string
		perApp    int
		want      int
	}{
		{"no limit configured", "", 0, 0},
		{"application value wins", "10", 3, 3},
		{"global default applies when the application has none", "7", 0, 7},
		{"zero global default is unlimited", "0", 0, 0},
		{"invalid global default is unlimited", "not-a-number", 0, 0},
		{"negative global default is unlimited", "-2", 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GW_APP_MAX_INFLIGHT", tc.env)
			if got := effectiveLimit(tc.perApp); got != tc.want {
				t.Fatalf("effectiveLimit(%d) with GW_APP_MAX_INFLIGHT=%q = %d, want %d", tc.perApp, tc.env, got, tc.want)
			}
		})
	}
}

package tasks

import "testing"

func TestTaskWorkersFromEnv(t *testing.T) {
	cases := []struct {
		value string
		want  int
	}{
		{"", 4},
		{"12", 12},
		{"0", 4},
		{"-3", 4},
		{"many", 4},
		{"99999", 10000},
	}
	for _, tc := range cases {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv("GW_TASK_WORKERS", tc.value)
			if got := taskWorkers(); got != tc.want {
				t.Fatalf("taskWorkers() with %q = %d, want %d", tc.value, got, tc.want)
			}
		})
	}
}

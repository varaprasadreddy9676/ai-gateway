package profiles

import (
	"reflect"
	"testing"
)

func TestParsePolicy(t *testing.T) {
	if policy, err := ParsePolicy(nil); err != nil || policy.Sandbox != "" || len(policy.AllowedTools) != 0 {
		t.Fatalf("empty policy = %+v, %v", policy, err)
	}
	policy, err := ParsePolicy([]byte(`{"sandbox":"read-only","allowed_tools":["Read"," Read ","Bash"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if policy.Sandbox != "read-only" || !reflect.DeepEqual(policy.AllowedTools, []string{"Read", "Bash"}) {
		t.Fatalf("policy = %+v", policy)
	}
	cases := []string{
		`{"sandbox":"wide-open"}`,
		`{"sandbox":"read-only","unknown":true}`,
		`{"allowed_tools":[""]}`,
		`{"allowed_tools":["` + string(make([]byte, 65)) + `"]}`,
		`[]`,
		`{"sandbox":"read-only"} {}`,
	}
	for _, raw := range cases {
		if _, err := ParsePolicy([]byte(raw)); err == nil {
			t.Fatalf("ParsePolicy(%s) accepted invalid policy", raw)
		}
	}
}

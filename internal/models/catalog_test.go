package models

import (
	"os"
	"testing"
)

func TestParseCodexModels(t *testing.T) {
	raw, err := os.ReadFile("testdata/codex-models-sample.json")
	if err != nil {
		t.Fatal(err)
	}
	models, err := ParseCodexModels(raw)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range models {
		if m.Model == "gpt-6-luna" {
			found = true
			if m.Label != "GPT-6-Luna" || m.Visible != true || m.DefaultEffort != "medium" {
				t.Fatalf("unexpected luna entry: %+v", m)
			}
		}
	}
	if !found {
		t.Fatal("gpt-6-luna missing")
	}
}

func TestParseAgyModels(t *testing.T) {
	for i, raw := range [][]byte{[]byte(`[{"id":"agy-coder","display_name":"Agy Coder","efforts":["low","high"]}]`), []byte("agy-coder\nagy-chat\n")} {
		got, err := ParseAgyModels(raw)
		want := 1
		if i == 1 {
			want = 2
		}
		if err != nil || len(got) != want {
			t.Fatalf("ParseAgyModels(%q) = %v, %v", raw, got, err)
		}
	}
}

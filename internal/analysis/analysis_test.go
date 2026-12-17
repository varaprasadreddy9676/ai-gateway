package analysis

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverRequiresOptInAndDigestPin(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if rt := Discover(env(nil)); rt.Available || !strings.Contains(rt.Reason, "opt-in") {
		t.Fatalf("default: %+v", rt)
	}
	if rt := Discover(env(map[string]string{"GW_ANALYSIS_IMAGE": "gw/analysis:latest"})); rt.Available || !strings.Contains(rt.Reason, "pinned") {
		t.Fatalf("mutable tag accepted: %+v", rt)
	}
	pk := filepath.Join(t.TempDir(), "p.json")
	_ = os.WriteFile(pk, []byte(`{"architecture":"amd64","tools":{"python":"3.12.4","duckdb":"1.1.0"}}`), 0o644)
	img := "gw/analysis@sha256:" + strings.Repeat("a", 64)
	rt := Discover(env(map[string]string{"GW_ANALYSIS_IMAGE": img, "GW_ANALYSIS_PACKAGES_FILE": pk}))
	if !rt.Available || rt.ImageDigest != "sha256:"+strings.Repeat("a", 64) || rt.Architecture != "amd64" || rt.Tools["duckdb"] != "1.1.0" || rt.Reason != "" {
		t.Fatalf("pinned: %+v", rt)
	}
}

func TestManifestChecksumsScriptsAndOutputsDeterministically(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "analyse.py"), []byte("print(1)"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "sub", "result.csv"), []byte("a,b\n1,2\n"), 0o644)
	seed := int64(42)
	img := "gw/analysis@sha256:" + strings.Repeat("b", 64)
	in := []any{map[string]any{"alias": "data", "manifest_digest": "d1"}}
	if err := WriteManifest(dir, img, &seed, in); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(filepath.Join(dir, "reproducibility.json"))
	// writing again (the manifest file itself is excluded) gives identical bytes
	if err := WriteManifest(dir, img, &seed, in); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(filepath.Join(dir, "reproducibility.json"))
	if string(first) != string(second) {
		t.Fatal("manifest not deterministic")
	}
	var m Manifest
	if err := json.Unmarshal(first, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Scripts) != 1 || m.Scripts[0].Path != "analyse.py" || len(m.Outputs) != 1 || m.Outputs[0].Path != "sub/result.csv" || m.Outputs[0].Size != 8 || *m.Seed != 42 || m.ImageDigest != "sha256:"+strings.Repeat("b", 64) || len(m.Inputs) != 1 {
		t.Fatalf("manifest: %s", first)
	}
	if len(m.Scripts[0].SHA256) != 64 {
		t.Fatal("bad checksum")
	}
}

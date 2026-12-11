package engines

import "testing"

func TestEngineCapabilitiesRegistryAndMissing(t *testing.T) {
	codex, ok := Lookup("codex")
	if !ok {
		t.Fatal("codex descriptor missing")
	}
	if !codex.CapabilityMatrix.StructuredOutput || !codex.CapabilityMatrix.Vision || !codex.CapabilityMatrix.Sessions || !codex.CapabilityMatrix.WorkspaceWrite {
		t.Fatalf("unexpected codex capability matrix: %+v", codex.CapabilityMatrix)
	}

	agy, ok := Lookup("agy")
	if !ok {
		t.Fatal("agy descriptor missing")
	}
	if agy.CapabilityMatrix.StructuredOutput {
		t.Fatalf("agy should not advertise structuredOutput: %+v", agy.CapabilityMatrix)
	}
	missing := MissingCapabilities(agy.CapabilityMatrix, []string{"structuredOutput", "vision"})
	if len(missing) != 1 || missing[0] != "structuredOutput" {
		t.Fatalf("expected missing=[structuredOutput], got %v", missing)
	}

	falseVal := false
	override := EffectiveCapabilities("codex", &ModelCapabilityOverride{Vision: &falseVal})
	if override.Vision {
		t.Fatal("per-model override should disable vision")
	}
}

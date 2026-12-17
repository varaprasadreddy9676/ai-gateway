package docadapt

import (
	"context"
	"strings"
	"testing"
)

func TestPDFTextPageMapAndEmptyPageIsNotSilentlyDropped(t *testing.T) {
	pdf := BuildPDF([]string{"Fee schedule effective 2026", "", "Amendment replaces fee with 120"})
	a, err := Extract(context.Background(), "pdf-text", pdf, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(a.Text, "Fee schedule effective 2026") || !strings.Contains(a.Text, "Amendment replaces fee with 120") {
		t.Fatalf("text: %q", a.Text)
	}
	if a.Complete {
		t.Fatal("an artifact with an unreadable page must not claim to be complete")
	}
	if len(a.Units) != 3 || a.Units[1].Status != "empty" || a.Units[1].Reason != "no_text_layer" {
		t.Fatalf("units: %+v", a.Units)
	}
	if len(a.Map) != 2 || a.Map[0].Page != 1 || a.Map[1].Page != 3 {
		t.Fatalf("map: %+v", a.Map)
	}
	lines := strings.Split(a.Text, "\n")
	if !strings.Contains(lines[a.Map[1].StartLine-1], "Amendment") {
		t.Fatalf("page 3 maps to the wrong line: %+v", a.Map)
	}
	if !a.UntrustedText {
		t.Fatal("document text must be marked untrusted")
	}
}

func TestXLSXCellsAndCSV(t *testing.T) {
	x := BuildXLSX([]string{"Fees", "Notes"}, map[string][][]any{
		"Fees":  {{"item", "fee"}, {"setup", 120}},
		"Notes": {},
	})
	a, err := Extract(context.Background(), "xlsx", x, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, c := range a.Cells {
		found[c.Sheet+"!"+c.Ref] = c.Value
	}
	if found["Fees!B2"] != "120" || found["Fees!A2"] != "setup" {
		t.Fatalf("cells: %v", found)
	}
	if a.Complete || a.Units[1].Status != "empty" {
		t.Fatalf("empty sheet not reported: %+v", a.Units)
	}
	c, err := Extract(context.Background(), "csv", []byte("a,b\n1,\"x,y\"\n"), DefaultLimits())
	if err != nil || len(c.Cells) != 4 || c.Cells[3].Ref != "B2" || c.Cells[3].Value != "x,y" || !c.Complete {
		t.Fatalf("csv: %+v %v", c, err)
	}
}

func TestLimitsAndGarbage(t *testing.T) {
	if _, err := Extract(context.Background(), "csv", make([]byte, 100), Limits{MaxBytes: 10, MaxPages: 1, MaxCells: 1}); err != ErrTooLarge {
		t.Fatalf("size limit: %v", err)
	}
	if _, err := Extract(context.Background(), "pdf-text", []byte("not a pdf"), DefaultLimits()); err == nil {
		t.Fatal("garbage pdf accepted")
	}
	if _, err := Extract(context.Background(), "xlsx", []byte("not a zip"), DefaultLimits()); err == nil {
		t.Fatal("garbage xlsx accepted")
	}
	if _, err := Extract(context.Background(), "ocr", nil, DefaultLimits()); err != ErrUnsupported {
		t.Fatalf("extension point ran: %v", err)
	}
	if _, err := Extract(context.Background(), "csv", []byte("a,b\nc,d\n"), Limits{MaxBytes: 100, MaxPages: 1, MaxCells: 2}); err != ErrTooLarge {
		t.Fatalf("cell limit: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Extract(ctx, "pdf-text", BuildPDF([]string{"a"}), DefaultLimits()); err == nil {
		t.Fatal("cancelled context ignored")
	}
}

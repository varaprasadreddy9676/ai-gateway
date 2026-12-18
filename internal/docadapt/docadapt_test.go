package docadapt

import (
	"context"
	"net/http"
	"net/http/httptest"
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

func TestDOCXBodyTablesAndUnreadableCases(t *testing.T) {
	ctx := context.Background()
	d := BuildDOCX([]string{"Master agreement", "Fee is 100 & tax"}, [][][]string{{{"item", "fee"}, {"setup", "120"}}}, false)
	a, err := Extract(ctx, "docx", d, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(a.Text, "\n")
	if len(lines) != 4 || lines[1] != "Fee is 100 & tax" || lines[3] != "setup | 120" || !a.Complete || !a.UntrustedText {
		t.Fatalf("docx: %q complete=%v", a.Text, a.Complete)
	}
	// the map resolves each part back to its lines
	var body, table Segment
	for _, s := range a.Map {
		if s.Part == "body" {
			body = s
		}
		if s.Part == "table:1" {
			table = s
		}
	}
	if body.StartLine != 1 || body.EndLine != 2 || table.StartLine != 3 || table.EndLine != 4 {
		t.Fatalf("map: %+v", a.Map)
	}
	// tables can be left out by parameter
	a2, _ := ExtractWith(ctx, "docx", d, DefaultLimits(), map[string]any{"include_tables": false})
	if strings.Contains(a2.Text, "setup") {
		t.Fatal("include_tables=false still emitted the table")
	}
	// an images-only document is not presented as empty-but-fine: it needs OCR
	img, err := Extract(ctx, "docx", BuildDOCX(nil, nil, true), DefaultLimits())
	if err != nil || img.Complete || img.Units[0].Reason != "images_only_requires_ocr" {
		t.Fatalf("images-only: %+v err=%v", img.Units, err)
	}
	// text plus images: the images are reported as not read
	mix, _ := Extract(ctx, "docx", BuildDOCX([]string{"hi"}, nil, true), DefaultLimits())
	if mix.Complete || mix.Units[len(mix.Units)-1].Reason != "embedded_images_not_read" {
		t.Fatalf("mixed: %+v", mix.Units)
	}
	// protected (OLE container) and corrupted files are reported per file, never as empty text
	prot, err := Extract(ctx, "docx", append([]byte{0xD0, 0xCF, 0x11, 0xE0}, make([]byte, 64)...), DefaultLimits())
	if err != nil || prot.Complete || prot.Units[0].Status != "failed" || prot.Units[0].Reason != "password_protected_or_legacy_format" {
		t.Fatalf("protected: %+v err=%v", prot.Units, err)
	}
	if _, err := Extract(ctx, "docx", []byte("not a zip"), DefaultLimits()); err == nil {
		t.Fatal("corrupt docx accepted")
	}
	if _, err := Extract(ctx, "docx", d, Limits{MaxBytes: 10}); err != ErrTooLarge {
		t.Fatalf("oversized: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Extract(cctx, "docx", d, DefaultLimits()); err == nil {
		t.Fatal("cancelled docx extraction succeeded")
	}
}

func TestLogLinesChunksAndFailures(t *testing.T) {
	ctx := context.Background()
	var sb strings.Builder
	for i := 1; i <= 2500; i++ {
		sb.WriteString("2026-01-01T00:00:00Z event " + strings.Repeat("x", i%3) + "\n")
	}
	a, err := Extract(ctx, "log", []byte(sb.String()), DefaultLimits())
	if err != nil || !a.Complete || len(a.Units) != 3 || a.Units[2].Part != "lines:2001-2500" {
		t.Fatalf("log: units=%+v err=%v", a.Units, err)
	}
	lines := strings.Split(a.Text, "\n")
	if len(lines) != 2500 || !strings.HasPrefix(lines[1499], "L1500: ") {
		t.Fatalf("line numbering: %d %q", len(lines), lines[1499])
	}
	// line numbers in the artifact are the source line numbers, so a citation resolves to the source
	capped, _ := ExtractWith(ctx, "log", []byte(sb.String()), DefaultLimits(), map[string]any{"max_lines": 1200})
	if capped.Complete || capped.Units[len(capped.Units)-1].Reason != "max_lines_reached" || strings.Count(capped.Text, "\n") != 1199 {
		t.Fatalf("max_lines: %+v", capped.Units)
	}
	bad, _ := Extract(ctx, "log", []byte("ok line\nbroken \xff\xfe bytes\n"), DefaultLimits())
	if bad.Complete || bad.Units[0].Reason != "invalid_utf8_replaced" || !strings.Contains(bad.Text, "L2: broken") {
		t.Fatalf("invalid utf8: %+v %q", bad.Units, bad.Text)
	}
	bin, _ := Extract(ctx, "log", []byte("a\x00b"), DefaultLimits())
	if bin.Complete || bin.Units[0].Reason != "binary_content" || bin.Text != "" {
		t.Fatalf("binary: %+v", bin.Units)
	}
	empty, _ := Extract(ctx, "log", nil, DefaultLimits())
	if empty.Complete {
		t.Fatal("an empty log must not be complete")
	}
}

func TestParametersAreValidatedAndShapeTheArtifact(t *testing.T) {
	ctx := context.Background()
	if _, err := NormalizeParams("xlsx", map[string]any{"sheet": "x"}); err == nil {
		t.Fatal("unknown parameter accepted")
	}
	if _, err := NormalizeParams("pdf-text", map[string]any{"first_page": 3.0, "last_page": 2.0}); err == nil {
		t.Fatal("inverted page range accepted")
	}
	if _, err := NormalizeParams("csv", map[string]any{"delimiter": ";;"}); err == nil {
		t.Fatal("multi-character delimiter accepted")
	}
	if _, err := NormalizeParams("log", map[string]any{"max_lines": 0.0}); err == nil {
		t.Fatal("non-positive max_lines accepted")
	}
	p1, _ := NormalizeParams("xlsx", map[string]any{"sheets": []any{"b", "a"}})
	p2, _ := NormalizeParams("xlsx", map[string]any{"sheets": []any{"a", "b"}})
	if string(ParamsDigestInput(p1)) != string(ParamsDigestInput(p2)) {
		t.Fatal("equivalent parameters must hash the same")
	}
	x := BuildXLSX([]string{"Fees", "Notes"}, map[string][][]any{"Fees": {{"item", "fee"}}, "Notes": {{"memo"}}})
	p, _ := NormalizeParams("xlsx", map[string]any{"sheets": []any{"Notes", "Missing"}})
	a, _ := ExtractWith(ctx, "xlsx", x, DefaultLimits(), p)
	if strings.Contains(a.Text, "fee") || !strings.Contains(a.Text, "memo") || a.Complete {
		t.Fatalf("sheet selection: %q complete=%v", a.Text, a.Complete)
	}
	var missing bool
	for _, u := range a.Units {
		missing = missing || (u.Sheet == "Missing" && u.Reason == "sheet_not_found")
	}
	if !missing {
		t.Fatalf("a requested sheet that is absent must be reported: %+v", a.Units)
	}
	pdfDoc := BuildPDF([]string{"one", "two", "three"})
	pp, _ := NormalizeParams("pdf-text", map[string]any{"first_page": 2.0, "last_page": 2.0})
	b, _ := ExtractWith(ctx, "pdf-text", pdfDoc, DefaultLimits(), pp)
	if b.Text != "two" || len(b.Units) != 1 || b.Units[0].Page != 2 {
		t.Fatalf("page range: %q %+v", b.Text, b.Units)
	}
	cp, _ := NormalizeParams("csv", map[string]any{"delimiter": ";"})
	c, _ := ExtractWith(ctx, "csv", []byte("a;b\n1;2\n"), DefaultLimits(), cp)
	if !strings.Contains(c.Text, "B2: 2") {
		t.Fatalf("delimiter: %q", c.Text)
	}
}

func TestRemoteAdaptersNeedAnApprovedEndpointAndNeverPassPartialOutputAsComplete(t *testing.T) {
	ctx := context.Background()
	if _, err := Extract(ctx, "ocr", []byte("img"), DefaultLimits()); err != ErrUnsupported {
		t.Fatalf("unconfigured ocr: %v", err)
	}
	for _, i := range Registry() {
		if i.Name == "ocr" && (i.Available || !i.ExtensionPoint || i.Local) {
			t.Fatalf("unconfigured ocr entry: %+v", i)
		}
	}
	var answer string
	status := 200
	var gotLang string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotLang = r.Header.Get("X-Language")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	t.Setenv("GW_ADAPTER_OCR_URL", srv.URL)
	for _, i := range Registry() {
		if i.Name == "ocr" && (!i.Available || i.Local) {
			t.Fatalf("configured ocr must be available and reported non-local: %+v", i)
		}
	}
	answer = `{"units":[{"page":1,"status":"ok","text":"Scanned fee 100\nline two"},{"page":2,"status":"failed","reason":"illegible"},{"page":3,"status":"ok","text":""}]}`
	p, _ := NormalizeParams("ocr", map[string]any{"language": "en"})
	a, err := ExtractWith(ctx, "ocr", []byte("img"), DefaultLimits(), p)
	if err != nil || a.Complete || gotLang != "en" || a.Text != "Scanned fee 100\nline two" {
		t.Fatalf("ocr: %+v err=%v lang=%q", a, err, gotLang)
	}
	if a.Units[1].Reason != "illegible" || a.Units[2].Status != "empty" || len(a.Map) != 1 || a.Map[0].Page != 1 {
		t.Fatalf("units: %+v map=%+v", a.Units, a.Map)
	}
	for name, c := range map[string]struct {
		code int
		body string
	}{"http error": {500, `{}`}, "not json": {200, `nope`}, "no units": {200, `{"units":[]}`}, "bad status": {200, `{"units":[{"page":1,"status":"great","text":"x"}]}`}} {
		status, answer = c.code, c.body
		if _, err := Extract(ctx, "ocr", []byte("img"), DefaultLimits()); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	srv.Close()
	if _, err := Extract(ctx, "ocr", []byte("img"), DefaultLimits()); err == nil {
		t.Fatal("an unreachable endpoint must fail the derivation")
	}
}

func TestDOCXHeadersAndFootersAreMappedAndOptional(t *testing.T) {
	ctx := context.Background()
	d := BuildDOCXWithParts([]string{"Body one", "Body two"}, []string{"CONFIDENTIAL"}, []string{"Page footer", "Second footer"})
	a, err := Extract(ctx, "docx", d, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(a.Text, "\n")
	if len(lines) != 5 || lines[0] != "Body one" || lines[2] != "CONFIDENTIAL" || lines[4] != "Second footer" || !a.Complete {
		t.Fatalf("text %q complete=%v", a.Text, a.Complete)
	}
	got := map[string][2]int{}
	for _, s := range a.Map {
		got[s.Part] = [2]int{s.StartLine, s.EndLine}
	}
	if got["body"] != [2]int{1, 2} || got["header:1"] != [2]int{3, 3} || got["footer:1"] != [2]int{4, 4} || got["footer:2"] != [2]int{5, 5} {
		t.Fatalf("map: %+v", a.Map)
	}
	// the body's line numbers do not move when parts are left out
	b, _ := ExtractWith(ctx, "docx", d, DefaultLimits(), map[string]any{"include_headers_footers": false})
	if strings.Contains(b.Text, "CONFIDENTIAL") || !strings.HasPrefix(a.Text, b.Text) {
		t.Fatalf("without parts: %q", b.Text)
	}
	// a document with no header or footer parts is unchanged
	plain, _ := Extract(ctx, "docx", BuildDOCX([]string{"x"}, nil, false), DefaultLimits())
	if len(plain.Map) != 1 || plain.Map[0].Part != "body" {
		t.Fatalf("plain: %+v", plain.Map)
	}
}

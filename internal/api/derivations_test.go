package api

import (
	"context"
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/docadapt"
)

func TestDocumentDerivationReuseInvalidationAndEvidence(t *testing.T) {
	t.Setenv("GW_WORKSPACES_DIR", t.TempDir())
	f := newMediaFixture(t)
	if _, _, body := wsDo(t, f, f.key, "GET", "/v1/document-adapters", "", nil); !strings.Contains(body, `"pdf-text"`) || !strings.Contains(body, `"extension_point":true`) {
		t.Fatalf("discovery: %s", body)
	}
	id := newWS(t, f, `{}`)
	base := "/v1/workspaces/" + id
	put := func(path string, b []byte) { wsDo(t, f, f.key, "PUT", base+"/files/"+path, string(b), nil) }
	put("contract.pdf", docadapt.BuildPDF([]string{"Fee is 100", "", "Amendment fee is 120"}))
	put("prices.xlsx", docadapt.BuildXLSX([]string{"Fees"}, map[string][][]any{"Fees": {{"item", "fee"}, {"setup", 120}}}))
	put("plain.bin", []byte{1, 2, 3})
	// evidence before derivation is unverifiable, not assumed good
	ev := func(item string) string {
		_, _, b := wsDo(t, f, f.key, "POST", "/v1/evidence/verify", `{"evidence":[{"workspace_id":"`+id+`",`+item+`}]}`, nil)
		return b
	}
	if b := ev(`"path":"contract.pdf","anchor":{"type":"page","page":3}`); !strings.Contains(b, "not_derived") {
		t.Fatalf("pre-derive: %s", b)
	}
	status, _, d1 := wsDo(t, f, f.key, "POST", base+"/derive", `{"path":"contract.pdf"}`, nil)
	if status != 201 || !strings.Contains(d1, `"complete":false`) || !strings.Contains(d1, "no_text_layer") {
		t.Fatalf("derive: %d %s", status, d1)
	}
	did := jsonField(t, d1, "id")
	_, _, d2 := wsDo(t, f, f.key, "POST", base+"/derive", `{"path":"contract.pdf"}`, nil)
	if !strings.Contains(d2, `"reused":true`) || jsonField(t, d2, "id") != did {
		t.Fatalf("reuse: %s", d2)
	}
	if status, _, _ := wsDo(t, f, f.key, "GET", base+"/derivations/"+did, "", nil); status != 200 {
		t.Fatal(status)
	}
	// the three outcomes for pages
	for _, c := range []struct{ item, want string }{
		{`"path":"contract.pdf","anchor":{"type":"page","page":3},"excerpt":"fee is 130"`, "excerpt_mismatch"},
		{`"path":"contract.pdf","anchor":{"type":"page","page":3},"excerpt":"Amendment fee is 120"`, `"status":"verified"`},
		{`"path":"contract.pdf","anchor":{"type":"page","page":2}`, "page_has_no_text_layer"},
		{`"path":"contract.pdf","anchor":{"type":"page","page":9}`, "anchor_out_of_bounds"},
	} {
		if b := ev(c.item); !strings.Contains(b, c.want) {
			t.Errorf("%s: %s", c.item, b)
		}
	}
	// spreadsheet cell anchors via the derived artifact
	wsDo(t, f, f.key, "POST", base+"/derive", `{"path":"prices.xlsx"}`, nil)
	if b := ev(`"path":"prices.xlsx","anchor":{"type":"cell","sheet":"Fees","cell":"B2"},"excerpt":"120"`); !strings.Contains(b, `"status":"verified"`) {
		t.Errorf("xlsx cell: %s", b)
	}
	if b := ev(`"path":"prices.xlsx","anchor":{"type":"cell","sheet":"Fees","cell":"B2"},"excerpt":"999"`); !strings.Contains(b, "excerpt_mismatch") {
		t.Errorf("xlsx wrong value: %s", b)
	}
	// changing the source invalidates: the old artifact is stale and a new derive is not a reuse
	put("contract.pdf", docadapt.BuildPDF([]string{"Fee is 200"}))
	if status, _, b := wsDo(t, f, f.key, "GET", base+"/derivations/"+did, "", nil); status != 410 {
		t.Errorf("stale artifact served: %d %s", status, b)
	}
	if _, _, b := wsDo(t, f, f.key, "POST", base+"/derive", `{"path":"contract.pdf"}`, nil); !strings.Contains(b, `"reused":false`) {
		t.Errorf("reused across a change: %s", b)
	}
	// unsupported and unavailable adapters, garbage input, other applications
	if status, _, b := wsDo(t, f, f.key, "POST", base+"/derive", `{"path":"plain.bin"}`, nil); status != 422 || !strings.Contains(b, "no_adapter") {
		t.Errorf("no adapter: %d %s", status, b)
	}
	if status, _, b := wsDo(t, f, f.key, "POST", base+"/derive", `{"path":"plain.bin","adapter":"ocr"}`, nil); status != 422 || !strings.Contains(b, "adapter_unavailable") {
		t.Errorf("ocr: %d %s", status, b)
	}
	put("bad.pdf", []byte("%PDF- nope"))
	if status, _, b := wsDo(t, f, f.key, "POST", base+"/derive", `{"path":"bad.pdf"}`, nil); status != 422 || !strings.Contains(b, "document_unreadable") {
		t.Errorf("garbage: %d %s", status, b)
	}
	other, otherKey := "ws-drv-"+randomID(), "gwk_"+strings.Repeat("8", 32)
	_, _ = apiTestStore.DB.Exec(context.Background(), `INSERT INTO applications(id,name) VALUES($1,$1)`, other)
	insertKey(t, other, otherKey)
	if status, _, _ := wsDo(t, f, otherKey, "GET", base+"/derivations/"+did, "", nil); status != 404 {
		t.Errorf("another application read the artifact: %d", status)
	}
	// deleting the workspace deletes derived data
	wsDo(t, f, f.key, "DELETE", base, "", nil)
	var n int
	_ = apiTestStore.DB.QueryRow(context.Background(), `SELECT count(*) FROM document_derivations WHERE workspace_id=$1`, id).Scan(&n)
	if n != 0 {
		t.Errorf("%d derivations survived workspace deletion", n)
	}
}

func TestDeriveDocxLogAndParametersAreKeyedAndValidated(t *testing.T) {
	t.Setenv("GW_WORKSPACES_DIR", t.TempDir())
	f := newMediaFixture(t)
	id := newWS(t, f, `{}`)
	base := "/v1/workspaces/" + id
	put := func(path string, b []byte) { wsDo(t, f, f.key, "PUT", base+"/files/"+path, string(b), nil) }
	put("memo.docx", docadapt.BuildDOCX([]string{"Fee is 100"}, [][][]string{{{"item", "fee"}, {"setup", "120"}}}, false))
	put("run.log", []byte("start\nfail 7\n"))
	put("book.xlsx", docadapt.BuildXLSX([]string{"A", "B"}, map[string][][]any{"A": {{"x"}}, "B": {{"y"}}}))
	derive := func(body string) (int, string) { st, _, b := wsDo(t, f, f.key, "POST", base+"/derive", body, nil); return st, b }

	st, d := derive(`{"path":"memo.docx"}`)
	if st != 201 || !strings.Contains(d, `"complete":true`) || !strings.Contains(d, `"adapter":"docx"`) || !strings.Contains(d, `"usage"`) || !strings.Contains(d, `"local":true`) {
		t.Fatalf("docx: %d %s", st, d)
	}
	if st, d := derive(`{"path":"run.log"}`); st != 201 || !strings.Contains(d, `"adapter":"log"`) {
		t.Fatalf("log: %d %s", st, d)
	}
	// parameters are part of the reuse key
	_, a := derive(`{"path":"book.xlsx","parameters":{"sheets":["A"]}}`)
	_, a2 := derive(`{"path":"book.xlsx","parameters":{"sheets":["A"]}}`)
	_, b := derive(`{"path":"book.xlsx","parameters":{"sheets":["B"]}}`)
	_, all := derive(`{"path":"book.xlsx"}`)
	if !strings.Contains(a2, `"reused":true`) || jsonField(t, a, "id") != jsonField(t, a2, "id") {
		t.Fatalf("same parameters must reuse: %s", a2)
	}
	if strings.Contains(b, `"reused":true`) || jsonField(t, b, "id") == jsonField(t, a, "id") || strings.Contains(all, `"reused":true`) {
		t.Fatalf("different parameters must derive again: %s / %s", b, all)
	}
	// the stored artifact records the parameters it was made with
	_, art := wsDo2(t, f, base+"/derivations/"+jsonField(t, a, "id"))
	if !strings.Contains(art, `"parameters":{"sheets":["A"]}`) || strings.Contains(art, `"text":"B!`) {
		t.Fatalf("artifact: %s", art)
	}
	for _, bad := range []string{`{"path":"book.xlsx","parameters":{"sheet":"A"}}`, `{"path":"run.log","parameters":{"max_lines":-1}}`, `{"path":"memo.docx","parameters":{"include_tables":"yes"}}`} {
		if st, body := derive(bad); st != 400 || !strings.Contains(body, "invalid_parameters") {
			t.Fatalf("%s: %d %s", bad, st, body)
		}
	}
}

func wsDo2(t *testing.T, f *mediaFixture, path string) (int, string) {
	t.Helper()
	st, _, b := wsDo(t, f, f.key, "GET", path, "", nil)
	return st, b
}

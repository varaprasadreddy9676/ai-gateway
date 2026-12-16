package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

var pdfBytes = append([]byte("%PDF-1.4\n"), bytes.Repeat([]byte("pdf-body "), 50)...)

func uploadInput(t *testing.T, f *mediaFixture, name, contentType string, content []byte) string {
	t.Helper()
	fs, err := (&Server{Store: apiTestStore}).fileStore()
	if err != nil {
		t.Fatal(err)
	}
	var app string
	_ = apiTestStore.DB.QueryRow(context.Background(), `SELECT application_id FROM app_keys WHERE prefix=$1`, f.key[:12]).Scan(&app)
	m, err := fs.Save(context.Background(), app, "", "input", name, contentType, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	return m.ID
}

func responsesWithBlock(f *mediaFixture, block string) string {
	return `{"model":"` + f.profile + `","instructions":"Summarise.","input":[{"role":"user","content":[{"type":"input_text","text":"before"},` + block + `,{"type":"input_text","text":"after"}]}]}`
}

func TestInputFileBridgeBothSources(t *testing.T) {
	t.Setenv("GW_FILES_DIR", t.TempDir())
	backend := &fakeModelBackend{chat: modelgw.Completion{Content: "ok", FinishReason: "stop"}}
	f := newMediaFixtureBackend(t, backend)
	id := uploadInput(t, f, "contract.pdf", "application/pdf", pdfBytes)

	check := func(label, block string) {
		backend.gotMessages = nil
		status, body := modelPost(t, f.ts, f.key, "/v1/responses", responsesWithBlock(f, block))
		if status != 200 {
			t.Fatalf("%s: %d %s", label, status, body)
		}
		raw := string(backend.gotMessages[len(backend.gotMessages)-1].ContentRaw)
		var parts []map[string]any
		if err := json.Unmarshal([]byte(raw), &parts); err != nil || len(parts) != 3 {
			t.Fatalf("%s: parts=%s", label, raw)
		}
		if parts[0]["text"] != "before" || parts[2]["text"] != "after" || parts[1]["type"] != "file" {
			t.Fatalf("%s: order lost: %s", label, raw)
		}
		fileObj := parts[1]["file"].(map[string]any)
		data := fileObj["file_data"].(string)
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(data, "data:application/pdf;base64,"))
		if err != nil || !bytes.Equal(decoded, pdfBytes) {
			t.Fatalf("%s: the provider did not receive identical PDF bytes", label)
		}
		if fileObj["filename"] != "contract.pdf" {
			t.Fatalf("%s: filename=%v", label, fileObj["filename"])
		}
	}
	check("file_id", `{"type":"input_file","file_id":"`+id+`"}`)
	check("file_data", `{"type":"input_file","filename":"contract.pdf","file_data":"data:application/pdf;base64,`+base64.StdEncoding.EncodeToString(pdfBytes)+`"}`)
	// Reuse: the same gateway id works for a second extraction.
	check("file_id reuse", `{"type":"input_file","file_id":"`+id+`"}`)
}

func TestInputFileBridgeRejectsBadInputsWithoutProviderCalls(t *testing.T) {
	t.Setenv("GW_FILES_DIR", t.TempDir())
	t.Setenv("GW_FILE_MAX_BYTES", "4096")
	backend := &fakeModelBackend{chat: modelgw.Completion{Content: "ok"}}
	f := newMediaFixtureBackend(t, backend)
	own := uploadInput(t, f, "ok.pdf", "application/pdf", pdfBytes)
	// A file belonging to another application.
	other, otherKey := "bridge-other-"+randomID(), "gwk_"+strings.Repeat("8", 32)
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO applications(id,name) VALUES($1,$1)`, other); err != nil {
		t.Fatal(err)
	}
	insertKey(t, other, otherKey)
	fs, _ := (&Server{Store: apiTestStore}).fileStore()
	foreign, err := fs.Save(context.Background(), other, "", "input", "x.pdf", "application/pdf", bytes.NewReader(pdfBytes))
	if err != nil {
		t.Fatal(err)
	}
	expired := uploadInput(t, f, "old.pdf", "application/pdf", pdfBytes)
	if _, err := apiTestStore.DB.Exec(context.Background(), `UPDATE files SET expires_at=now()-interval '1 minute' WHERE id=$1`, expired); err != nil {
		t.Fatal(err)
	}
	pdfURL := "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(pdfBytes)
	cases := []struct{ name, block, field string }{
		{"both sources", `{"type":"input_file","file_id":"` + own + `","file_data":"` + pdfURL + `","filename":"a.pdf"}`, "input[0].content[1]"},
		{"neither source", `{"type":"input_file"}`, "input[0].content[1]"},
		{"foreign id", `{"type":"input_file","file_id":"` + foreign.ID + `"}`, "input[0].content[1].file_id"},
		{"expired id", `{"type":"input_file","file_id":"` + expired + `"}`, "input[0].content[1].file_id"},
		{"unknown id", `{"type":"input_file","file_id":"nope"}`, "input[0].content[1].file_id"},
		{"not a data url", `{"type":"input_file","filename":"a.pdf","file_data":"https://example.com/a.pdf"}`, "input[0].content[1].file_data"},
		{"corrupt base64", `{"type":"input_file","filename":"a.pdf","file_data":"data:application/pdf;base64,!!!notbase64"}`, "input[0].content[1].file_data"},
		{"missing filename", `{"type":"input_file","file_data":"` + pdfURL + `"}`, "input[0].content[1].filename"},
		{"mime mismatch", `{"type":"input_file","filename":"a.pdf","file_data":"data:application/pdf;base64,` + base64.StdEncoding.EncodeToString([]byte("not a pdf at all")) + `"}`, "input[0].content[1]"},
		{"unsupported type", `{"type":"input_file","filename":"a.exe","file_data":"data:application/x-msdownload;base64,` + base64.StdEncoding.EncodeToString(pdfBytes) + `"}`, "input[0].content[1]"},
		{"over the limit", `{"type":"input_file","filename":"big.pdf","file_data":"data:application/pdf;base64,` + base64.StdEncoding.EncodeToString(append([]byte("%PDF-"), bytes.Repeat([]byte("x"), 5000)...)) + `"}`, "input[0].content[1].file_data"},
	}
	var filesBefore int
	_ = apiTestStore.DB.QueryRow(context.Background(), `SELECT count(*) FROM files`).Scan(&filesBefore)
	for _, c := range cases {
		status, body := modelPost(t, f.ts, f.key, "/v1/responses", responsesWithBlock(f, c.block))
		if status != 400 || !strings.Contains(body, `"field":"`+c.field+`"`) {
			t.Errorf("%s: status=%d body=%.300s", c.name, status, body)
		}
	}
	if backend.chatCalls != 0 || f.calls.Load() != 0 {
		t.Fatalf("invalid inputs reached a provider")
	}
	var filesAfter int
	_ = apiTestStore.DB.QueryRow(context.Background(), `SELECT count(*) FROM files`).Scan(&filesAfter)
	if filesAfter != filesBefore {
		t.Fatalf("invalid inputs left orphan files: %d -> %d", filesBefore, filesAfter)
	}
	// Deleting the file stops later use.
	if code, _ := modelDelete(t, f.ts, f.key, "/v1/files/"+own); code >= 300 {
		t.Fatalf("delete: %d", code)
	}
	if status, _ := modelPost(t, f.ts, f.key, "/v1/responses", responsesWithBlock(f, `{"type":"input_file","file_id":"`+own+`"}`)); status != 400 {
		t.Fatalf("a deleted file must not be usable, got %d", status)
	}
}

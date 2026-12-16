package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

type usageRow struct {
	Kind, Status, CostBasis string
	Units                   *int64
	Unit                    *string
	Logical                 *string
	Input                   *int64
}

func usageRowsFor(t *testing.T, profile string) []usageRow {
	t.Helper()
	rows, err := apiTestStore.DB.Query(context.Background(), `SELECT kind,status,cost_basis,units,unit,logical_request_id,input_tokens FROM requests WHERE profile=$1 ORDER BY id`, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []usageRow
	for rows.Next() {
		var v usageRow
		if err := rows.Scan(&v.Kind, &v.Status, &v.CostBasis, &v.Units, &v.Unit, &v.Logical, &v.Input); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

func TestEmbeddingUsageIsRecordedAsEmbedding(t *testing.T) {
	backend := &fakeModelBackend{}
	backend.embed.Object = "list"
	backend.embed.Data = []modelgw.Embedding{{Object: "embedding", Index: 0, Embedding: []float64{0.1, 0.2}}}
	backend.embed.Usage.PromptTokens = 10000
	backend.embed.Usage.TotalTokens = 10000
	f := newMediaFixtureBackend(t, backend)
	status, body := modelPost(t, f.ts, f.key, "/v1/embeddings", `{"model":"`+f.profile+`","input":"index me"}`)
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, body)
	}
	rows := usageRowsFor(t, f.profile)
	if len(rows) != 1 || rows[0].Kind != "embedding" || rows[0].Status != "succeeded" {
		t.Fatalf("rows=%+v", rows)
	}
	if rows[0].Units == nil || *rows[0].Units != 10000 || rows[0].Unit == nil || *rows[0].Unit != "input_tokens" {
		t.Fatalf("embedding units not recorded: %+v", rows[0])
	}
	if rows[0].CostBasis != "unknown" {
		t.Fatalf("an unpriced embedding must be unknown, not zero: %s", rows[0].CostBasis)
	}
	if rows[0].Logical == nil || *rows[0].Logical == "" {
		t.Fatal("logical request id missing")
	}
}

func TestFailedEmbeddingKeepsKind(t *testing.T) {
	backend := &fakeModelBackend{}
	f := newMediaFixtureBackend(t, backend)
	backend.errorByAccount = nil
	status, _ := modelPost(t, f.ts, f.key, "/v1/embeddings", `{"model":"`+f.profile+`","input":""}`)
	_ = status
	for _, r := range usageRowsFor(t, f.profile) {
		if r.Kind != "embedding" {
			t.Fatalf("failed embedding recorded as %s", r.Kind)
		}
	}
}

func TestMediaUsageUnitsAndUnknownCost(t *testing.T) {
	f := newMediaFixture(t)
	if status, body := modelPost(t, f.ts, f.key, "/v1/images/generations", `{"model":"`+f.profile+`","prompt":"x","n":3}`); status != 200 {
		t.Fatalf("image status=%d %s", status, body)
	}
	if status, body := f.transcribe(t, []byte(strings.Repeat("a", 2048))); status != 200 {
		t.Fatalf("audio status=%d %s", status, body)
	}
	rows := usageRowsFor(t, f.profile)
	if len(rows) != 2 {
		t.Fatalf("rows=%+v", rows)
	}
	if rows[0].Kind != "image" || *rows[0].Units != 3 || *rows[0].Unit != "images" {
		t.Fatalf("image row=%+v", rows[0])
	}
	if rows[1].Kind != "audio" || *rows[1].Units != 2048 || *rows[1].Unit != "audio_bytes" {
		t.Fatalf("audio row=%+v", rows[1])
	}
	for _, r := range rows {
		if r.CostBasis != "unknown" {
			t.Fatalf("media cost must be unknown, got %s", r.CostBasis)
		}
	}
}

func TestDuplicateAttemptDeliveryIsIgnored(t *testing.T) {
	f := newMediaFixture(t)
	ctx := context.Background()
	insert := `INSERT INTO requests(application_id,profile,kind,account_id,started_at,status,logical_request_id) SELECT a.application_id,$1,'chat',a.account_id,'2004-01-01T00:00:00Z','succeeded','dup-logical-1' FROM application_accounts a JOIN profiles p ON p.name=$1 LIMIT 1 ON CONFLICT DO NOTHING`
	for i := 0; i < 2; i++ {
		if _, err := apiTestStore.DB.Exec(ctx, insert, f.profile); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT count(*) FROM requests WHERE logical_request_id='dup-logical-1'`).Scan(&n)
	if n > 1 {
		t.Fatalf("duplicate delivery produced %d rows", n)
	}
}

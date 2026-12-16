package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

type embedBackend struct {
	fakeModelBackend
	byAccount map[string]func(in []string) (modelgw.Embeddings, error)
	calls     map[string]int
}

func (b *embedBackend) Embed(_ context.Context, account, _ string, in []string) (modelgw.Embeddings, error) {
	if b.calls == nil {
		b.calls = map[string]int{}
	}
	b.calls[account]++
	return b.byAccount[account](in)
}

func vectors(in []string, dim int, reverse bool) modelgw.Embeddings {
	out := modelgw.Embeddings{Object: "list", Model: "m"}
	for i, s := range in {
		v := make([]float64, dim)
		v[0] = float64(len(s))
		out.Data = append(out.Data, modelgw.Embedding{Object: "embedding", Index: i, Vector: v})
	}
	if reverse {
		for i, j := 0, len(out.Data)-1; i < j; i, j = i+1, j-1 {
			out.Data[i], out.Data[j] = out.Data[j], out.Data[i]
		}
	}
	out.Usage.PromptTokens = int64(len(in))
	out.Usage.TotalTokens = int64(len(in))
	return out
}

func TestEmbeddingBatchOrderLimitsAndUsage(t *testing.T) {
	be := &embedBackend{}
	f := newMediaFixtureBackend(t, be)
	be.byAccount = map[string]func([]string) (modelgw.Embeddings, error){}
	for _, acct := range accountsOf(t, f) {
		be.byAccount[acct] = func(in []string) (modelgw.Embeddings, error) { return vectors(in, 4, true), nil }
	}
	status, body := modelPost(t, f.ts, f.key, "/v1/embeddings", `{"model":"`+f.profile+`","input":["aa","bbbb","aa","c"]}`)
	if status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	// The provider returned the batch reversed; the gateway restores input order and keeps duplicates.
	i0, i1, i3 := strings.Index(body, `"index":0`), strings.Index(body, `"index":1`), strings.Index(body, `"index":3`)
	if !(i0 >= 0 && i0 < i1 && i1 < i3) || strings.Count(body, `"index"`) != 4 || !strings.Contains(body, `"prompt_tokens":4`) {
		t.Fatalf("order/usage: %s", body)
	}
	for name, req := range map[string]string{
		"empty string": `{"model":"` + f.profile + `","input":["ok",""]}`,
		"empty batch":  `{"model":"` + f.profile + `","input":[]}`,
		"too many":     `{"model":"` + f.profile + `","input":[` + strings.TrimSuffix(strings.Repeat(`"x",`, 257), ",") + `]}`,
	} {
		before := sum(be.calls)
		if status, _ := modelPost(t, f.ts, f.key, "/v1/embeddings", req); status != 400 {
			t.Errorf("%s: %d", name, status)
		}
		if sum(be.calls) != before {
			t.Errorf("%s reached the provider", name)
		}
	}
	if _, body := modelPost(t, f.ts, f.key, "/v1/embeddings", `{"model":"`+f.profile+`","input":["ok",""]}`); !strings.Contains(body, `"index":1`) {
		t.Fatalf("the failing input index must be reported: %s", body)
	}
}

func sum(m map[string]int) (n int) {
	for _, v := range m {
		n += v
	}
	return
}

func accountsOf(t *testing.T, f *mediaFixture) []string {
	t.Helper()
	rows, err := apiTestStore.DB.Query(context.Background(), `SELECT account_id FROM application_accounts WHERE application_id=(SELECT application_id FROM app_keys WHERE prefix=$1)`, f.key[:12])
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		out = append(out, a)
	}
	return out
}

func TestPinnedProfileRefusesIncompatibleFallback(t *testing.T) {
	be := &embedBackend{}
	f := newMediaFixtureBackend(t, be)
	accts := accountsOf(t, f)
	if len(accts) != 1 {
		t.Skipf("fixture has %d accounts", len(accts))
	}
	primary := accts[0]
	// A second account serving a different (same-dimension) model in a different space.
	second := "emb-second-" + randomID()[:6]
	ctx := context.Background()
	for _, q := range []string{
		fmt.Sprintf(`INSERT INTO accounts(id,name,engine,auth_method,config,state_volume,health,max_concurrency) SELECT '%s','%s',engine,auth_method,config,'%s-vol',health,max_concurrency FROM accounts WHERE id='%s'`, second, second, second, primary),
		fmt.Sprintf(`INSERT INTO application_accounts(application_id,account_id) SELECT application_id,'%s' FROM application_accounts WHERE account_id='%s'`, second, primary),
		fmt.Sprintf(`UPDATE profiles SET embedding_space='space-a:4:l2:float', embedding_dimensions=4 WHERE name='%s'`, f.profile),
		fmt.Sprintf(`UPDATE profile_targets SET embedding_space='space-a:4:l2:float', account_id='%s' WHERE profile_id=(SELECT id FROM profiles WHERE name='%s')`, primary, f.profile),
		fmt.Sprintf(`INSERT INTO profile_targets(profile_id,position,engine,model,account_id,embedding_space) SELECT profile_id,1,engine,'other-model','%s','space-b:4:l2:float' FROM profile_targets WHERE account_id='%s' LIMIT 1`, second, primary),
	} {
		if _, err := apiTestStore.DB.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	be.byAccount = map[string]func([]string) (modelgw.Embeddings, error){
		primary: func([]string) (modelgw.Embeddings, error) {
			return modelgw.Embeddings{}, &modelgw.HTTPError{StatusCode: 503, Message: "down"}
		},
		second: func(in []string) (modelgw.Embeddings, error) { return vectors(in, 4, false), nil },
	}
	status, body := modelPost(t, f.ts, f.key, "/v1/embeddings", `{"model":"`+f.profile+`","input":["a","b"]}`)
	if status != 409 || !strings.Contains(body, "embedding_space_mismatch") || strings.Contains(body, `"embedding":`) {
		t.Fatalf("an incompatible fallback must be refused before any vector is returned: %d %s", status, body)
	}
	if be.calls[second] != 0 {
		t.Fatalf("the incompatible target was called %d times", be.calls[second])
	}
	// A compatible fallback is allowed and advertises the space.
	_, _ = apiTestStore.DB.Exec(ctx, `UPDATE profile_targets SET embedding_space='space-a:4:l2:float' WHERE account_id=$1`, second)
	status, body = modelPost(t, f.ts, f.key, "/v1/embeddings", `{"model":"`+f.profile+`","input":["a","b"]}`)
	if status != 200 || !strings.Contains(body, `"embedding_space":"space-a:4:l2:float"`) || !strings.Contains(body, `"dimensions":4`) {
		t.Fatalf("compatible fallback: %d %s", status, body)
	}
}

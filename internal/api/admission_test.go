package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/admission"
)

func TestAcquireEnforcesPerApplicationLimit(t *testing.T) {
	testServer(t)
	ctx := context.Background()
	cases := []struct {
		name         string
		maxInflight  int
		env          string
		tasks        []string
		wantLimited  bool
		wantLimit    int
		wantInflight int
	}{
		{"counts queued and running", 2, "", []string{"queued", "running", "succeeded"}, true, 2, 2},
		{"passes below the limit", 2, "", []string{"queued"}, false, 0, 0},
		{"falls back to the global default", 0, "1", []string{"running"}, true, 1, 1},
		{"unlimited by default", 0, "", []string{"queued", "queued", "running"}, false, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GW_APP_MAX_INFLIGHT", tc.env)
			app := "admission-" + randomID()
			if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name,max_inflight,priority) VALUES($1,$1,$2,3)`, app, tc.maxInflight); err != nil {
				t.Fatal(err)
			}
			for i, status := range tc.tasks {
				if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO tasks(id,application_id,profile,status,input) VALUES($1,$2,'p',$3,'{}')`, fmt.Sprintf("%s-task-%d", app, i), app, status); err != nil {
					t.Fatal(err)
				}
			}
			tx, err := apiTestStore.DB.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			var limited *admission.LimitError
			priority, err := admission.Admit(ctx, tx, app)
			if errors.As(err, &limited) != tc.wantLimited {
				t.Fatalf("limited = %v, want %v", errors.As(err, &limited), tc.wantLimited)
			}
			if priority != 3 {
				t.Fatalf("priority = %d, want the application's 3", priority)
			}
			if tc.wantLimited && (limited.Limit != tc.wantLimit || limited.Inflight != tc.wantInflight) {
				t.Fatalf("LimitError = %+v, want limit %d inflight %d", limited, tc.wantLimit, tc.wantInflight)
			}
		})
	}
}

func TestSubmitTaskReturns429WhenApplicationIsAtCapacity(t *testing.T) {
	ts, admin := testServer(t)
	ctx := context.Background()
	base := ts.URL

	status, app := requestJSON(t, http.MethodPost, base+"/admin/v1/applications", admin, map[string]any{
		"name": "capacity-" + randomID(), "max_inflight": 1,
	})
	if status != http.StatusCreated {
		t.Fatalf("create app: status=%d body=%v", status, app)
	}
	appID := app["id"].(string)
	_, key := requestJSON(t, http.MethodPost, base+"/admin/v1/applications/"+appID+"/keys", admin, map[string]any{})

	profile := "capacity-profile-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO profiles(id,name,kind,timeout_s) VALUES($1,$1,'agent',600)`, profile); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO tasks(id,application_id,profile,status,input) VALUES($1,$2,$3,'queued','{}')`, "capacity-task-"+randomID(), appID, profile); err != nil {
		t.Fatal(err)
	}

	req, err := http.NewRequest(http.MethodPost, base+"/v1/tasks", strings.NewReader(`{"profile":"`+profile+`","input":{"instructions":"hello"}}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key["key"].(string))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", resp.StatusCode)
	}
	if got := resp.Header.Get("Retry-After"); got != "5" {
		t.Fatalf("Retry-After = %q, want 5", got)
	}
	var out struct {
		Error struct {
			Type    string         `json:"type"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Error.Type != "rate_limited" || out.Error.Details["limit"] != float64(1) {
		t.Fatalf("error = %+v", out.Error)
	}
}

func TestChatReturns429WhenApplicationIsAtCapacity(t *testing.T) {
	fake := &fakeTaskSubmitter{submitErr: &admission.LimitError{Inflight: 2, Limit: 2, RetryAfter: 5 * time.Second}}
	s := &Server{Tasks: fake}
	body := `{"model":"chat-fast","messages":[{"role":"user","content":"hi"}]}`
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	r = r.WithContext(context.WithValue(r.Context(), appContextKey{}, "app-1"))
	r = contextWithID(r, "request-1")
	w := httptest.NewRecorder()
	s.chatCompletions(w, r)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429: %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Retry-After"); got != "5" {
		t.Fatalf("Retry-After = %q, want 5", got)
	}
	var out envelope
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Error.Type != "rate_limited" {
		t.Fatalf("error type = %q, want rate_limited", out.Error.Type)
	}
}

func TestAdmitEnforcesMonthlyBudget(t *testing.T) {
	testServer(t)
	ctx := context.Background()
	cases := []struct {
		name        string
		budget      float64
		currentCost float64
		oldCost     float64
		wantBlocked bool
	}{
		{"spent below the budget", 10, 3, 0, false},
		{"spent at the budget", 10, 10, 0, true},
		{"previous months do not count", 10, 1, 100, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := "budget-" + randomID()
			if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name,budget_usd) VALUES($1,$1,$2)`, app, tc.budget); err != nil {
				t.Fatal(err)
			}
			if tc.currentCost > 0 {
				if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO requests(application_id,profile,kind,started_at,duration_ms,status,cost_usd) VALUES($1,'p','chat',now(),1,'succeeded',$2)`, app, tc.currentCost); err != nil {
					t.Fatal(err)
				}
			}
			if tc.oldCost > 0 {
				if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO requests(application_id,profile,kind,started_at,duration_ms,status,cost_usd) VALUES($1,'p','chat',now()-interval '2 months',1,'succeeded',$2)`, app, tc.oldCost); err != nil {
					t.Fatal(err)
				}
			}
			tx, err := apiTestStore.DB.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			var budgetErr *admission.BudgetError
			_, err = admission.Admit(ctx, tx, app)
			if errors.As(err, &budgetErr) != tc.wantBlocked {
				t.Fatalf("limited = %v, want %v (err %v)", errors.As(err, &budgetErr), tc.wantBlocked, err)
			}
		})
	}
}

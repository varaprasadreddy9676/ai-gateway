package router

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

var testDB *pgxpool.Pool
var container string

func TestMain(m *testing.M) {
	ctx := context.Background()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, "SKIP router database tests: cannot reserve a free port:", err)
		os.Exit(0)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	if _, err = exec.LookPath("docker"); err != nil {
		fmt.Fprintln(os.Stderr, "SKIP router database tests: Docker is not installed")
		os.Exit(0)
	}
	out, err := exec.Command("docker", "run", "-d", "--rm", "-e", "POSTGRES_PASSWORD=gw", "-e", "POSTGRES_USER=gw", "-e", "POSTGRES_DB=gw", "-p", fmt.Sprintf("127.0.0.1:%d:5432", port), "postgres:17").Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "SKIP router database tests: Docker could not start postgres:17:", err)
		os.Exit(0)
	}
	container = string(out[:len(out)-1])
	dsn := fmt.Sprintf("postgres://gw:gw@127.0.0.1:%d/gw?sslmode=disable", port)
	for i := 0; i < 60; i++ {
		testDB, err = pgxpool.New(ctx, dsn)
		if err == nil && testDB.Ping(ctx) == nil {
			break
		}
		if testDB != nil {
			testDB.Close()
		}
		time.Sleep(time.Second)
	}
	if testDB == nil || testDB.Ping(ctx) != nil {
		fmt.Fprintln(os.Stderr, "SKIP router database tests: postgres:17 did not become ready")
		os.Exit(0)
	}
	files, _ := filepath.Glob("../store/migrations/*.sql")
	sort.Strings(files)
	for _, f := range files {
		sql, err := os.ReadFile(f)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		ddl := string(sql) // goose directives are SQL comments; keep only the Up part
		if k := strings.Index(ddl, "-- +goose Down"); k >= 0 {
			ddl = ddl[:k]
		}
		if _, err = testDB.Exec(ctx, ddl); err != nil {
			fmt.Fprintln(os.Stderr, "migration failed:", f, err)
			exec.Command("docker", "rm", "-f", container).Run()
			os.Exit(1)
		}
	}
	code := m.Run()
	testDB.Close()
	exec.Command("docker", "rm", "-f", container).Run()
	os.Exit(code)
}

func seed(t *testing.T) (string, string) {
	t.Helper()
	ctx := context.Background()
	app := "app-" + fmt.Sprint(time.Now().UnixNano())
	profile := "p-" + app
	acct := "a-" + app
	for _, q := range []struct {
		sql  string
		args []any
	}{{"INSERT INTO applications(id,name) VALUES($1,$1)", []any{app}}, {"INSERT INTO profiles(id,name,kind) VALUES($1,$1,'agent')", []any{profile}}, {"INSERT INTO accounts(id,name,engine,auth_method,state_volume) VALUES($1,$1,'codex','subscription',$1)", []any{acct}}, {"INSERT INTO application_accounts VALUES($1,$2)", []any{app, acct}}, {"INSERT INTO profile_targets(profile_id,position,engine,model) VALUES($1,0,'codex','m')", []any{profile}}} {
		if _, e := testDB.Exec(ctx, q.sql, q.args...); e != nil {
			t.Fatal(e)
		}
	}
	return app, profile
}
func TestRouterUsesOnlyAllowedAccounts(t *testing.T) {
	app, p := seed(t)
	c, _, e := Select(context.Background(), testDB, app, p, nil)
	if e != nil || c.AccountID != "a-"+app {
		t.Fatalf("candidate=%+v err=%v", c, e)
	}
}
func TestRouterSkipsCooldownDisabledAndFull(t *testing.T) {
	app, p := seed(t)
	ctx := context.Background()
	id := "a-" + app
	if _, e := testDB.Exec(ctx, "UPDATE accounts SET enabled=false WHERE id=$1", id); e != nil {
		t.Fatal(e)
	}
	if _, _, e := Select(ctx, testDB, app, p, nil); e == nil {
		t.Fatal("disabled account selected")
	}
	if _, e := testDB.Exec(ctx, "UPDATE accounts SET enabled=true,cooldown_until=now()+interval '1 minute' WHERE id=$1", id); e != nil {
		t.Fatal(e)
	}
	if _, _, e := Select(ctx, testDB, app, p, nil); e == nil {
		t.Fatal("cooling account selected")
	}
	if _, e := testDB.Exec(ctx, "UPDATE accounts SET cooldown_until=NULL,max_concurrency=1 WHERE id=$1", id); e != nil {
		t.Fatal(e)
	}
	if _, e := testDB.Exec(ctx, "INSERT INTO tasks(id,application_id,profile,status,input,account_id) VALUES($1,$2,$3,'running','{}',$4)", "task-"+app, app, p, id); e != nil {
		t.Fatal(e)
	}
	if _, _, e := Select(ctx, testDB, app, p, nil); e == nil {
		t.Fatal("full account selected")
	}
}
func TestNoEligibleAccountDetails(t *testing.T) {
	app, p := seed(t)
	_, skips, e := Select(context.Background(), testDB, app, p, nil)
	if e != nil {
		t.Fatal(e)
	}
	_ = skips
	id := "a-" + app
	_, _ = testDB.Exec(context.Background(), "UPDATE accounts SET health='down' WHERE id=$1", id)
	_, skips, e = Select(context.Background(), testDB, app, p, nil)
	if e == nil || len(skips) != 1 || skips[0].Reason != "health_down" {
		t.Fatalf("skips=%+v err=%v", skips, e)
	}
}
func TestRouterNamedAccountMustBeAllowed(t *testing.T) {
	app, p := seed(t)
	ctx := context.Background()
	other := "other-" + app
	_, e := testDB.Exec(ctx, "INSERT INTO accounts(id,name,engine,auth_method,state_volume) VALUES($1,$1,'codex','subscription',$1)", other)
	if e == nil {
		_, e = testDB.Exec(ctx, "UPDATE profile_targets SET account_id=$2 WHERE profile_id=$1", p, other)
	}
	if e != nil {
		t.Fatal(e)
	}
	_, _, e = Select(ctx, testDB, app, p, nil)
	if e == nil {
		t.Fatal("selected account outside allow-list")
	}
}
func TestCooldownBackoff(t *testing.T) {
	app, _ := seed(t)
	ctx := context.Background()
	id := "a-" + app
	for _, seconds := range []int{59, 119, 239, 299} {
		if e := RecordFailure(ctx, testDB, id, 0); e != nil {
			t.Fatal(e)
		}
		var got int
		if e := testDB.QueryRow(ctx, "SELECT ceil(extract(epoch from cooldown_until-now()))::int FROM accounts WHERE id=$1", id).Scan(&got); e != nil {
			t.Fatal(e)
		}
		if got < seconds || got > seconds+2 {
			t.Fatalf("cooldown=%d expected around %d", got, seconds)
		}
	}
	if e := RecordSuccess(ctx, testDB, id); e != nil {
		t.Fatal(e)
	}
	var n int
	if e := testDB.QueryRow(ctx, "SELECT count(*) FROM accounts WHERE id=$1 AND cooldown_until IS NULL", id).Scan(&n); e != nil || n != 1 {
		t.Fatalf("reset=%d err=%v", n, e)
	}
}

func TestRouterPrefersLeastBusyAndFallsBack(t *testing.T) {
	app, p := seed(t)
	ctx := context.Background()
	first, second := "a-"+app, "b-"+app
	if _, e := testDB.Exec(ctx, "INSERT INTO accounts(id,name,engine,auth_method,state_volume,max_concurrency) VALUES($1,$1,'codex','subscription',$1,5)", second); e != nil {
		t.Fatal(e)
	}
	if _, e := testDB.Exec(ctx, "INSERT INTO application_accounts(application_id,account_id) VALUES($1,$2)", app, second); e != nil {
		t.Fatal(e)
	}
	if _, e := testDB.Exec(ctx, "UPDATE accounts SET max_concurrency=5 WHERE id=$1", first); e != nil {
		t.Fatal(e)
	}
	if _, e := testDB.Exec(ctx, "INSERT INTO tasks(id,application_id,profile,status,input,account_id) VALUES($1,$2,$3,'running','{}',$4)", "busy-"+app, app, p, first); e != nil {
		t.Fatal(e)
	}
	c, _, e := Select(ctx, testDB, app, p, nil)
	if e != nil || c.AccountID != second {
		t.Fatalf("want least busy %s, got %+v err=%v", second, c, e)
	}
	c, skips, e := Select(ctx, testDB, app, p, map[string]bool{second: true})
	if e != nil || c.AccountID != first || len(skips) != 1 || skips[0].Reason != "already_tried" {
		t.Fatalf("fallback: %+v skips=%+v err=%v", c, skips, e)
	}
	if _, _, e = Select(ctx, testDB, app, p, map[string]bool{first: true, second: true}); e == nil {
		t.Fatal("expected no eligible account once both were tried")
	}
}

func TestRetryAfterOverridesBackoff(t *testing.T) {
	app, _ := seed(t)
	ctx := context.Background()
	id := "a-" + app
	if e := RecordFailure(ctx, testDB, id, 10*time.Second); e != nil {
		t.Fatal(e)
	}
	var got int
	if e := testDB.QueryRow(ctx, "SELECT ceil(extract(epoch from cooldown_until-now()))::int FROM accounts WHERE id=$1", id).Scan(&got); e != nil || got > 11 {
		t.Fatalf("cooldown=%d err=%v", got, e)
	}
}

func TestRouterSkipsModelAccountWithoutCredential(t *testing.T) {
	app := "model-app-" + fmt.Sprint(time.Now().UnixNano())
	profile := "model-profile-" + app
	account := "model-account-" + app
	ctx := context.Background()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO applications(id,name) VALUES($1,$1)`, []any{app}},
		{`INSERT INTO profiles(id,name,kind) VALUES($1,$1,'model')`, []any{profile}},
		{`INSERT INTO accounts(id,name,engine,auth_method,state_volume) VALUES($1,$1,'openai','api_key',$1)`, []any{account}},
		{`INSERT INTO application_accounts(application_id,account_id) VALUES($1,$2)`, []any{app, account}},
		{`INSERT INTO profile_targets(profile_id,position,engine,model) VALUES($1,0,'openai','gpt-test')`, []any{profile}},
	} {
		if _, err := testDB.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	_, skips, err := Select(ctx, testDB, app, profile, nil)
	if err == nil || len(skips) != 1 || skips[0].Reason != "credentials_missing" {
		t.Fatalf("skips=%+v err=%v", skips, err)
	}
	if _, err = testDB.Exec(ctx, `UPDATE accounts SET secret_enc='configured' WHERE id=$1`, account); err != nil {
		t.Fatal(err)
	}
	candidate, _, err := Select(ctx, testDB, app, profile, nil)
	if err != nil || candidate.AccountID != account {
		t.Fatalf("candidate=%+v err=%v", candidate, err)
	}
}

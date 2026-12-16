package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestDoctorOfflineReportsMissingDependenciesWithoutLeakingConfig(t *testing.T) {
	env := map[string]string{
		"GW_DOCKER_SOCKET":  "/nonexistent/docker.sock",
		"GW_DATABASE_URL":   "postgres://gwuser:S3CRET-PW@db.internal.example:5432/gw",
		"GW_BIFROST_URL":    "https://bifrost.internal.example/?token=URLSECRET",
		"GW_BIFROST_TOKEN":  "TOKSECRET",
		"GW_WORKSPACE_ROOT": "/srv/private-projects",
	}
	rep := runDoctor(context.Background(), func(k string) string { return env[k] }, nil, errors.New("dial tcp db.internal.example:5432 password=S3CRET-PW refused"))
	var buf bytes.Buffer
	printDoctor(&buf, rep, true)
	printDoctor(&buf, rep, false)
	out := buf.String()
	for _, secret := range []string{"S3CRET-PW", "db.internal.example", "TOKSECRET", "URLSECRET", "private-projects", "gwuser"} {
		if strings.Contains(out, secret) {
			t.Fatalf("diagnostic output leaked %q:\n%s", secret, out)
		}
	}
	if rep.Database.Reachable || rep.Operations["chat_and_embeddings"] || rep.Operations["agent_tasks"] {
		t.Fatalf("nothing can be ready without a database: %+v", rep)
	}
	if !strings.Contains(strings.Join(rep.Next, " "), "gw migrate") {
		t.Fatalf("next actions: %v", rep.Next)
	}
}

func TestDoctorOfflineModeWithNothingConfigured(t *testing.T) {
	rep := runDoctor(context.Background(), func(k string) string {
		if k == "GW_DOCKER_SOCKET" {
			return "/nonexistent/docker.sock"
		}
		return ""
	}, nil, nil)
	if !strings.HasPrefix(rep.Mode, "offline") || len(rep.Next) < 2 {
		t.Fatalf("%+v", rep)
	}
}

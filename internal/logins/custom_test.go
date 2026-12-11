package logins

import (
	"reflect"
	"testing"
)

func TestCustomLoginAndHealthCommands(t *testing.T) {
	raw := []byte(`{"command":["agent","run"],"login_command":["agent","login","--state","{state}"],"logout_command":["agent","logout"],"health_command":["agent","status"],"env":{"AGENT_HOME":"{state}"}}`)
	cmd, env, dest := loginCommand("custom", raw)
	if !reflect.DeepEqual(cmd, []string{"agent", "login", "--state", "/state"}) || dest != "/state" {
		t.Fatalf("login cmd=%v dest=%s", cmd, dest)
	}
	envMap := map[string]string{}
	for _, item := range env {
		for i := range item {
			if item[i] == '=' {
				envMap[item[:i]] = item[i+1:]
				break
			}
		}
	}
	if envMap["HOME"] != "/state" || envMap["AGENT_HOME"] != "/state" {
		t.Fatalf("env=%v", env)
	}
	cmd, _, _ = healthCommand("custom", raw)
	if !reflect.DeepEqual(cmd, []string{"agent", "status"}) {
		t.Fatalf("health cmd=%v", cmd)
	}
	if cmd, _, _ := healthCommand("custom", []byte(`{"command":["agent"]}`)); !reflect.DeepEqual(cmd, []string{"true"}) {
		t.Fatalf("default health cmd=%v", cmd)
	}
}

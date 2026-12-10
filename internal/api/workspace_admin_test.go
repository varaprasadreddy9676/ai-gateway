package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

func TestAdminApplicationAllowWorkspaces(t *testing.T) {
	ts, token := testServer(t)

	doJSON := func(method, url string, payload any) (int, map[string]any) {
		t.Helper()
		var body *bytes.Reader
		if payload != nil {
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			body = bytes.NewReader(raw)
		} else {
			body = bytes.NewReader(nil)
		}
		req, err := http.NewRequest(method, url, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	code, created := doJSON(http.MethodPost, ts.URL+"/admin/v1/applications", map[string]any{
		"name":             "ws-app-" + randomID(),
		"allow_workspaces": true,
	})
	if code != http.StatusCreated || created["allow_workspaces"] != true {
		t.Fatalf("create app status=%d body=%v", code, created)
	}
	appID, _ := created["id"].(string)

	code, details := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/applications/"+appID+"/details", token, nil)
	if code != http.StatusOK {
		t.Fatalf("details status=%d body=%v", code, details)
	}
	appObj, _ := details["application"].(map[string]any)
	if appObj["allow_workspaces"] != true {
		t.Fatalf("details application allow_workspaces=%v", appObj)
	}

	code, updated := doJSON(http.MethodPut, ts.URL+"/admin/v1/applications/"+appID, map[string]any{
		"name":             created["name"],
		"allow_workspaces": false,
	})
	if code != http.StatusOK || updated["allow_workspaces"] != false {
		t.Fatalf("update app status=%d body=%v", code, updated)
	}

	code, defaultApp := doJSON(http.MethodPost, ts.URL+"/admin/v1/applications", map[string]any{
		"name": "default-app-" + randomID(),
	})
	if code != http.StatusCreated || defaultApp["allow_workspaces"] != false {
		t.Fatalf("default app status=%d body=%v", code, defaultApp)
	}
}

package modelgw

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBifrostAccountSync(t *testing.T) {
	var creates, updates, deletes, keyCreates, keyDeletes int
	var createBody, updateBody, keyBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/config" && r.Method == http.MethodPut {
			w.WriteHeader(200)
			return
		}
		if r.URL.Path == "/api/providers/acct-account-1" && r.Method == http.MethodGet {
			if creates == 0 {
				http.NotFound(w, r)
				return
			}
			_, _ = io.WriteString(w, `{"provider":"acct-account-1"}`)
			return
		}
		if r.URL.Path == "/api/providers" && r.Method == http.MethodPost {
			creates++
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &createBody)
			w.WriteHeader(201)
			return
		}
		if r.URL.Path == "/api/providers/acct-account-1" && r.Method == http.MethodPut {
			updates++
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &updateBody)
			w.WriteHeader(200)
			return
		}
		if r.URL.Path == "/api/providers/acct-account-1/keys" && r.Method == http.MethodGet {
			if keyCreates == 0 {
				_, _ = io.WriteString(w, `{"keys":[]}`)
			} else {
				_, _ = io.WriteString(w, `{"keys":[{"id":"key-id"}]}`)
			}
			return
		}
		if r.URL.Path == "/api/providers/acct-account-1/keys" && r.Method == http.MethodPost {
			keyCreates++
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &keyBody)
			w.WriteHeader(201)
			return
		}
		if r.URL.Path == "/api/providers/acct-account-1/keys/key-id" && r.Method == http.MethodDelete {
			keyDeletes++
			w.WriteHeader(204)
			return
		}
		if r.URL.Path == "/api/providers/acct-account-1" && r.Method == http.MethodDelete {
			deletes++
			w.WriteHeader(204)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	b, err := NewBifrost(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	a := Account{ID: "account-1", Engine: "openai_compatible", AuthMethod: "none", Config: json.RawMessage(`{"base_url":"http://mock:18080/v1"}`)}
	if err = b.Sync(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if creates != 1 {
		t.Fatalf("create calls=%d", creates)
	}
	provider := createBody["provider"]
	if provider != "acct-account-1" {
		t.Fatalf("provider=%v", provider)
	}
	custom := createBody["custom_provider_config"].(map[string]any)
	if custom["base_provider_type"] != "openai" {
		t.Fatalf("custom config=%v", custom)
	}
	if custom["is_key_less"] != true {
		t.Fatalf("local account should be keyless: %v", custom)
	}
	if _, ok := createBody["keys"]; ok {
		t.Fatalf("provider config unexpectedly includes keys: %v", createBody)
	}
	a.AuthMethod = "api_key"
	a.APIKey = "encrypted-key-decrypted-for-provider"
	if err = b.Sync(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if updates != 1 || updateBody["provider"] != nil || keyCreates != 1 || keyDeletes != 0 {
		t.Fatalf("update calls=%d key creates=%d deletes=%d body=%v", updates, keyCreates, keyDeletes, updateBody)
	}
	if keyBody["value"] != "encrypted-key-decrypted-for-provider" {
		t.Fatalf("credential key body=%v", keyBody)
	}
	if err = b.Sync(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if keyCreates != 2 || keyDeletes != 1 {
		t.Fatalf("key replacement create=%d delete=%d", keyCreates, keyDeletes)
	}
	if err = b.Delete(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	if deletes != 1 {
		t.Fatalf("delete calls=%d", deletes)
	}
}

func TestUnavailableBifrostIsExplicit(t *testing.T) {
	if _, err := NewBifrost("", ""); err == nil || !strings.Contains(err.Error(), "BIFROST_URL") {
		t.Fatalf("err=%v", err)
	}
}

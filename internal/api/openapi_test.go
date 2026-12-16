package api

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"gopkg.in/yaml.v3"
)

type openAPIDoc struct {
	Paths      map[string]map[string]yaml.Node `yaml:"paths"`
	Components struct {
		Schemas map[string]struct {
			Required   []string             `yaml:"required"`
			Properties map[string]yaml.Node `yaml:"properties"`
		} `yaml:"schemas"`
	} `yaml:"components"`
}

func loadOpenAPIDoc(t *testing.T) openAPIDoc {
	t.Helper()
	specPath := filepath.Join("..", "..", "api", "openapi.yaml")
	raw, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("read openapi spec %s: %v", specPath, err)
	}
	var doc openAPIDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse openapi yaml: %v", err)
	}
	return doc
}

func normalizeRoutePath(p string) string {
	p = regexp.MustCompile(`\{([a-zA-Z_]+):[^}]*\}`).ReplaceAllString(p, "{$1}")
	if strings.HasSuffix(p, "/*") {
		p = strings.TrimSuffix(p, "*") + "{path}"
	}
	p = strings.ReplaceAll(p, "//", "/")
	if len(p) > 1 {
		p = strings.TrimSuffix(p, "/")
	}
	return p
}

func TestOpenAPIRouteParity(t *testing.T) {
	doc := loadOpenAPIDoc(t)

	srv := &Server{}
	router := srv.Handler().(chi.Routes)

	codeRoutes := map[string]bool{}
	err := chi.Walk(router, func(method string, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		route = normalizeRoutePath(route)
		if route == "/console" || strings.HasPrefix(route, "/console/") {
			return nil
		}
		if method == http.MethodHead || method == http.MethodOptions {
			return nil
		}
		if strings.HasSuffix(route, "/*") {
			return nil
		}
		codeRoutes[strings.ToUpper(method)+" "+route] = true
		return nil
	})
	if err != nil {
		t.Fatalf("chi.Walk: %v", err)
	}

	specRoutes := map[string]bool{}
	httpMethods := map[string]bool{"get": true, "post": true, "put": true, "patch": true, "delete": true}
	for path, methods := range doc.Paths {
		norm := normalizeRoutePath(path)
		for m := range methods {
			lm := strings.ToLower(m)
			if httpMethods[lm] {
				specRoutes[strings.ToUpper(lm)+" "+norm] = true
			}
		}
	}

	var missingInSpec []string
	for key := range codeRoutes {
		if !specRoutes[key] {
			missingInSpec = append(missingInSpec, key)
		}
	}
	sort.Strings(missingInSpec)
	if len(missingInSpec) > 0 {
		t.Fatalf("routes registered in Server.Handler() missing from api/openapi.yaml:\n%s", strings.Join(missingInSpec, "\n"))
	}

	var extraInSpec []string
	for key := range specRoutes {
		if !codeRoutes[key] {
			extraInSpec = append(extraInSpec, key)
		}
	}
	sort.Strings(extraInSpec)
	if len(extraInSpec) > 0 {
		t.Fatalf("routes in api/openapi.yaml not registered in Server.Handler():\n%s", strings.Join(extraInSpec, "\n"))
	}
}

func TestOpenAPIRuntimeContract(t *testing.T) {
	doc := loadOpenAPIDoc(t)
	ts, admin := testServer(t)

	status, appOut := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications", admin, map[string]any{"name": "openapi-contract-app"})
	if status != http.StatusCreated {
		t.Fatalf("create app status=%d body=%v", status, appOut)
	}
	appID, _ := appOut["id"].(string)
	status, keyOut := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications/"+appID+"/keys", admin, map[string]any{})
	if status != http.StatusCreated {
		t.Fatalf("create key status=%d body=%v", status, keyOut)
	}
	appKey, _ := keyOut["key"].(string)

	assertSchemaKeys := func(t *testing.T, schemaName string, decoded map[string]any) {
		t.Helper()
		sch, ok := doc.Components.Schemas[schemaName]
		if !ok {
			t.Fatalf("schema %q not found in openapi.yaml", schemaName)
		}
		for _, reqField := range sch.Required {
			if _, exists := decoded[reqField]; !exists {
				t.Errorf("schema %s missing required field %q in response: %v", schemaName, reqField, decoded)
			}
		}
	}

	t.Run("probes and auth config", func(t *testing.T) {
		for _, tc := range []struct {
			path   string
			schema string
		}{
			{"/healthz", "HealthResponse"},
			{"/readyz", "ReadyResponse"},
			{"/admin/v1/auth/config", "AuthConfig"},
		} {
			resp, err := http.Get(ts.URL + tc.path)
			if err != nil {
				t.Fatalf("GET %s: %v", tc.path, err)
			}
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET %s = %d: %s", tc.path, resp.StatusCode, string(raw))
			}
			if resp.Header.Get("X-Request-ID") == "" {
				t.Fatalf("GET %s missing X-Request-ID", tc.path)
			}
			var decoded map[string]any
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatalf("decode %s: %v", tc.path, err)
			}
			assertSchemaKeys(t, tc.schema, decoded)
		}
	})

	t.Run("admin endpoints contract", func(t *testing.T) {
		for _, tc := range []struct {
			path   string
			schema string
		}{
			{"/admin/v1/me", "AuthMe"},
			{"/admin/v1/usage", "UsageSummary"},
			{"/admin/v1/usage/prices", "ModelPriceListResponse"},
			{"/admin/v1/observability/summary", "ObservabilitySummary"},
			{"/admin/v1/audit", "AuditListResponse"},
			{"/admin/v1/engines", "EnginesListResponse"},
		} {
			code, decoded := requestJSON(t, http.MethodGet, ts.URL+tc.path, admin, nil)
			if code != http.StatusOK {
				t.Fatalf("GET %s = %d: %v", tc.path, code, decoded)
			}
			assertSchemaKeys(t, tc.schema, decoded)
		}
	})

	t.Run("public v1 models and error envelope", func(t *testing.T) {
		code, decoded := requestJSON(t, http.MethodGet, ts.URL+"/v1/models", appKey, nil)
		if code != http.StatusOK {
			t.Fatalf("GET /v1/models = %d: %v", code, decoded)
		}
		assertSchemaKeys(t, "ModelListResponse", decoded)

		code404, err404 := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/applications/does-not-exist/details", admin, nil)
		if code404 != http.StatusNotFound {
			t.Fatalf("expected 404, got %d: %v", code404, err404)
		}
		assertSchemaKeys(t, "ErrorEnvelope", err404)
	})
}

package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"imalive/internal/handlers"
	"imalive/internal/openapi"
)

func newHandler() http.Handler {
	return New(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("# prom")) }), "test")
}

func do(h http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestRedirectSlashesLikeStarlette(t *testing.T) {
	h := newHandler()
	for path, loc := range map[string]string{"/v1": "/v1/", "/health/": "/health", "/v1/metrics/?a=b": "/v1/metrics?a=b"} {
		rec := do(h, http.MethodGet, path)
		if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != loc {
			t.Errorf("%s: %d -> %q, want 307 -> %q", path, rec.Code, rec.Header().Get("Location"), loc)
		}
	}
}

func TestFastAPIErrorBodies(t *testing.T) {
	h := newHandler()
	if rec := do(h, http.MethodGet, "/nope"); rec.Code != 404 || rec.Body.String() != `{"detail":"Not Found"}` {
		t.Errorf("404: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, http.MethodPost, "/v1/manifest"); rec.Code != 405 || rec.Body.String() != `{"detail":"Method Not Allowed"}` {
		t.Errorf("405: %d %s", rec.Code, rec.Body)
	}
}

func TestCorrelationIDIsReusedWhenValid(t *testing.T) {
	h := newHandler()
	req := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
	req.Header.Set("x-imalive-cid", "3f1b2c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("x-imalive-cid"); got != "3f1b2c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d" {
		t.Errorf("cid = %q", got)
	}
	if rec := do(h, http.MethodGet, "/v1/health"); len(rec.Header().Get("x-imalive-cid")) != 36 {
		t.Errorf("generated cid = %q", rec.Header().Get("x-imalive-cid"))
	}
}

// Every API route is in the spec with a documented 200 body, every doc entry
// matches a registered route, and the documentation routes stay out of it.
func TestOpenAPIDocumentsEveryRoute(t *testing.T) {
	h := newHandler()
	rec := do(h, http.MethodGet, "/openapi.json")
	var spec openapi.Spec
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatal(err)
	}
	docs := handlers.EndpointDocs()
	seen := 0
	for path, item := range spec.Paths {
		if handlers.DocsRoutes[path] {
			t.Errorf("%s should not be documented", path)
		}
		for method, op := range item {
			key := strings.ToUpper(method) + " " + path
			if _, ok := docs[key]; !ok {
				t.Errorf("%s has no EndpointDoc", key)
			}
			if resp := op.Responses["200"]; len(resp.Content) == 0 {
				t.Errorf("%s has no documented 200 body", key)
			}
			seen++
		}
	}
	if seen != len(docs) {
		t.Errorf("spec has %d operations, docs %d (a doc points to no route)", seen, len(docs))
	}
	for _, p := range []string{"/docs", "/redoc"} {
		if rec := do(h, http.MethodGet, p); rec.Code != 200 || !strings.Contains(rec.Body.String(), "/openapi.json") {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
}

func TestFavicon(t *testing.T) {
	h := newHandler()
	for _, p := range []string{"/favicon.ico", "/favicon.png"} {
		rec := do(h, http.MethodGet, p)
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(rec.Body.String(), "\x89PNG") {
			t.Errorf("%s: %d %s", p, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
	for _, p := range []string{"/docs", "/redoc"} {
		if body := do(h, http.MethodGet, p).Body.String(); !strings.Contains(body, `rel="icon" type="image/png" href="/favicon.png"`) {
			t.Errorf("%s doesn't link the favicon", p)
		}
	}
}

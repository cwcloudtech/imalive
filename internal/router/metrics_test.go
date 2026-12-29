package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"imalive/internal/metrics"
	"imalive/internal/telemetry"
)

// What a client chooses (path, method, Host header) must neither break
// GET /prom nor add a series each.
func TestMetricsSurviveBots(t *testing.T) {
	m, err := metrics.Setup(context.Background(), telemetry.Config{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	h := New(m.Handler, "test")
	call := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Host = "bot-host.example"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	call("GET", "/%c0")
	call("GET", "/wp-config.php")
	call("BREW", "/v1/health")
	call("GET", "/v1/health")
	w := call("GET", "/prom")
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("GET /prom = %d: %s", w.Code, body)
	}
	for _, want := range []string{`handler="/v1/health"`, `handler="none"`, `method="OTHER"`} {
		if !strings.Contains(body, want) {
			t.Errorf("%s is missing", want)
		}
	}
	for _, no := range []string{"wp-config", "BREW", "bot-host"} {
		if strings.Contains(body, no) {
			t.Errorf("%q must not be a label", no)
		}
	}
}

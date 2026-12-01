package metrics

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The monitors and HTTP series must keep the names, labels and types of the
// former Python exporter (prometheus_client + prometheus-fastapi-instrumentator)
// since Grafana dashboards query them.
func TestPrometheusNamesMatchThePythonExporter(t *testing.T) {
	g := MonitorGauges("a--b.c")
	g.Result(1, "a--b.c", "fam")
	g.Duration(0.5, "a--b.c", "fam")

	req := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
	Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{}")) })).
		ServeHTTP(httptest.NewRecorder(), req)
	registry.MustRegister(httpRequests, httpRequestSize, httpResponseSize, httpDurationHighr, httpDuration)

	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, f := range families {
		var labels []string
		for _, l := range f.GetMetric()[0].GetLabel() {
			labels = append(labels, l.GetName())
		}
		got[f.GetName()+" "+f.GetType().String()] = labels
	}
	want := map[string][]string{
		"monitor_a__b_c_result GAUGE":                                   {"family", "kind", "name"},
		"monitor_a__b_c_duration GAUGE":                                 {"family", "kind", "name"},
		"imalive_imalive_http_requests_total COUNTER":                   {"handler", "method", "status"},
		"imalive_imalive_http_request_size_bytes SUMMARY":               {"handler"},
		"imalive_imalive_http_response_size_bytes SUMMARY":              {"handler"},
		"imalive_imalive_http_request_duration_highr_seconds HISTOGRAM": nil,
		"imalive_imalive_http_request_duration_seconds HISTOGRAM":       {"handler", "method"},
	}
	for name, labels := range want {
		l, ok := got[name]
		if !ok {
			t.Errorf("missing %s (got %v)", name, got)
			continue
		}
		if len(l) != len(labels) {
			t.Errorf("%s labels = %v, want %v", name, l, labels)
			continue
		}
		for i := range l {
			if l[i] != labels[i] {
				t.Errorf("%s labels = %v, want %v", name, l, labels)
			}
		}
	}
}

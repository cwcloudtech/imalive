// Package handlers holds the HTTP handlers, with the same routes and
// payloads as the former FastAPI version.
package handlers

import (
	"context"
	"net/http"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"

	"imalive/internal/manifest"
	"imalive/internal/metrics"
	"imalive/internal/pyjson"
	"imalive/internal/sysmetrics"
	"imalive/internal/utils"
)

// Health is the /health payload.
type Health struct {
	Status string `json:"status"`
	Time   string `json:"time"`
	Alive  bool   `json:"alive"`
	Name   string `json:"name"`
}

// Detail is FastAPI's error payload ({"detail": "Not Found"}).
type Detail struct {
	Detail string `json:"detail"`
}

// ManifestDoc documents the manifest.json written by ci/docker-deliver.sh;
// the endpoint answers the file as is (any other key is kept) plus "status".
type ManifestDoc struct {
	Version string `json:"version"`
	Sha     string `json:"sha"`
	Arch    string `json:"arch"`
	Status  string `json:"status"`
}

// ManifestError is the manifest failure payload.
type ManifestError struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

func NewHealth() Health {
	return Health{Status: "ok", Time: utils.PyIsoNow(), Alive: true, Name: utils.GetEnv("IMALIVE_NODE_NAME", "anode")}
}

// WriteJSON writes a compact JSON body (no HTML escaping, like FastAPI).
func WriteJSON(w http.ResponseWriter, status int, v any) {
	body, err := pyjson.Marshal(v)
	if err != nil {
		status = http.StatusInternalServerError
		body = []byte(`{"detail":"Internal server error"}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func span(r *http.Request, name string) (context.Context, trace.Span) {
	return otel.Tracer("imalive").Start(r.Context(), name)
}

// Root is GET / and GET /v1/.
func Root(w http.ResponseWriter, r *http.Request) {
	ctx, s := span(r, "imalive-root-route")
	defer s.End()
	metrics.Inc(ctx, metrics.RootCounter)
	WriteJSON(w, http.StatusOK, NewHealth())
}

// GetHealth is GET /health and GET /v1/health.
func GetHealth(w http.ResponseWriter, r *http.Request) {
	ctx, s := span(r, "imalive-health-get-route")
	defer s.End()
	metrics.Inc(ctx, metrics.HealthCounter)
	WriteJSON(w, http.StatusOK, NewHealth())
}

// PostHealth is POST /health and POST /v1/health.
func PostHealth(w http.ResponseWriter, r *http.Request) {
	ctx, s := span(r, "imalive-health-post-route")
	defer s.End()
	metrics.Inc(ctx, metrics.HealthCounter)
	WriteJSON(w, http.StatusOK, NewHealth())
}

// Manifest is GET /manifest and GET /v1/manifest.
func Manifest(w http.ResponseWriter, r *http.Request) {
	ctx, s := span(r, "imalive-manifest-route")
	defer s.End()
	m, ok := manifest.Read()
	metrics.Inc(ctx, metrics.ManifestCounter)
	if !ok {
		WriteJSON(w, http.StatusInternalServerError, m)
		return
	}
	WriteJSON(w, http.StatusOK, m)
}

// Metrics is GET /metrics and GET /v1/metrics.
func Metrics(w http.ResponseWriter, r *http.Request) {
	ctx, s := span(r, "imalive-metrics-route")
	defer s.End()
	metrics.Inc(ctx, metrics.MetricsCounter)
	WriteJSON(w, http.StatusOK, sysmetrics.Collect(ctx))
}

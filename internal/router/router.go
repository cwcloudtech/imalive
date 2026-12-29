// Package router wires the chi routes, identical to the FastAPI ones:
//
//	GET  /, /v1/                          health (Root)
//	GET  /health, /v1/health              health
//	POST /health, /v1/health              health
//	GET  /manifest, /v1/manifest          manifest.json
//	GET  /metrics, /v1/metrics            node metrics (JSON)
//	GET  /prom, /v1/prom                  Prometheus metrics
//	GET  /docs, /redoc, /openapi.json     documentation
//	GET  /favicon.ico, /favicon.png       documentation pages icon
package router

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/trace"

	"imalive/internal/cid"
	"imalive/internal/handlers"
	"imalive/internal/logger"
	"imalive/internal/metrics"
	"imalive/internal/openapi"
)

// New builds the HTTP handler. prom serves the Prometheus exposition.
func New(prom http.Handler, version string) http.Handler {
	r := chi.NewRouter()
	r.Use(cid.Middleware, metrics.Middleware, recoverer, spanName)

	r.Get("/", handlers.Root)
	r.Get("/v1/", handlers.Root)
	for _, prefix := range []string{"", "/v1"} {
		r.Get(prefix+"/health", handlers.GetHealth)
		r.Post(prefix+"/health", handlers.PostHealth)
		r.Get(prefix+"/manifest", handlers.Manifest)
		r.Get(prefix+"/metrics", handlers.Metrics)
		r.Get(prefix+"/prom", prom.ServeHTTP)
	}

	r.NotFound(notFound(r))
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
		handlers.WriteJSON(w, http.StatusMethodNotAllowed, handlers.Detail{Detail: "Method Not Allowed"})
	})

	spec := openapi.Generate(r, openapi.Info{
		Title:       "Imalive API Documentation",
		Version:     version,
		Description: "Official Imalive API Swagger documentation",
	}, handlers.EndpointDocs(), handlers.DocsRoutes, []openapi.Param{handlers.CIDParam}, handlers.CIDHeader)

	r.Get("/openapi.json", handlers.NewOpenAPIHandler(spec))
	r.Get("/docs", handlers.SwaggerUI)
	r.Get("/redoc", handlers.ReDoc)
	r.Get("/favicon.ico", handlers.Favicon)
	r.Get("/favicon.png", handlers.Favicon)

	// The server name is fixed: by default it is the Host header, a series of the
	// metrics for each value a client sends.
	return otelhttp.NewHandler(r, "imalive", otelhttp.WithServerName("imalive"))
}

// notFound answers {"detail": "Not Found"}, except when the same path with
// or without its trailing slash exists: then it redirects (307) like
// Starlette's redirect_slashes (e.g. /v1 -> /v1/, /health/ -> /health).
func notFound(r chi.Router) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		alt := req.URL.Path
		if strings.HasSuffix(alt, "/") {
			alt = strings.TrimRight(alt, "/")
		} else {
			alt += "/"
		}
		if alt != "" && alt != req.URL.Path && r.Match(chi.NewRouteContext(), req.Method, alt) {
			u := *req.URL
			u.Path = alt
			http.Redirect(w, req, u.RequestURI(), http.StatusTemporaryRedirect)
			return
		}
		handlers.WriteJSON(w, http.StatusNotFound, handlers.Detail{Detail: "Not Found"})
	}
}

// recoverer turns a panic into FastAPI's 500 {"detail": "Internal server
// error"} (the cause is logged, never returned).
func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				logger.Msg(req.Context(), "ERROR", map[string]any{"message": "Internal server error", "error": rec, "path": req.URL.Path})
				handlers.WriteJSON(w, http.StatusInternalServerError, handlers.Detail{Detail: "Internal server error"})
			}
		}()
		next.ServeHTTP(w, req)
	})
}

// spanName renames the otelhttp server span "METHOD /route" once chi
// resolved the route, like the FastAPI instrumentation.
func spanName(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		next.ServeHTTP(w, req)
		if h := metrics.HandlerLabel(req); h != "none" {
			trace.SpanFromContext(req.Context()).SetName(req.Method + " " + h)
		}
	})
}

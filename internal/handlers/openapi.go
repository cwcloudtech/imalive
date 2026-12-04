package handlers

import (
	"net/http"
	"reflect"

	"imalive/internal/cid"
	"imalive/internal/openapi"
	"imalive/internal/sysmetrics"
)

// DocsRoutes are the documentation routes, left out of the spec (like FastAPI).
var DocsRoutes = map[string]bool{"/docs": true, "/redoc": true, "/openapi.json": true, "/favicon.ico": true, "/favicon.png": true}

// CIDParam / CIDHeader document the correlation id handled by the cid middleware.
var (
	CIDParam  = openapi.Param{Name: cid.Header, Description: "Optional correlation id (UUIDv4), generated when absent or invalid"}
	CIDHeader = map[string]openapi.Header{cid.Header: {Description: "Correlation id of the request", Schema: &openapi.Schema{Type: "string", Format: "uuid"}}}
)

// PromText documents the Prometheus text exposition.
type PromText string

// EndpointDocs maps "METHOD /route" to what the router walk can't derive.
// Every route is listed here (a test checks it), each with its tag and body.
func EndpointDocs() map[string]openapi.EndpointDoc {
	health := openapi.EndpointDoc{Tag: "Health", Answer: reflect.TypeFor[Health](), AnswerDescription: "The node is alive"}
	root := health
	root.Tag = "Root"
	manifest := openapi.EndpointDoc{
		Tag:                "Manifest",
		Answer:             reflect.TypeFor[ManifestDoc](),
		AnswerDescription:  "The manifest.json content (version, sha, arch...) with \"status\": \"success\"",
		Failure:            reflect.TypeFor[ManifestError](),
		FailureDescription: "The manifest file can't be read",
		FailureStatus:      "500",
	}
	nodeMetrics := openapi.EndpointDoc{
		Tag:               "Metrics",
		Answer:            reflect.TypeFor[sysmetrics.AllMetrics](),
		AnswerDescription: "Node metrics: disk (GB), memory, swap and cpu (takes ~1s for the cpu sampling)",
	}
	prom := openapi.EndpointDoc{
		Tag:               "Metrics",
		Answer:            reflect.TypeFor[PromText](),
		AnswerDescription: "Prometheus metrics (text exposition format)",
		AnswerContentType: "text/plain",
	}

	docs := map[string]openapi.EndpointDoc{
		"GET /":    root,
		"GET /v1/": root,
	}
	for _, prefix := range []string{"", "/v1"} {
		docs["GET "+prefix+"/health"] = health
		docs["POST "+prefix+"/health"] = health
		docs["GET "+prefix+"/manifest"] = manifest
		docs["GET "+prefix+"/metrics"] = nodeMetrics
		docs["GET "+prefix+"/prom"] = prom
	}
	return docs
}

// NewOpenAPIHandler serves the spec, generated once at startup.
func NewOpenAPIHandler(spec openapi.Spec) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { WriteJSON(w, http.StatusOK, spec) }
}

const swaggerUIPage = `<!doctype html>
<html>
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>Imalive API Documentation - Swagger UI</title>
  <link rel="icon" type="image/png" href="/favicon.png" />
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5.17.14/swagger-ui.css" />
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://unpkg.com/swagger-ui-dist@5.17.14/swagger-ui-bundle.js"></script>
  <script>
    window.onload = () => {
      window.ui = SwaggerUIBundle({
        url: "/openapi.json",
        dom_id: "#swagger-ui",
      });
    };
  </script>
</body>
</html>
`

const redocPage = `<!doctype html>
<html>
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>Imalive API Documentation - ReDoc</title>
  <link rel="icon" type="image/png" href="/favicon.png" />
</head>
<body>
  <redoc spec-url="/openapi.json"></redoc>
  <script src="https://cdn.jsdelivr.net/npm/redoc@2.1.5/bundles/redoc.standalone.js"></script>
</body>
</html>
`

func html(page string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	}
}

// SwaggerUI serves /docs, ReDoc serves /redoc (FastAPI's defaults).
var (
	SwaggerUI = html(swaggerUIPage)
	ReDoc     = html(redocPage)
)

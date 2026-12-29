// Package metrics wires up OpenTelemetry metrics with two readers sharing
// the same instruments (same approach as cwclock-api): a Prometheus exporter
// served on /prom and /v1/prom, and (when OTEL_COLLECTOR_ENDPOINT is set) a
// periodic OTLP exporter pushing every 5 seconds.
//
// Instruments are created from the global meter, which delegates to the real
// provider once Setup installs it, so they can be package variables.
package metrics

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	otelprometheus "go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"imalive/internal/telemetry"
	"imalive/internal/utils"
)

const meterName = "imalive"

func meter() metric.Meter { return otel.Meter(meterName) }

func gauge(name, description string) metric.Float64Gauge {
	g, _ := meter().Float64Gauge(name, metric.WithDescription(description))
	return g
}

func counter(name, description string) metric.Int64Counter {
	c, _ := meter().Int64Counter(name, metric.WithDescription(description))
	return c
}

var (
	CPUAll       = gauge("cpu_all", "cpu usage in percent")
	RAMTotal     = gauge("ram_total", "total of ram")
	RAMAvailable = gauge("ram_available", "available ram")
	RAMUsed      = gauge("ram_used", "used ram")
	RAMPercent   = gauge("ram_percent", "percent ram")
	DiskFree     = gauge("disk_free", "free storage's space")
	DiskUsed     = gauge("disk_used", "used storage's space")
	DiskPercent  = gauge("disk_percent", "percent storage's space")
	DiskTotal    = gauge("disk_total", "total storage's space")
	SwapFree     = gauge("swap_free", "free swap")
	SwapUsed     = gauge("swap_used", "used swap")
	SwapTotal    = gauge("swap_total", "total swap")
	SwapPercent  = gauge("swap_percent", "percent swap")

	RootCounter     = counter("root_api_counter", "Root API counter")
	HealthCounter   = counter("health_api_counter", "Health API counter")
	ManifestCounter = counter("manifest_api_counter", "Manifest API counter")
	MetricsCounter  = counter("metrics_api_counter", "Metrics API counter")

	// The HTTP metrics of prometheus-fastapi-instrumentator (namespace and
	// subsystem "imalive"), kept identical (names, labels, buckets, summaries)
	// so the existing Grafana dashboards keep working. Like in the Python
	// version they're Prometheus-only (not pushed through OTLP).
	httpRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "imalive", Subsystem: "imalive", Name: "http_requests_total",
		Help: "Total number of requests by method, status and handler.",
	}, []string{"method", "status", "handler"})
	httpRequestSize = prometheus.NewSummaryVec(prometheus.SummaryOpts{
		Namespace: "imalive", Subsystem: "imalive", Name: "http_request_size_bytes",
		Help: "Content length of incoming requests by handler. Only value of header is respected. Otherwise ignored. No percentile calculated. ",
	}, []string{"handler"})
	httpResponseSize = prometheus.NewSummaryVec(prometheus.SummaryOpts{
		Namespace: "imalive", Subsystem: "imalive", Name: "http_response_size_bytes",
		Help: "Content length of outgoing responses by handler. Only value of header is respected. Otherwise ignored. No percentile calculated. ",
	}, []string{"handler"})
	httpDurationHighr = prometheus.NewHistogram(prometheus.HistogramOpts{
		Namespace: "imalive", Subsystem: "imalive", Name: "http_request_duration_highr_seconds",
		Help:    "Latency with many buckets but no API specific labels. Made for more accurate percentile calculations. ",
		Buckets: []float64{0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 1.5, 2, 2.5, 3, 3.5, 4, 4.5, 5, 7.5, 10, 30, 60},
	})
	httpDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "imalive", Subsystem: "imalive", Name: "http_request_duration_seconds",
		Help:    "Latency with only few buckets by handler. Made to be only used if aggregation by handler is important. ",
		Buckets: []float64{0.1, 0.5, 1},
	}, []string{"handler", "method"})
)

// Set records a gauge value without attributes.
func Set(g metric.Float64Gauge, v float64) { g.Record(context.Background(), v) }

// Inc increments an API counter.
func Inc(ctx context.Context, c metric.Int64Counter) { c.Add(ctx, 1) }

// registry is the Prometheus registry served on /prom and /v1/prom.
var registry = prometheus.NewRegistry()

// monitorMeter only exports through OTLP (see Setup): the Prometheus side of
// the monitors gauges is registered directly on the registry.
var monitorMeter metric.Meter = noop.NewMeterProvider().Meter(meterName)

// MonitorGauge holds the monitor_<name>_result / _duration gauges (labels
// name, family and kind). They're registered on the Prometheus registry
// directly, not through the OTEL exporter, which would collapse repeated
// underscores ("a--b" -> monitor_a__b_result must keep its name, as with the
// Python prometheus_client) and break the existing Grafana dashboards. The
// same values are pushed through OTLP when it's configured.
type MonitorGauge struct {
	promResult, promDuration *prometheus.GaugeVec
	otelResult, otelDuration metric.Float64Gauge
}

var (
	monitorsMu sync.Mutex
	monitors   = map[string]*MonitorGauge{}
)

// MonitorGauges returns (creating once) the gauges of a monitor.
func MonitorGauges(name string) *MonitorGauge {
	monitorsMu.Lock()
	defer monitorsMu.Unlock()
	n := utils.SanitizeMetricName(name)
	if g, ok := monitors[n]; ok {
		return g
	}
	labels := []string{"name", "family", "kind"}
	g := &MonitorGauge{
		promResult: registerGaugeVec(prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "monitor_" + n + "_result", Help: "monitor " + name + " result",
		}, labels)),
		promDuration: registerGaugeVec(prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "monitor_" + n + "_duration", Help: "monitor " + name + " duration",
		}, labels)),
	}
	g.otelResult, _ = monitorMeter.Float64Gauge("monitor_"+n+"_result", metric.WithDescription("monitor "+name+" result"))
	g.otelDuration, _ = monitorMeter.Float64Gauge("monitor_"+n+"_duration", metric.WithDescription("monitor "+name+" duration"))
	monitors[n] = g
	return g
}

func registerGaugeVec(g *prometheus.GaugeVec) *prometheus.GaugeVec {
	if err := registry.Register(g); err != nil {
		var are prometheus.AlreadyRegisteredError
		if errors.As(err, &are) {
			if existing, ok := are.ExistingCollector.(*prometheus.GaugeVec); ok {
				return existing
			}
		}
	}
	return g
}

// Result sets the monitor result (1 healthy, 0 otherwise).
func (g *MonitorGauge) Result(v float64, name, family string) {
	g.record(g.promResult, g.otelResult, v, name, family, "result")
}

// Duration sets the monitor duration in seconds.
func (g *MonitorGauge) Duration(v float64, name, family string) {
	g.record(g.promDuration, g.otelDuration, v, name, family, "duration")
}

func (g *MonitorGauge) record(p *prometheus.GaugeVec, o metric.Float64Gauge, v float64, name, family, kind string) {
	p.WithLabelValues(name, family, kind).Set(v)
	o.Record(context.Background(), v, metric.WithAttributes(
		attribute.String("name", name),
		attribute.String("family", family),
		attribute.String("kind", kind),
	))
}

// Metrics bundles the Prometheus handler and the shutdown hook.
type Metrics struct {
	Handler  http.Handler
	Shutdown func(context.Context) error
}

// Setup builds the meter provider: a Prometheus reader on the dedicated
// registry (plus the Go / process collectors and the HTTP metrics) and, when
// configured, a periodic OTLP reader. A second, OTLP-only, provider carries
// the monitors gauges.
func Setup(ctx context.Context, cfg telemetry.Config) (*Metrics, error) {
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		httpRequests, httpRequestSize, httpResponseSize, httpDurationHighr, httpDuration,
	)

	promExporter, err := otelprometheus.New(
		otelprometheus.WithRegisterer(registry),
		// Same series as the former Python exporter: no otel_scope_* labels
		// nor target_info.
		otelprometheus.WithoutScopeInfo(),
		otelprometheus.WithoutTargetInfo(),
	)
	if err != nil {
		return nil, fmt.Errorf("metrics: building prometheus exporter: %w", err)
	}

	shutdowns := []func(context.Context) error{}
	opts := []sdkmetric.Option{sdkmetric.WithResource(cfg.Resource()), sdkmetric.WithReader(promExporter)}
	if cfg.Enabled() {
		exp, err := buildExporter(ctx, cfg)
		if err != nil {
			return nil, fmt.Errorf("metrics: building OTLP exporter: %w", err)
		}
		opts = append(opts, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp, sdkmetric.WithInterval(5*time.Second))))

		monitorsExp, err := buildExporter(ctx, cfg)
		if err != nil {
			return nil, fmt.Errorf("metrics: building OTLP exporter: %w", err)
		}
		monitorsMP := sdkmetric.NewMeterProvider(
			sdkmetric.WithResource(cfg.Resource()),
			sdkmetric.WithReader(sdkmetric.NewPeriodicReader(monitorsExp, sdkmetric.WithInterval(5*time.Second))),
		)
		monitorMeter = monitorsMP.Meter(meterName)
		shutdowns = append(shutdowns, monitorsMP.Shutdown)
	}

	mp := sdkmetric.NewMeterProvider(opts...)
	otel.SetMeterProvider(mp)
	shutdowns = append(shutdowns, mp.Shutdown)

	return &Metrics{
		// A series that can't be served is logged and left out, the others are served.
		Handler: promhttp.HandlerFor(registry, promhttp.HandlerOpts{Registry: registry, ErrorHandling: promhttp.ContinueOnError,
			ErrorLog: slog.NewLogLogger(slog.Default().Handler(), slog.LevelError)}),
		Shutdown: func(ctx context.Context) error {
			var errs []error
			for _, fn := range shutdowns {
				if err := fn(ctx); err != nil {
					errs = append(errs, err)
				}
			}
			return errors.Join(errs...)
		},
	}, nil
}

func buildExporter(ctx context.Context, cfg telemetry.Config) (sdkmetric.Exporter, error) {
	if cfg.Proto == telemetry.ProtoHTTP {
		opts := []otlpmetrichttp.Option{otlpmetrichttp.WithHeaders(cfg.Headers)}
		if cfg.IsURL() {
			opts = append(opts, otlpmetrichttp.WithEndpointURL(cfg.Endpoint))
		} else {
			opts = append(opts, otlpmetrichttp.WithEndpoint(cfg.Endpoint))
		}
		if cfg.Insecure {
			opts = append(opts, otlpmetrichttp.WithInsecure())
		}
		return otlpmetrichttp.New(ctx, opts...)
	}

	opts := []otlpmetricgrpc.Option{otlpmetricgrpc.WithHeaders(cfg.Headers)}
	if cfg.IsURL() {
		opts = append(opts, otlpmetricgrpc.WithEndpointURL(cfg.Endpoint))
	} else {
		opts = append(opts, otlpmetricgrpc.WithEndpoint(cfg.Endpoint))
	}
	if cfg.Insecure {
		opts = append(opts, otlpmetricgrpc.WithInsecure())
	} else {
		opts = append(opts, otlpmetricgrpc.WithTLSCredentials(cfg.TLSCredentials()))
	}
	return otlpmetricgrpc.New(ctx, opts...)
}

type recorder struct {
	http.ResponseWriter
	status int
	size   int
}

func (r *recorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.size += n
	return n, err
}

// HandlerLabel is the route template of the request, as the FastAPI
// instrumentator labelled it ("/v1/health", "/v1/" for the root, "none" for
// an unmatched path). chi trims the trailing slash of its patterns, so it's
// restored for the routes declared with one ("/v1/").
func HandlerLabel(r *http.Request) string {
	rctx := chi.RouteContext(r.Context())
	if rctx == nil || rctx.RoutePattern() == "" {
		return "none"
	}
	pattern := rctx.RoutePattern()
	if strings.HasSuffix(r.URL.Path, "/") && !strings.HasSuffix(pattern, "/") {
		pattern += "/"
	}
	return pattern
}

// metricMethod keeps the metrics' methods to the known ones (a client can send
// any word as a method, and each would be a series).
func metricMethod(m string) string {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions, http.MethodConnect, http.MethodTrace:
		return m
	}
	return "OTHER"
}

// Middleware records the HTTP metrics like prometheus-fastapi-instrumentator
// did (grouped status "2xx", request size from the Content-Length header).
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &recorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		elapsed := time.Since(start).Seconds()

		handler := HandlerLabel(r)
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		httpRequests.WithLabelValues(metricMethod(r.Method), strconv.Itoa(status/100)+"xx", handler).Inc()
		size := 0.0
		if r.ContentLength > 0 {
			size = float64(r.ContentLength)
		}
		httpRequestSize.WithLabelValues(handler).Observe(size)
		httpResponseSize.WithLabelValues(handler).Observe(float64(rec.size))
		httpDurationHighr.Observe(elapsed)
		httpDuration.WithLabelValues(handler, metricMethod(r.Method)).Observe(elapsed)
	})
}

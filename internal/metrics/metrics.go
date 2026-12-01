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
	"fmt"
	"net/http"
	"strconv"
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

	httpRequests, _ = meter().Int64Counter("imalive_imalive_http_requests",
		metric.WithDescription("Total number of requests by method, status and handler."))
	httpDuration, _ = meter().Float64Histogram("imalive_imalive_http_request_duration",
		metric.WithDescription("Latency of the requests by handler and method."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 10, 30, 60))
)

// Set records a gauge value without attributes.
func Set(g metric.Float64Gauge, v float64) { g.Record(context.Background(), v) }

// Inc increments an API counter.
func Inc(ctx context.Context, c metric.Int64Counter) { c.Add(ctx, 1) }

// MonitorGauge is a monitor_<name>_result / _duration gauge, labelled with
// name, family and kind like the Python version.
type MonitorGauge struct {
	Result   metric.Float64Gauge
	Duration metric.Float64Gauge
}

var (
	monitorsMu sync.Mutex
	monitors   = map[string]MonitorGauge{}
)

// MonitorGauges returns (creating once) the gauges of a monitor.
func MonitorGauges(name string) MonitorGauge {
	monitorsMu.Lock()
	defer monitorsMu.Unlock()
	n := utils.SanitizeMetricName(name)
	if g, ok := monitors[n]; ok {
		return g
	}
	g := MonitorGauge{
		Result:   gauge("monitor_"+n+"_result", "monitor "+name+" result"),
		Duration: gauge("monitor_"+n+"_duration", "monitor "+name+" duration"),
	}
	monitors[n] = g
	return g
}

// Record sets a monitor gauge for the given labels.
func Record(g metric.Float64Gauge, v float64, name, family, kind string) {
	g.Record(context.Background(), v, metric.WithAttributes(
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

// Setup builds the meter provider: a Prometheus reader on a dedicated
// registry (plus the Go / process collectors) and, when configured, a
// periodic OTLP reader.
func Setup(ctx context.Context, cfg telemetry.Config) (*Metrics, error) {
	registry := prometheus.NewRegistry()
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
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

	opts := []sdkmetric.Option{sdkmetric.WithResource(cfg.Resource()), sdkmetric.WithReader(promExporter)}
	if cfg.Enabled() {
		exp, err := buildExporter(ctx, cfg)
		if err != nil {
			return nil, fmt.Errorf("metrics: building OTLP exporter: %w", err)
		}
		opts = append(opts, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp, sdkmetric.WithInterval(5*time.Second))))
	}

	mp := sdkmetric.NewMeterProvider(opts...)
	otel.SetMeterProvider(mp)

	return &Metrics{
		Handler:  promhttp.HandlerFor(registry, promhttp.HandlerOpts{Registry: registry}),
		Shutdown: mp.Shutdown,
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
	return r.ResponseWriter.Write(b)
}

// Middleware records the HTTP metrics, labelled with the chi route pattern
// ("none" for an unmatched path) and the grouped status ("2xx"), like
// prometheus-fastapi-instrumentator did.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &recorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)

		handler := "none"
		if rctx := chi.RouteContext(r.Context()); rctx != nil && rctx.RoutePattern() != "" {
			handler = rctx.RoutePattern()
		}
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		attrs := metric.WithAttributes(
			attribute.String("handler", handler),
			attribute.String("method", r.Method),
			attribute.String("status", strconv.Itoa(status/100)+"xx"),
		)
		httpRequests.Add(context.Background(), 1, attrs)
		httpDuration.Record(context.Background(), time.Since(start).Seconds(), attrs)
	})
}

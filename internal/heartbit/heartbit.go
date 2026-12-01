// Package heartbit periodically (WAIT_TIME seconds) collects the node
// metrics, updates the gauges, logs the usage above the thresholds and
// publishes the heartbit payload (stdout + webhook).
package heartbit

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel"

	"imalive/internal/logger"
	"imalive/internal/metrics"
	"imalive/internal/notify"
	"imalive/internal/sysmetrics"
	"imalive/internal/utils"
)

// WaitTime is the delay between two heartbits / monitors runs.
func WaitTime() time.Duration { return time.Duration(utils.GetEnvInt("WAIT_TIME", 10)) * time.Second }

// Start launches the heartbit loop in background.
func Start(ctx context.Context) {
	warning := utils.GetEnvInt("WARNING_THRESHOLD", 80)
	errorTh := utils.GetEnvInt("ERROR_THRESHOLD", 90)
	go func() {
		for {
			beat(ctx, warning, errorTh)
			select {
			case <-ctx.Done():
				return
			case <-time.After(WaitTime()):
			}
		}
	}()
}

func beat(parent context.Context, warning, errorTh int) {
	ctx, span := otel.Tracer("imalive").Start(parent, "imalive-heartbit")
	defer span.End()

	p := sysmetrics.Collect(ctx)

	metrics.Set(metrics.CPUAll, float64(p.CPU.Percent.All))
	CheckAndLogUsage(ctx, "CPU", p.CPU.Percent.All, warning, errorTh)

	metrics.Set(metrics.RAMTotal, float64(p.VirtualMemory.Numeric.Total))
	metrics.Set(metrics.RAMAvailable, float64(p.VirtualMemory.Numeric.Available))
	metrics.Set(metrics.RAMUsed, float64(p.VirtualMemory.Numeric.Used))
	metrics.Set(metrics.RAMPercent, float64(p.VirtualMemory.Percent))
	CheckAndLogUsage(ctx, "Memory", p.VirtualMemory.Percent, warning, errorTh)

	metrics.Set(metrics.SwapFree, float64(p.SwapMemory.Numeric.Free))
	metrics.Set(metrics.SwapUsed, float64(p.SwapMemory.Numeric.Used))
	metrics.Set(metrics.SwapTotal, float64(p.SwapMemory.Numeric.Total))
	metrics.Set(metrics.SwapPercent, float64(p.SwapMemory.Percent))
	CheckAndLogUsage(ctx, "Swap", p.SwapMemory.Percent, warning, errorTh)

	metrics.Set(metrics.DiskFree, float64(p.DiskUsage.Free))
	metrics.Set(metrics.DiskUsed, float64(p.DiskUsage.Used))
	metrics.Set(metrics.DiskTotal, float64(p.DiskUsage.Total))
	metrics.Set(metrics.DiskPercent, float64(p.DiskUsage.Percent))
	CheckAndLogUsage(ctx, "Disk", p.DiskUsage.Percent, warning, errorTh)

	notify.Notify(ctx, "INFO", p)
}

// CheckAndLogUsage logs an ERROR above the error threshold, else a WARN
// above the warning one.
func CheckAndLogUsage(ctx context.Context, metricType string, value sysmetrics.PyFloat, warning, errorTh int) {
	if !logUsageIfNeeded(ctx, "ERROR", value, errorTh, metricType) {
		logUsageIfNeeded(ctx, "WARN", value, warning, metricType)
	}
}

func logUsageIfNeeded(ctx context.Context, level string, value sysmetrics.PyFloat, threshold int, metricType string) bool {
	if float64(value) > float64(threshold) {
		logger.Msg(ctx, level, fmt.Sprintf("[metrics] %s usage is above %d%%: %s%%", metricType, threshold, value))
		return true
	}
	return false
}

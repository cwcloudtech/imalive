// Imalive: a dummy healthcheck API and metrics exporter for your nodes.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"imalive/internal/heartbit"
	"imalive/internal/logger"
	"imalive/internal/manifest"
	"imalive/internal/metrics"
	"imalive/internal/monitor"
	"imalive/internal/router"
	"imalive/internal/telemetry"
	"imalive/internal/utils"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := telemetry.ConfigFromEnv()
	shutdownTelemetry, err := telemetry.Setup(ctx, cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	m, err := metrics.Setup(ctx, cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	heartbit.Start(ctx)
	monitor.Start(ctx)

	addr := net.JoinHostPort(utils.GetEnv("LISTEN_ADDR", "0.0.0.0"), utils.GetEnv("LISTEN_PORT", "8080"))
	srv := &http.Server{
		Addr:              addr,
		Handler:           router.New(m.Handler, manifest.Version()),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
		_ = m.Shutdown(sctx)
		_ = shutdownTelemetry(sctx)
	}()

	logger.Msg(ctx, "INFO", fmt.Sprintf("[main] imalive %s listening on %s", manifest.Version(), addr))
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Msg(ctx, "ERROR", fmt.Sprintf("[main] server error: %v", err))
		os.Exit(1)
	}
}

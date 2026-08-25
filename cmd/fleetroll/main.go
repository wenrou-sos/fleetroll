package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"fleetroll/internal/clock"
	"fleetroll/internal/config"
	"fleetroll/internal/httpapi"
	"fleetroll/internal/service"
	"fleetroll/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fleetroll:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	logger := newLogger(cfg.LogLevel)
	if err := cfg.EnsureDataDirectory(); err != nil {
		return err
	}

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelStartup()
	database, err := store.Open(startupCtx, cfg.DatabasePath)
	if err != nil {
		return fmt.Errorf("initialize database: %w", err)
	}
	defer func() {
		if closeErr := database.Close(); closeErr != nil {
			logger.Error("close database", "error", closeErr)
		}
	}()

	wallClock := clock.System{}
	deps := service.Dependencies{Repository: database, Transactor: database}
	devices := service.NewDeviceService(deps, wallClock)
	configurations := service.NewConfigurationService(deps, wallClock, cfg.MaxConfigBytes)
	rollouts := service.NewRolloutService(deps, wallClock)
	queries := service.NewQueryService(database, wallClock, cfg.OfflineAfter)
	reconciler := service.NewReconciler(deps, wallClock, logger, cfg.ReconcileInterval)

	handler := httpapi.NewRouter(httpapi.Services{
		Devices: devices, Configurations: configurations, Rollouts: rollouts, Queries: queries,
	}, httpapi.Options{
		Logger: logger, Repository: database, Clock: wallClock,
		RequestTimeout: cfg.RequestTimeout, MaxBodyBytes: cfg.MaxRequestBodyBytes,
	})
	server := &http.Server{
		Addr:              cfg.Address,
		Handler:           handler,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.RequestTimeout + 2*time.Second,
		WriteTimeout:      cfg.RequestTimeout + 2*time.Second,
		IdleTimeout:       60 * time.Second,
	}

	runCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go reconciler.Run(runCtx)
	serverErrors := make(chan error, 1)
	go func() {
		logger.Info("FleetRoll listening", "address", cfg.Address, "database", cfg.DatabasePath)
		serverErrors <- server.ListenAndServe()
	}()

	select {
	case <-runCtx.Done():
		logger.Info("shutdown requested", "reason", runCtx.Err())
	case serveErr := <-serverErrors:
		if !errors.Is(serveErr, http.ErrServerClosed) {
			return fmt.Errorf("serve HTTP: %w", serveErr)
		}
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancelShutdown()
	if err := server.Shutdown(shutdownCtx); err != nil {
		_ = server.Close()
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	logger.Info("FleetRoll stopped")
	return nil
}

func newLogger(level string) *slog.Logger {
	var slogLevel slog.Level
	switch level {
	case "debug":
		slogLevel = slog.LevelDebug
	case "warn":
		slogLevel = slog.LevelWarn
	case "error":
		slogLevel = slog.LevelError
	default:
		slogLevel = slog.LevelInfo
	}
	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slogLevel})
	return slog.New(handler).With("service", "fleetroll")
}

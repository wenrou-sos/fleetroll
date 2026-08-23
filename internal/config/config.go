package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Address             string
	DatabasePath        string
	LogLevel            string
	ShutdownTimeout     time.Duration
	ReadHeaderTimeout   time.Duration
	RequestTimeout      time.Duration
	ReconcileInterval   time.Duration
	OfflineAfter        time.Duration
	MaxConfigBytes      int
	MaxRequestBodyBytes int64
}

func Load() (Config, error) {
	cfg := Config{
		Address:             env("FLEETROLL_ADDRESS", "127.0.0.1:8080"),
		DatabasePath:        env("FLEETROLL_DATABASE", "./data/fleetroll.db"),
		LogLevel:            env("FLEETROLL_LOG_LEVEL", "info"),
		ShutdownTimeout:     10 * time.Second,
		ReadHeaderTimeout:   5 * time.Second,
		RequestTimeout:      15 * time.Second,
		ReconcileInterval:   5 * time.Second,
		OfflineAfter:        2 * time.Minute,
		MaxConfigBytes:      256 * 1024,
		MaxRequestBodyBytes: 512 * 1024,
	}

	var err error
	if cfg.ShutdownTimeout, err = durationEnv("FLEETROLL_SHUTDOWN_TIMEOUT", cfg.ShutdownTimeout); err != nil {
		return Config{}, err
	}
	if cfg.ReconcileInterval, err = durationEnv("FLEETROLL_RECONCILE_INTERVAL", cfg.ReconcileInterval); err != nil {
		return Config{}, err
	}
	if cfg.OfflineAfter, err = durationEnv("FLEETROLL_OFFLINE_AFTER", cfg.OfflineAfter); err != nil {
		return Config{}, err
	}
	if cfg.MaxConfigBytes, err = intEnv("FLEETROLL_MAX_CONFIG_BYTES", cfg.MaxConfigBytes); err != nil {
		return Config{}, err
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) Validate() error {
	if _, port, err := net.SplitHostPort(c.Address); err != nil || port == "" {
		return fmt.Errorf("FLEETROLL_ADDRESS must be a host:port pair: %w", err)
	}
	if strings.TrimSpace(c.DatabasePath) == "" {
		return errors.New("FLEETROLL_DATABASE cannot be empty")
	}
	if filepath.Ext(c.DatabasePath) == "" {
		return errors.New("FLEETROLL_DATABASE must name a database file")
	}
	if c.ReconcileInterval < 250*time.Millisecond {
		return errors.New("FLEETROLL_RECONCILE_INTERVAL must be at least 250ms")
	}
	if c.OfflineAfter < c.ReconcileInterval {
		return errors.New("FLEETROLL_OFFLINE_AFTER must exceed the reconcile interval")
	}
	if c.MaxConfigBytes < 1024 || c.MaxConfigBytes > 4*1024*1024 {
		return errors.New("FLEETROLL_MAX_CONFIG_BYTES must be between 1024 and 4194304")
	}
	if c.LogLevel != "debug" && c.LogLevel != "info" && c.LogLevel != "warn" && c.LogLevel != "error" {
		return errors.New("FLEETROLL_LOG_LEVEL must be debug, info, warn, or error")
	}
	return nil
}

func (c Config) EnsureDataDirectory() error {
	dir := filepath.Dir(c.DatabasePath)
	if dir == "." || dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create database directory: %w", err)
	}
	return nil
}

func env(name, fallback string) string {
	if value, ok := os.LookupEnv(name); ok {
		return strings.TrimSpace(value)
	}
	return fallback
}

func durationEnv(name string, fallback time.Duration) (time.Duration, error) {
	value, ok := os.LookupEnv(name)
	if !ok || strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be a duration: %w", name, err)
	}
	return duration, nil
}

func intEnv(name string, fallback int) (int, error) {
	value, ok := os.LookupEnv(name)
	if !ok || strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", name, err)
	}
	return parsed, nil
}

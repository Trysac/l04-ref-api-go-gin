// Package config reads the R1 family settings (R1-comun §4) and builds the clocks (spec §3.8).
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Settings of one API process.
type Settings struct {
	Addr            string // AFORO_ADDR, default 127.0.0.1
	Port            string // AFORO_PORT, default 8080
	DBPath          string // AFORO_DB_URL as a SQLite file path (local-lite)
	RedisURL        string // AFORO_REDIS_URL; empty = embedded miniredis
	JWTKeyFile      string // AFORO_JWT_PRIVATE_KEY_FILE; empty = ephemeral key
	WebhookKey      string // AFORO_WEBHOOK_SECRET_KEY
	TestMode        bool   // AFORO_TEST_MODE = true | 1
	ClockFixed      *time.Time
	TrustedProxies  map[string]bool // AFORO_TRUSTED_PROXIES (exact IPs, comma-separated)
	OTLPEndpoint    string          // OTEL_EXPORTER_OTLP_ENDPOINT; empty = no exporter
	ShutdownTimeout time.Duration
}

// FromEnv reads the environment. Outside test mode it refuses to start without the key material
// that must survive restarts (ADR 0005).
func FromEnv() (Settings, error) {
	s := Settings{
		Addr:            env("AFORO_ADDR", "127.0.0.1"),
		Port:            env("AFORO_PORT", "8080"),
		RedisURL:        os.Getenv("AFORO_REDIS_URL"),
		JWTKeyFile:      os.Getenv("AFORO_JWT_PRIVATE_KEY_FILE"),
		WebhookKey:      envOrFile("AFORO_WEBHOOK_SECRET_KEY"),
		OTLPEndpoint:    os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"),
		TrustedProxies:  map[string]bool{},
		ShutdownTimeout: 15 * time.Second,
	}
	switch strings.ToLower(os.Getenv("AFORO_TEST_MODE")) {
	case "true", "1":
		s.TestMode = true
	}
	for _, p := range strings.Split(os.Getenv("AFORO_TRUSTED_PROXIES"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			s.TrustedProxies[p] = true
		}
	}
	db := os.Getenv("AFORO_DB_URL")
	if strings.HasPrefix(db, "postgres://") || strings.HasPrefix(db, "postgresql://") {
		return s, errors.New("AFORO_DB_URL: the PostgreSQL adapter is docker-phase task D1; local-lite uses a SQLite file path")
	}
	db = strings.TrimPrefix(strings.TrimPrefix(db, "sqlite://"), "file:")
	if db == "" {
		db = filepath.Join(os.TempDir(), fmt.Sprintf("aforo-l04-%s.db", s.Port))
	}
	s.DBPath = db
	if raw := os.Getenv("AFORO_CLOCK_FIXED"); raw != "" {
		if !s.TestMode {
			slog.Warn("AFORO_CLOCK_FIXED is ignored without AFORO_TEST_MODE (spec §3.8)")
		} else {
			t, err := time.Parse(time.RFC3339Nano, raw)
			if err != nil {
				return s, fmt.Errorf("AFORO_CLOCK_FIXED: %w", err)
			}
			t = t.UTC()
			s.ClockFixed = &t
		}
	}
	if !s.TestMode && s.WebhookKey == "" {
		return s, errors.New("AFORO_WEBHOOK_SECRET_KEY is required outside test mode (webhook secrets must stay readable after a restart)")
	}
	if !s.TestMode && s.JWTKeyFile == "" {
		slog.Warn("AFORO_JWT_PRIVATE_KEY_FILE not set: an ephemeral signing key is used, tokens die with the process and replicas cannot share them")
	}
	return s, nil
}

// envOrFile reads NAME, or the file named by NAME_FILE (container secrets).
func envOrFile(name string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	if path := os.Getenv(name + "_FILE"); path != "" {
		if raw, err := os.ReadFile(path); err == nil { //nolint:gosec // operator-provided secret path
			return strings.TrimSpace(string(raw))
		}
	}
	return ""
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// Clock is the business clock (spec §3.8).
type Clock interface{ Now() time.Time }

// SystemClock is the real time.
type SystemClock struct{}

// Now returns the current UTC time.
func (SystemClock) Now() time.Time { return time.Now().UTC() }

// FixedClock is AFORO_CLOCK_FIXED in test mode.
type FixedClock struct{ T time.Time }

// Now returns the fixed instant.
func (f FixedClock) Now() time.Time { return f.T }

// Clock returns the business clock for these settings.
func (s Settings) Clock() Clock {
	if s.ClockFixed != nil {
		return FixedClock{T: *s.ClockFixed}
	}
	return SystemClock{}
}

// Package config reads the R1 family settings (R1-comun §4) and builds the clocks (spec §3.8).
package config

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net"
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
	DBURL           string // AFORO_DB_URL when it is postgres:// (ADR 0007); DBPath is then empty
	DBPassword      string // AFORO_DB_PASSWORD (or _FILE), kept out of the URL
	RedisURL        string // AFORO_REDIS_URL; empty = embedded miniredis
	RedisPassword   string // AFORO_REDIS_PASSWORD (or _FILE)
	JWTKeyFile      string // AFORO_JWT_PRIVATE_KEY_FILE; empty = ephemeral key
	WebhookKey      string // AFORO_WEBHOOK_SECRET_KEY
	TestMode        bool   // AFORO_TEST_MODE = true | 1
	PprofAddr       string // AFORO_PPROF_ADDR (loopback only)
	ClockFixed      *time.Time
	TrustedProxies  map[string]bool // AFORO_TRUSTED_PROXIES (exact IPs, comma-separated)
	OTLPEndpoint    string          // OTEL_EXPORTER_OTLP_(TRACES_)ENDPOINT; empty = no exporter (ADR 0009)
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
		OTLPEndpoint:    otlpEndpoint(),
		TrustedProxies:  map[string]bool{},
		ShutdownTimeout: 15 * time.Second,
	}
	// A *_FILE that cannot be read is a startup error: falling back to "" silently would start
	// without the Redis password or the database password and fail later, far from the cause.
	var err error
	if s.RedisPassword, err = envOrFile("AFORO_REDIS_PASSWORD"); err != nil {
		return s, err
	}
	if s.WebhookKey, err = envOrFile("AFORO_WEBHOOK_SECRET_KEY"); err != nil {
		return s, err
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
		s.DBURL = db // PostgreSQL: several replicas can share it (ADR 0007)
		if s.DBPassword, err = envOrFile("AFORO_DB_PASSWORD"); err != nil {
			return s, err
		}
		db = ""
	} else {
		db = strings.TrimPrefix(strings.TrimPrefix(db, "sqlite://"), "file:")
		if db == "" {
			db = filepath.Join(os.TempDir(), fmt.Sprintf("aforo-l04-%s.db", s.Port))
		}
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
	s.PprofAddr = os.Getenv("AFORO_PPROF_ADDR")
	if s.PprofAddr != "" && !loopback(s.PprofAddr) {
		return s, errors.New("AFORO_PPROF_ADDR must be a loopback address (pprof is internal only)")
	}
	if s.TestMode {
		// Test mode mints owner tokens without a password: never off loopback (spec §3.9).
		if !loopback(net.JoinHostPort(s.Addr, s.Port)) {
			// Containers (docker phase): the port is published on the host's loopback only, so an
			// isolated compose network may opt in explicitly.
			switch strings.ToLower(os.Getenv("AFORO_TEST_BIND_ANY")) {
			case "true", "1":
				slog.Warn("AFORO_TEST_MODE off loopback (AFORO_TEST_BIND_ANY): isolated networks only")
			default:
				return s, errors.New("AFORO_TEST_MODE requires a loopback AFORO_ADDR (127.0.0.1, ::1 or localhost), or AFORO_TEST_BIND_ANY=true on an isolated network")
			}
		}
		return s, nil
	}
	if len(s.WebhookKey) < 32 {
		return s, errors.New("AFORO_WEBHOOK_SECRET_KEY (or _FILE) of at least 32 characters is required outside test mode: webhook secrets and signed tokens must survive restarts")
	}
	if s.JWTKeyFile == "" {
		return s, errors.New("AFORO_JWT_PRIVATE_KEY_FILE is required outside test mode: an ephemeral key would invalidate tokens on restart and between replicas")
	}
	return s, nil
}

func loopback(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// SigningKey derives the HMAC key of cursors and calendar tokens from the persistent key
// material (domain-separated), so they survive restarts and work on every replica. Test mode
// without key material uses a random per-process key (nil).
func (s Settings) SigningKey() []byte {
	if s.WebhookKey == "" {
		return nil
	}
	sum := sha256.Sum256([]byte("aforo-signer-v1:" + s.WebhookKey))
	return sum[:]
}

// envOrFile reads NAME, or the file named by NAME_FILE (container secrets).
func envOrFile(name string) (string, error) {
	if v := os.Getenv(name); v != "" {
		return v, nil
	}
	path := os.Getenv(name + "_FILE")
	if path == "" {
		return "", nil
	}
	raw, err := os.ReadFile(path) //nolint:gosec // operator-provided secret path
	if err != nil {
		return "", fmt.Errorf("%s_FILE cannot be read (the path is not echoed)", name)
	}
	return strings.TrimSpace(string(raw)), nil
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

// otlpEndpoint is where traces go: the traces-specific variable first, then the generic one (the
// precedence of the OpenTelemetry SDK), and nowhere when OTEL_TRACES_EXPORTER is "none" or no
// endpoint is set.
func otlpEndpoint() string {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("OTEL_TRACES_EXPORTER")), "none") {
		return ""
	}
	if e := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")); e != "" {
		return e
	}
	return strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"))
}

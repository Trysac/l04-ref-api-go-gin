package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTestModeSettings(t *testing.T) {
	t.Setenv("AFORO_TEST_MODE", "1")
	t.Setenv("AFORO_CLOCK_FIXED", "2027-03-01T12:00:00Z")
	t.Setenv("AFORO_TRUSTED_PROXIES", " 10.0.0.1 ,10.0.0.2,")
	t.Setenv("AFORO_PORT", "20480")
	t.Setenv("AFORO_DB_URL", "sqlite://x.db")
	s, err := FromEnv()
	require.NoError(t, err)
	require.True(t, s.TestMode)
	require.Equal(t, time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC), s.Clock().Now())
	require.Equal(t, map[string]bool{"10.0.0.1": true, "10.0.0.2": true}, s.TrustedProxies)
	require.Equal(t, "x.db", s.DBPath)
	require.Equal(t, "20480", s.Port)
}

func TestFixedClockIgnoredOutsideTestMode(t *testing.T) {
	t.Setenv("AFORO_TEST_MODE", "false")
	t.Setenv("AFORO_CLOCK_FIXED", "2027-03-01T12:00:00Z")
	t.Setenv("AFORO_WEBHOOK_SECRET_KEY", strings.Repeat("k", 32))
	t.Setenv("AFORO_JWT_PRIVATE_KEY_FILE", "jwt.pem")
	s, err := FromEnv()
	require.NoError(t, err)
	require.Nil(t, s.ClockFixed)
	require.WithinDuration(t, time.Now(), s.Clock().Now(), time.Minute)
	require.Contains(t, s.DBPath, "aforo-l04-8080.db")
}

func TestRefusals(t *testing.T) {
	t.Setenv("AFORO_TEST_MODE", "")
	t.Setenv("AFORO_WEBHOOK_SECRET_KEY", "")
	_, err := FromEnv()
	require.ErrorContains(t, err, "AFORO_WEBHOOK_SECRET_KEY")
	t.Setenv("AFORO_TEST_MODE", "true")
	t.Setenv("AFORO_CLOCK_FIXED", "yesterday")
	_, err = FromEnv()
	require.ErrorContains(t, err, "AFORO_CLOCK_FIXED")
}

func TestSecretFileAndPostgresURL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k")
	require.NoError(t, os.WriteFile(path, []byte(strings.Repeat("f", 32)+"\n"), 0o600))
	t.Setenv("AFORO_TEST_MODE", "")
	t.Setenv("AFORO_WEBHOOK_SECRET_KEY", "")
	t.Setenv("AFORO_WEBHOOK_SECRET_KEY_FILE", path)
	t.Setenv("AFORO_JWT_PRIVATE_KEY_FILE", "jwt.pem")
	s, err := FromEnv()
	require.NoError(t, err)
	require.Equal(t, strings.Repeat("f", 32), s.WebhookKey)
	require.Len(t, s.SigningKey(), 32, "cursor and calendar key derived from the persistent material")
	pw := filepath.Join(t.TempDir(), "pg.password")
	require.NoError(t, os.WriteFile(pw, []byte("s3cret\n"), 0o600))
	t.Setenv("AFORO_DB_URL", "postgres://aforo@h:5432/db")
	t.Setenv("AFORO_DB_PASSWORD_FILE", pw)
	s, err = FromEnv()
	require.NoError(t, err)
	require.Equal(t, "postgres://aforo@h:5432/db", s.DBURL, "PostgreSQL selects the shared backend (ADR 0007)")
	require.Equal(t, "s3cret", s.DBPassword)
	require.Empty(t, s.DBPath)
}

func TestHardeningRefusals(t *testing.T) {
	t.Setenv("AFORO_TEST_MODE", "true")
	t.Setenv("AFORO_ADDR", "0.0.0.0")
	_, err := FromEnv()
	require.ErrorContains(t, err, "loopback", "test mode never listens off loopback")
	t.Setenv("AFORO_TEST_BIND_ANY", "true")
	_, err = FromEnv()
	require.NoError(t, err, "explicit opt-in for an isolated compose network")
	t.Setenv("AFORO_TEST_BIND_ANY", "")
	t.Setenv("AFORO_ADDR", "127.0.0.1")
	t.Setenv("AFORO_PPROF_ADDR", "0.0.0.0:6060")
	_, err = FromEnv()
	require.ErrorContains(t, err, "AFORO_PPROF_ADDR")
	t.Setenv("AFORO_PPROF_ADDR", "localhost:6060")
	s, err := FromEnv()
	require.NoError(t, err)
	require.Nil(t, s.SigningKey(), "test mode without key material: random per process")
	t.Setenv("AFORO_TEST_MODE", "")
	t.Setenv("AFORO_WEBHOOK_SECRET_KEY", "short")
	_, err = FromEnv()
	require.ErrorContains(t, err, "32 characters")
	t.Setenv("AFORO_WEBHOOK_SECRET_KEY", strings.Repeat("k", 32))
	t.Setenv("AFORO_JWT_PRIVATE_KEY_FILE", "")
	_, err = FromEnv()
	require.ErrorContains(t, err, "AFORO_JWT_PRIVATE_KEY_FILE")
}

// An unreadable secret file stops the start instead of running without the secret.
func TestUnreadableSecretFileIsAnError(t *testing.T) {
	t.Setenv("AFORO_TEST_MODE", "true")
	t.Setenv("AFORO_REDIS_PASSWORD", "")
	t.Setenv("AFORO_REDIS_PASSWORD_FILE", filepath.Join(t.TempDir(), "missing"))
	_, err := FromEnv()
	require.ErrorContains(t, err, "AFORO_REDIS_PASSWORD_FILE cannot be read")
	t.Setenv("AFORO_REDIS_PASSWORD_FILE", "")
	t.Setenv("AFORO_WEBHOOK_SECRET_KEY", "")
	t.Setenv("AFORO_WEBHOOK_SECRET_KEY_FILE", filepath.Join(t.TempDir(), "missing"))
	_, err = FromEnv()
	require.ErrorContains(t, err, "AFORO_WEBHOOK_SECRET_KEY_FILE cannot be read")
	t.Setenv("AFORO_WEBHOOK_SECRET_KEY_FILE", "")
	t.Setenv("AFORO_DB_URL", "postgres://aforo@h/db")
	t.Setenv("AFORO_DB_PASSWORD_FILE", filepath.Join(t.TempDir(), "missing"))
	_, err = FromEnv()
	require.ErrorContains(t, err, "AFORO_DB_PASSWORD_FILE cannot be read")
}

// Traces go to the traces-specific endpoint first, then the generic one, and nowhere when the
// exporter is "none" or nothing is set (ADR 0009: no exporter starts without an endpoint).
func TestOTLPEndpointPrecedence(t *testing.T) {
	t.Setenv("AFORO_TEST_MODE", "true")
	for _, c := range []struct{ exporter, traces, generic, want string }{
		{"", "", "", ""},
		{"", "", "http://jaeger:4318", "http://jaeger:4318"},
		{"", "http://traces:4318/v1/traces", "http://jaeger:4318", "http://traces:4318/v1/traces"},
		{"none", "", "http://jaeger:4318", ""},
		{" None ", "http://traces:4318", "", ""},
		{"otlp", "", " http://jaeger:4318 ", "http://jaeger:4318"},
	} {
		t.Setenv("OTEL_TRACES_EXPORTER", c.exporter)
		t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", c.traces)
		t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", c.generic)
		s, err := FromEnv()
		require.NoError(t, err)
		require.Equal(t, c.want, s.OTLPEndpoint, "%+v", c)
	}
}

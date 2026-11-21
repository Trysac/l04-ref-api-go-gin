package config

import (
	"os"
	"path/filepath"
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
	t.Setenv("AFORO_WEBHOOK_SECRET_KEY", "k")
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
	require.NoError(t, os.WriteFile(path, []byte("from-file\n"), 0o600))
	t.Setenv("AFORO_TEST_MODE", "")
	t.Setenv("AFORO_WEBHOOK_SECRET_KEY", "")
	t.Setenv("AFORO_WEBHOOK_SECRET_KEY_FILE", path)
	s, err := FromEnv()
	require.NoError(t, err)
	require.Equal(t, "from-file", s.WebhookKey)
	t.Setenv("AFORO_DB_URL", "postgres://u:p@h/db")
	_, err = FromEnv()
	require.ErrorContains(t, err, "docker-phase")
}

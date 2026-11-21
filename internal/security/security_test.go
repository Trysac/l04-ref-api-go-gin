package security

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

var now = time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)

func TestIssuerRoundTripAndExpiry(t *testing.T) {
	iss, err := NewIssuer("")
	require.NoError(t, err)
	tok, err := iss.Issue("u1", now)
	require.NoError(t, err)
	require.Equal(t, "u1", iss.Verify(tok, now.Add(14*time.Minute)))
	require.Equal(t, "", iss.Verify(tok, now.Add(15*time.Minute)), "exp is checked against the business clock")
	other, _ := NewIssuer("")
	require.Equal(t, "", other.Verify(tok, now), "foreign key")
	keys := iss.JWKS()["keys"].([]map[string]any)
	require.Equal(t, "ES256", keys[0]["alg"])
	require.NotContains(t, keys[0], "d")
}

func forge(t *testing.T, header map[string]any, claims map[string]any, sig string) string {
	t.Helper()
	enc := func(v any) string { b, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(b) }
	return enc(header) + "." + enc(claims) + "." + sig
}

func TestIssuerRejectsForgedTokens(t *testing.T) {
	iss, _ := NewIssuer("")
	good, _ := iss.Issue("u1", now)
	parts := strings.Split(good, ".")
	claims := map[string]any{"sub": "u1", "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "jti": "x"}
	cases := map[string]string{
		"none":       forge(t, map[string]any{"alg": "none", "kid": iss.kid}, claims, ""),
		"hs256":      forge(t, map[string]any{"alg": "HS256", "kid": iss.kid}, claims, parts[2]),
		"jku":        forge(t, map[string]any{"alg": "ES256", "kid": iss.kid, "jku": "https://evil"}, claims, parts[2]),
		"tampered":   parts[0] + "." + forge(t, map[string]any{}, claims, "")[3:] + "." + parts[2],
		"garbage":    "not.a.jwt",
		"unknownKid": forge(t, map[string]any{"alg": "ES256", "kid": "zzz"}, claims, parts[2]),
	}
	for name, tok := range cases {
		require.Equal(t, "", iss.Verify(tok, now), name)
	}
	// A token without jti is refused even when correctly signed.
	noJTI := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{"sub": "u1", "exp": now.Add(time.Hour).Unix()})
	noJTI.Header["kid"] = iss.kid
	signed, _ := noJTI.SignedString(iss.key)
	require.Equal(t, "", iss.Verify(signed, now))
}

func TestIssuerLoadsKeyFiles(t *testing.T) {
	dir := t.TempDir()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	pk8, _ := x509.MarshalPKCS8PrivateKey(key)
	sec1, _ := x509.MarshalECPrivateKey(key)
	write := func(name, typ string, der []byte) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600))
		return p
	}
	a, err := NewIssuer(write("a.pem", "PRIVATE KEY", pk8))
	require.NoError(t, err)
	b, err := NewIssuer(write("b.pem", "EC PRIVATE KEY", sec1))
	require.NoError(t, err)
	require.Equal(t, a.kid, b.kid, "the kid derives from the public key")
	tok, _ := a.Issue("u", now)
	require.Equal(t, "u", b.Verify(tok, now), "replicas sharing the key accept each other's tokens")
	_, err = NewIssuer(filepath.Join(dir, "missing.pem"))
	require.Error(t, err)
	_, err = NewIssuer(write("bad.pem", "PRIVATE KEY", []byte("nope")))
	require.Error(t, err)
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	der384, _ := x509.MarshalPKCS8PrivateKey(p384)
	_, err = NewIssuer(write("p384.pem", "PRIVATE KEY", der384))
	require.Error(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "x.pem"), []byte("x"), 0o600))
	_, err = NewIssuer(filepath.Join(dir, "x.pem"))
	require.Error(t, err)
}

func TestPasswords(t *testing.T) {
	h, err := HashPassword("Aforo-Demo-2027!")
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$"))
	require.True(t, VerifyPassword(h, "Aforo-Demo-2027!"))
	require.False(t, VerifyPassword(h, "wrong"))
	require.False(t, VerifyPassword("$bcrypt$x", "x"))
	require.False(t, VerifyPassword("$argon2id$v=19$m=x$a$b", "x"))
	require.False(t, VerifyPassword("$argon2id$v=19$m=1,t=1,p=1$!!$!!", "x"))
}

func TestSignerIsStrict(t *testing.T) {
	s, _ := NewSigner(nil)
	v := s.Sign([]byte(`{"o":1}`))
	require.Equal(t, `{"o":1}`, string(s.Verify(v)))
	for _, bad := range []string{"x" + v, v + "A", strings.Replace(v, ".", "", 1), "", ".", v[:len(v)-2]} {
		require.Nil(t, s.Verify(bad), bad)
	}
	other, _ := NewSigner([]byte("k"))
	require.Nil(t, other.Verify(v))
}

func TestSecretBox(t *testing.T) {
	b, err := NewSecretBox("material")
	require.NoError(t, err)
	sealed, err := b.Seal("whsec_abc")
	require.NoError(t, err)
	got, err := b.Open(sealed)
	require.NoError(t, err)
	require.Equal(t, "whsec_abc", got)
	same, _ := NewSecretBox("material")
	got, _ = same.Open(sealed)
	require.Equal(t, "whsec_abc", got, "the same key material opens secrets after a restart")
	random, _ := NewSecretBox("")
	_, err = random.Open(sealed)
	require.Error(t, err)
	_, err = b.Open([]byte("short"))
	require.Error(t, err)
}

func TestWebhookSignatureMatchesReceiver(t *testing.T) {
	// Known answer from Python's hmac, the way the suite's receiver.py signs: key = the whole
	// secret (whsec_ prefix included), message = "<t>.<raw body>".
	sig := WebhookSignature("whsec_x", 1700000000, []byte("{}"))
	require.Equal(t, "t=1700000000,v1=be8cb8325f2202445260a855532f967e30ad2a9394ce28da66ee02880ddcb661", sig)
	require.NotEqual(t, sig, WebhookSignature("whsec_y", 1700000000, []byte("{}")))
}

func TestSSRFGuard(t *testing.T) {
	for addr, global := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1111": true, "127.0.0.1": false, "10.1.2.3": false,
		"192.168.1.1": false, "169.254.169.254": false, "100.64.0.1": false, "0.0.0.0": false,
		"224.0.0.1": false, "::1": false, "fd00::1": false, "2002::1": false, "::ffff:127.0.0.1": false,
		"198.18.0.1": false, "240.0.0.1": false,
	} {
		require.Equal(t, global, GlobalIP(netip.MustParseAddr(addr)), addr)
	}
	ctx := context.Background()
	resolve := func(addrs []string, err error) Resolver {
		return func(context.Context, string) ([]string, error) { return addrs, err }
	}
	require.True(t, PublicHTTPS(ctx, "https://hooks.example/x", resolve([]string{"8.8.8.8"}, nil)))
	require.False(t, PublicHTTPS(ctx, "https://hooks.example/x", resolve([]string{"8.8.8.8", "10.0.0.1"}, nil)), "every address must be global")
	require.False(t, PublicHTTPS(ctx, "http://hooks.example/x", resolve([]string{"8.8.8.8"}, nil)), "https only")
	require.False(t, PublicHTTPS(ctx, "https://hooks.example/x", resolve(nil, errors.New("nx"))))
	require.False(t, PublicHTTPS(ctx, "https://127.0.0.1/x", resolve(nil, nil)))
	require.True(t, PublicHTTPS(ctx, "https://8.8.8.8/x", resolve(nil, nil)))
	require.False(t, PublicHTTPS(ctx, "::", resolve(nil, nil)))
}

func TestRandomHelpers(t *testing.T) {
	a, err := RandomToken(32)
	require.NoError(t, err)
	require.Len(t, a, 43)
	require.Len(t, RandomHex(8), 16)
	require.Len(t, SHA256Hex("x"), 64)
}

func TestDefaultResolver(t *testing.T) {
	addrs, err := DefaultResolver(context.Background(), "localhost")
	require.NoError(t, err)
	require.NotEmpty(t, addrs)
}

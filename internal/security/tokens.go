// Package security holds the cryptography of Aforo: ES256 access tokens, argon2id, HMAC-signed
// opaque strings, AES-GCM sealing of webhook secrets and the webhook signature (spec §3.2, §3.6).
package security

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// AccessTTL is the access-token lifetime (spec §3.2).
const AccessTTL = 15 * time.Minute

// Issuer signs and verifies ES256 access tokens with one P-256 key.
type Issuer struct {
	key *ecdsa.PrivateKey
	kid string
}

// NewIssuer loads the PEM key at path (PKCS#8 or SEC 1); an empty path generates an ephemeral key.
func NewIssuer(path string) (*Issuer, error) {
	var key *ecdsa.PrivateKey
	if path == "" {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		key = k
	} else {
		raw, err := os.ReadFile(path) //nolint:gosec // operator-provided key path (AFORO_JWT_PRIVATE_KEY_FILE)
		if err != nil {
			return nil, fmt.Errorf("AFORO_JWT_PRIVATE_KEY_FILE: %w", err)
		}
		block, _ := pem.Decode(raw)
		if block == nil {
			return nil, errors.New("AFORO_JWT_PRIVATE_KEY_FILE: no PEM block")
		}
		if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			ec, ok := parsed.(*ecdsa.PrivateKey)
			if !ok {
				return nil, errors.New("AFORO_JWT_PRIVATE_KEY_FILE: not an EC key")
			}
			key = ec
		} else if ec, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
			key = ec
		} else {
			return nil, errors.New("AFORO_JWT_PRIVATE_KEY_FILE: unsupported key format")
		}
		if key.Curve != elliptic.P256() {
			return nil, errors.New("AFORO_JWT_PRIVATE_KEY_FILE: the key must be P-256")
		}
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(der)
	return &Issuer{key: key, kid: hex.EncodeToString(sum[:8])}, nil
}

// Issue returns an access token for userID issued at now (business clock).
func (i *Issuer) Issue(userID string, now time.Time) (string, error) {
	claims := jwt.MapClaims{
		"sub": userID,
		"iat": now.Unix(),
		"exp": now.Add(AccessTTL).Unix(),
		"jti": uuid.NewString(),
	}
	t := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	t.Header["kid"] = i.kid
	return t.SignedString(i.key)
}

// forbiddenHeaders would let a token point at its own key (SEC-JWT-*): always rejected.
var forbiddenHeaders = []string{"jwk", "jku", "x5u", "x5c", "crit"}

// Verify returns the `sub` of a valid ES256 token with our kid, checked against now (the
// business clock, spec §3.8); "" for anything else.
func (i *Issuer) Verify(token string, now time.Time) string {
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{jwt.SigningMethodES256.Alg()}),
		jwt.WithTimeFunc(func() time.Time { return now }),
		jwt.WithExpirationRequired(),
	)
	parsed, err := parser.Parse(token, func(t *jwt.Token) (any, error) {
		for _, h := range forbiddenHeaders {
			if _, ok := t.Header[h]; ok {
				return nil, errors.New("forbidden header")
			}
		}
		if kid, _ := t.Header["kid"].(string); kid != i.kid {
			return nil, errors.New("unknown kid")
		}
		return &i.key.PublicKey, nil
	})
	if err != nil || !parsed.Valid {
		return ""
	}
	claims, ok := parsed.Claims.(jwt.MapClaims)
	if !ok {
		return ""
	}
	sub, _ := claims["sub"].(string)
	if _, hasJTI := claims["jti"].(string); !hasJTI || sub == "" {
		return ""
	}
	return sub
}

// JWKS is the public key set served at /.well-known/jwks.json.
func (i *Issuer) JWKS() map[string]any {
	enc := base64.RawURLEncoding
	x := make([]byte, 32)
	y := make([]byte, 32)
	i.key.X.FillBytes(x)
	i.key.Y.FillBytes(y)
	return map[string]any{"keys": []map[string]any{{
		"kty": "EC", "kid": i.kid, "alg": "ES256", "use": "sig", "crv": "P-256",
		"x": enc.EncodeToString(x), "y": enc.EncodeToString(y),
	}}}
}

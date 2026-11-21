package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// ---------------------------------------------------------------- argon2id (spec §3.2)

const (
	argonMemory  = 19 * 1024 // KiB = 19 MiB
	argonTime    = 2
	argonThreads = 1
	argonKeyLen  = 32
)

// argonSlots caps concurrent argon2 work (19 MiB each): a login flood queues instead of
// exhausting memory and CPU (security review S10).
var argonSlots = make(chan struct{}, 4)

func withArgonSlot[T any](f func() T) T {
	argonSlots <- struct{}{}
	defer func() { <-argonSlots }()
	return f()
}

// HashPassword returns a PHC string `$argon2id$v=19$m=19456,t=2,p=1$<salt>$<hash>`.
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := withArgonSlot(func() []byte {
		return argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	})
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime,
		argonThreads, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// VerifyPassword checks a password against a PHC string in constant time.
func VerifyPassword(phc, password string) bool {
	parts := strings.Split(phc, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[4])
	want, err2 := enc.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(want) == 0 || len(want) > 64 {
		return false
	}
	got := withArgonSlot(func() []byte {
		return argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want))) //nolint:gosec // len ≤ 64
	})
	return subtle.ConstantTimeCompare(got, want) == 1
}

// ---------------------------------------------------------------- signed opaque strings

// Signer issues HMAC-SHA256 signed opaque strings (cursors, calendar tokens):
// base64url(payload) "." base64url(mac). Decoding is strict and must re-encode to the input,
// so a prefix or a trailing character always invalidates the value.
type Signer struct{ key []byte }

// NewSigner returns a signer with key; nil key means a random one.
func NewSigner(key []byte) (*Signer, error) {
	if key == nil {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
	}
	return &Signer{key: key}, nil
}

var b64 = base64.RawURLEncoding.Strict()

// Sign returns the opaque string for payload.
func (s *Signer) Sign(payload []byte) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write(payload)
	return b64.EncodeToString(payload) + "." + b64.EncodeToString(mac.Sum(nil))
}

// Verify returns the payload of a value produced by Sign, or nil.
func (s *Signer) Verify(value string) []byte {
	body, sig, ok := strings.Cut(value, ".")
	if !ok {
		return nil
	}
	payload, err1 := b64.DecodeString(body)
	got, err2 := b64.DecodeString(sig)
	if err1 != nil || err2 != nil || b64.EncodeToString(payload) != body || b64.EncodeToString(got) != sig {
		return nil
	}
	mac := hmac.New(sha256.New, s.key)
	mac.Write(payload)
	if !hmac.Equal(mac.Sum(nil), got) {
		return nil
	}
	return payload
}

// ---------------------------------------------------------------- secrets at rest (spec §3.6)

// SecretBox seals webhook secrets with AES-256-GCM (nonce || ciphertext).
type SecretBox struct{ aead cipher.AEAD }

// NewSecretBox derives the key from material (AFORO_WEBHOOK_SECRET_KEY); empty material means a
// random per-process key (test mode only; config refuses it otherwise).
func NewSecretBox(material string) (*SecretBox, error) {
	var key []byte
	if material == "" {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
	} else {
		sum := sha256.Sum256([]byte(material))
		key = sum[:]
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &SecretBox{aead: aead}, nil
}

// Seal encrypts a secret.
func (b *SecretBox) Seal(secret string) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return append(nonce, b.aead.Seal(nil, nonce, []byte(secret), nil)...), nil
}

// Open decrypts a sealed secret.
func (b *SecretBox) Open(sealed []byte) (string, error) {
	n := b.aead.NonceSize()
	if len(sealed) < n {
		return "", errors.New("sealed secret too short")
	}
	plain, err := b.aead.Open(nil, sealed[:n], sealed[n:], nil)
	return string(plain), err
}

// ---------------------------------------------------------------- misc

// SHA256Hex hashes text.
func SHA256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// RandomToken returns n random bytes, base64url without padding.
func RandomToken(n int) (string, error) {
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// RandomHex returns n random bytes as hex.
func RandomHex(n int) string {
	raw := make([]byte, n)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

// WebhookSignature is `t=<unix>,v1=<hex HMAC-SHA256(secret, "<t>.<body>")>`; the HMAC key is
// the whole secret string, `whsec_` prefix included.
func WebhookSignature(secret string, unix int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(unix, 10) + "."))
	mac.Write(body)
	return fmt.Sprintf("t=%d,v1=%s", unix, hex.EncodeToString(mac.Sum(nil)))
}

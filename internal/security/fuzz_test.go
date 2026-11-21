package security

import "testing"

// FuzzSignerVerify: the cursor / calendar-token verifier never panics and only accepts values it
// signed itself (sheet §7: fuzzing of the cursor decoder and the signature verifier).
func FuzzSignerVerify(f *testing.F) {
	s, _ := NewSigner([]byte("fuzz-key"))
	good := s.Sign([]byte(`{"s":"orgs?","o":20}`))
	for _, seed := range []string{good, "x" + good, good + "A", ".", "", "a.b", "%%%.==="} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		payload := s.Verify(value)
		if payload != nil && s.Sign(payload) != value {
			t.Fatalf("accepted a value it did not produce: %q", value)
		}
	})
}

// FuzzVerifyToken: arbitrary strings are never accepted as access tokens.
func FuzzVerifyToken(f *testing.F) {
	iss, _ := NewIssuer("")
	tok, _ := iss.Issue("u", now)
	f.Add(tok)
	f.Add(tok[:len(tok)-1])
	f.Add("eyJhbGciOiJub25lIn0.e30.")
	f.Fuzz(func(t *testing.T, value string) {
		if value != tok && iss.Verify(value, now) != "" {
			t.Fatalf("accepted a forged token: %q", value)
		}
	})
}

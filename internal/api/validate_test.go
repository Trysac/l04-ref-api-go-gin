package api

import "testing"

func TestIsURI(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://example.com/hooks?x=1":   true,
		"http://127.0.0.1:29101/hooks/a":  true,
		"https://h.example/%20ok":         true,
		"https://Ï":                       false, // IRI, not a URI (Schemathesis ST108/ST201)
		"https://h.example/%zz":           false,
		"https://h.example/a b":           false,
		"mailto:someone@example.com":      false, // no authority
		"https://":                        false,
		"ftp://files.example/upload.json": true, // format only; the schema pattern limits schemes
	} {
		if got := isURI(raw); got != want {
			t.Errorf("isURI(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestNegotiate(t *testing.T) {
	for header, want := range map[string]string{
		"":                        "en",
		"es":                      "es",
		"es-PE,es;q=0.9,en;q=0.8": "es",
		"fr, es;q=0.5":            "es",
		"en;q=0.2, es;q=0.9":      "es",
		"es;q=0, en":              "en",
		"de":                      "en",
	} {
		if got := negotiate(header); got != want {
			t.Errorf("negotiate(%q) = %q, want %q", header, got, want)
		}
	}
}

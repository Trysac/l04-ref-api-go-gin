// Package api is the HTTP adapter and the use cases of Aforo: one handler per contract
// operation, written by hand so the error precedence of spec §3.1 is explicit (ADR 0004).
package api

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Trysac/l04-ref-api-go-gin/internal/contract"
)

// FieldError is one field error; Key selects the localized message (RN-14).
type FieldError struct {
	Field string
	Key   string
}

// Problem is an error rendered as application/problem+json (RFC 9457).
type Problem struct {
	Code    string
	Detail  string
	Errors  []FieldError
	Headers map[string]string
}

func (p *Problem) Error() string { return p.Code }

func problem(code string) *Problem { return &Problem{Code: code} }

func invalid(field, key string) *Problem {
	return &Problem{Code: "validation-failed", Errors: []FieldError{{field, key}}}
}

func malformed(param, key string) *Problem {
	return &Problem{Code: "malformed-request", Errors: []FieldError{{param, key}}}
}

var (
	errNotFound  = func() *Problem { return problem("not-found") }
	errForbidden = func() *Problem { return problem("forbidden") }
)

// catalog renders problems from contract/problems.yaml.
type catalog struct {
	typeBase string
	entries  map[string]contract.Problem
}

func newCatalog() (*catalog, error) {
	c, err := contract.Problems()
	if err != nil {
		return nil, err
	}
	out := &catalog{typeBase: c.TypeBase, entries: map[string]contract.Problem{}}
	for _, p := range c.Problems {
		out.entries[p.Code] = p
	}
	// Every code the code base raises must exist in the catalog: fail at start, not at runtime.
	for _, code := range usedCodes {
		if _, ok := out.entries[code]; !ok {
			return nil, fmt.Errorf("problems.yaml has no code %q", code)
		}
	}
	return out, nil
}

var usedCodes = []string{
	"malformed-request", "idempotency-key-required", "invalid-cursor", "unauthorized",
	"invalid-credentials", "refresh-reused", "forbidden", "not-found", "method-not-allowed",
	"email-taken", "slug-taken", "member-exists", "last-owner", "booking-exists", "event-full",
	"event-not-bookable", "invalid-transition", "capacity-below-taken", "event-not-editable",
	"cancellation-window-closed", "check-in-window-closed", "idempotency-in-progress",
	"precondition-failed", "precondition-required", "payload-too-large", "validation-failed",
	"idempotency-mismatch", "rate-limited", "internal-error",
}

func (c *catalog) status(code string) int { return c.entries[code].Status }

// wireProblem keeps the field order of the oracle and L01.
type wireProblem struct {
	Type     string      `json:"type"`
	Title    string      `json:"title"`
	Status   int         `json:"status"`
	Detail   string      `json:"detail,omitempty"`
	Instance string      `json:"instance,omitempty"`
	Code     string      `json:"code"`
	Errors   []wireField `json:"errors,omitempty"`
	TraceID  string      `json:"traceId"`
}

type wireField struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// render returns the problem body bytes in lang.
func (c *catalog) render(p *Problem, lang, path, traceID string) []byte {
	e := c.entries[p.Code]
	title := e.Title[lang]
	if title == "" {
		title = e.Title["en"]
	}
	w := wireProblem{
		Type: c.typeBase + p.Code, Title: title, Status: e.Status, Detail: p.Detail,
		Instance: path, Code: p.Code, TraceID: traceID,
	}
	for _, f := range p.Errors {
		w.Errors = append(w.Errors, wireField{Field: f.Field, Message: fieldMessage(f.Key, lang)})
	}
	b, _ := json.Marshal(w)
	return b
}

// ---------------------------------------------------------------- i18n (RN-14)

var fieldMessages = map[string][2]string{ // [en, es]
	"required":         {"This field is required", "Este campo es obligatorio"},
	"unknown":          {"Unknown property", "Propiedad desconocida"},
	"type":             {"Wrong type", "Tipo incorrecto"},
	"format":           {"Invalid format", "Formato no válido"},
	"range":            {"Value out of range", "Valor fuera de rango"},
	"length":           {"Invalid length", "Longitud no válida"},
	"empty":            {"At least one property is required", "Se requiere al menos una propiedad"},
	"pattern":          {"Does not match the expected pattern", "No coincide con el patrón esperado"},
	"enum":             {"Value not allowed", "Valor no permitido"},
	"unique":           {"Items must be unique", "Los elementos deben ser únicos"},
	"invalid":          {"Invalid value", "Valor no válido"},
	"start_future":     {"start must be in the future", "start debe estar en el futuro"},
	"start_before_end": {"start must be before end", "start debe ser anterior a end"},
	"venue_unknown":    {"Unknown venue", "Sede desconocida"},
	"timezone":         {"Unknown time zone", "Zona horaria desconocida"},
	"user_unknown":     {"No user with this email", "No existe un usuario con este correo"},
	"url_private":      {"URL resolves to a private or loopback address", "La URL apunta a una dirección privada o local"},
}

func fieldMessage(key, lang string) string {
	m, ok := fieldMessages[key]
	if !ok {
		m = fieldMessages["invalid"]
	}
	if lang == "es" {
		return m[1]
	}
	return m[0]
}

// negotiate picks es or en from Accept-Language: highest q first, ties keep header order,
// q=0 skipped, primary subtag decides; default en (the oracle's rule, issue #18 discussion).
func negotiate(header string) string {
	type ranked struct {
		q     float64
		index int
		tag   string
	}
	var tags []ranked
	for i, part := range strings.Split(header, ",") {
		pieces := strings.Split(strings.TrimSpace(part), ";")
		tag := strings.ToLower(strings.TrimSpace(pieces[0]))
		q := 1.0
		for _, param := range pieces[1:] {
			name, value, _ := strings.Cut(strings.TrimSpace(param), "=")
			if strings.TrimSpace(name) == "q" {
				v, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
				if err != nil {
					v = 0
				}
				q = v
			}
		}
		if tag != "" && q > 0 {
			tags = append(tags, ranked{q, i, tag})
		}
	}
	sort.SliceStable(tags, func(a, b int) bool { return tags[a].q > tags[b].q })
	for _, t := range tags {
		primary, _, _ := strings.Cut(t.tag, "-")
		if primary == "es" || primary == "en" {
			return primary
		}
	}
	return "en"
}

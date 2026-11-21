package api

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"

	"github.com/Trysac/l04-ref-api-go-gin/internal/contract"
	"github.com/Trysac/l04-ref-api-go-gin/internal/domain"
)

var (
	emailShape = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	uuidShape  = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// validator validates request bodies against #/components/schemas/<Name> of the embedded
// OpenAPI (JSON Schema 2020-12), with the formats the spec relies on. The email format is a
// shape check: reserved test domains such as aforo.example are valid (issue #8).
type validator struct {
	compiler *jsonschema.Compiler
	mu       sync.Mutex
	cache    map[string]*jsonschema.Schema
}

func newValidator() (*validator, error) {
	doc, err := contract.OpenAPI()
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	check := func(name string, ok func(string) bool) {
		c.RegisterFormat(&jsonschema.Format{Name: name, Validate: func(v any) error {
			if s, isString := v.(string); isString && !ok(s) {
				return fmt.Errorf("not a valid %s", name)
			}
			return nil
		}})
	}
	check("email", emailShape.MatchString)
	check("uuid", uuidShape.MatchString)
	check("date-time", func(s string) bool { _, ok := domain.ParseWire(s); return ok })
	check("uri", isURI)
	// Normalize the YAML-decoded document into the generic JSON form the compiler expects.
	raw, err := contract.OpenAPIJSON()
	if err != nil {
		return nil, err
	}
	generic, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	_ = doc
	if err := c.AddResource("mem://aforo/openapi.json", generic); err != nil {
		return nil, err
	}
	return &validator{compiler: c, cache: map[string]*jsonschema.Schema{}}, nil
}

// uriChars is the RFC 3986 character set (unreserved, reserved and '%').
const uriChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~:/?#[]@!$&'()*+,;=%"

// isURI is an RFC 3986 absolute URI with an authority: ASCII only (an IRI such as "https://Ï"
// is not a URI), valid percent-escapes, a scheme and a host.
func isURI(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !strings.ContainsRune(uriChars, rune(c)) {
			return false
		}
		if c == '%' && (i+2 >= len(s) || !isHex(s[i+1]) || !isHex(s[i+2])) {
			return false
		}
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme != "" && u.Host != ""
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func (v *validator) schema(name string) (*jsonschema.Schema, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if s, ok := v.cache[name]; ok {
		return s, nil
	}
	s, err := v.compiler.Compile("mem://aforo/openapi.json#/components/schemas/" + name)
	if err != nil {
		return nil, err
	}
	v.cache[name] = s
	return s, nil
}

func pointer(tokens []string) string {
	if len(tokens) == 0 {
		return ""
	}
	parts := make([]string, len(tokens))
	for i, t := range tokens {
		parts[i] = strings.ReplaceAll(strings.ReplaceAll(t, "~", "~0"), "/", "~1")
	}
	return "/" + strings.Join(parts, "/")
}

// errors returns the field errors of instance against schema name (empty = valid).
func (v *validator) errors(name string, instance any) ([]FieldError, error) {
	s, err := v.schema(name)
	if err != nil {
		return nil, err
	}
	verr := s.Validate(instance)
	if verr == nil {
		return nil, nil
	}
	var ve *jsonschema.ValidationError
	if !errors.As(verr, &ve) {
		return nil, verr
	}
	var out []FieldError
	collect(ve, &out)
	sort.SliceStable(out, func(a, b int) bool { return out[a].Field < out[b].Field })
	seen := map[FieldError]bool{}
	unique := out[:0]
	for _, f := range out {
		if !seen[f] {
			seen[f] = true
			unique = append(unique, f)
		}
	}
	if len(unique) == 0 {
		unique = []FieldError{{"", "invalid"}}
	}
	return unique, nil
}

func collect(e *jsonschema.ValidationError, out *[]FieldError) {
	if len(e.Causes) > 0 {
		for _, c := range e.Causes {
			collect(c, out)
		}
		return
	}
	path := e.InstanceLocation
	switch k := e.ErrorKind.(type) {
	case *kind.Required:
		for _, m := range k.Missing {
			*out = append(*out, FieldError{pointer(append(append([]string{}, path...), m)), "required"})
		}
		return
	case *kind.AdditionalProperties:
		for _, p := range k.Properties {
			*out = append(*out, FieldError{pointer(append(append([]string{}, path...), p)), "unknown"})
		}
		return
	}
	*out = append(*out, FieldError{pointer(path), keywordKey(e.ErrorKind)})
}

func keywordKey(k jsonschema.ErrorKind) string {
	switch k.(type) {
	case *kind.Type:
		return "type"
	case *kind.Format:
		return "format"
	case *kind.Minimum, *kind.Maximum, *kind.ExclusiveMinimum, *kind.ExclusiveMaximum:
		return "range"
	case *kind.MinLength, *kind.MaxLength, *kind.MinItems, *kind.MaxItems:
		return "length"
	case *kind.MinProperties:
		return "empty"
	case *kind.Pattern:
		return "pattern"
	case *kind.Enum, *kind.Const:
		return "enum"
	case *kind.UniqueItems:
		return "unique"
	default:
		return "invalid"
	}
}

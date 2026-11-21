// Package contract embeds the Aforo contract 1.0.0 (OpenAPI, problem catalog, seed) copied from
// the pinned r1-aforo-spec checkout. contract_test.go fails if the copies drift from it.
package contract

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed files/openapi.yaml
var openapiYAML []byte

//go:embed files/problems.yaml
var problemsYAML []byte

//go:embed files/seed-v1.json
var seedJSON []byte

// Problem is one entry of contract/problems.yaml.
type Problem struct {
	Code   string            `yaml:"code"`
	Status int               `yaml:"status"`
	Title  map[string]string `yaml:"title"`
}

// Catalog is the whole problem catalog.
type Catalog struct {
	TypeBase string    `yaml:"typeBase"`
	Problems []Problem `yaml:"problems"`
}

var (
	openapiOnce sync.Once
	openapiDoc  map[string]any
	openapiJSON []byte
	openapiErr  error
)

func loadOpenAPI() {
	var doc map[string]any
	if openapiErr = yaml.Unmarshal(openapiYAML, &doc); openapiErr != nil {
		return
	}
	openapiDoc = doc
	openapiJSON, openapiErr = json.Marshal(doc)
}

// OpenAPI returns the contract as a generic JSON document.
func OpenAPI() (map[string]any, error) {
	openapiOnce.Do(loadOpenAPI)
	return openapiDoc, openapiErr
}

// OpenAPIJSON returns the contract serialized as JSON (served at /openapi.json).
func OpenAPIJSON() ([]byte, error) {
	openapiOnce.Do(loadOpenAPI)
	return openapiJSON, openapiErr
}

// Problems parses the problem catalog.
func Problems() (Catalog, error) {
	var c Catalog
	if err := yaml.Unmarshal(problemsYAML, &c); err != nil {
		return c, fmt.Errorf("problems.yaml: %w", err)
	}
	return c, nil
}

// Seed is contract/seed/seed-v1.json (schema aforo-seed.v1).
type Seed struct {
	Version  string `json:"version"`
	Clock    string `json:"clock"`
	Defaults struct {
		Password string `json:"password"`
	} `json:"defaults"`
	Organizations []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Slug      string `json:"slug"`
		Locale    string `json:"locale"`
		CreatedAt string `json:"createdAt"`
	} `json:"organizations"`
	Users []struct {
		ID          string `json:"id"`
		Email       string `json:"email"`
		DisplayName string `json:"displayName"`
		Locale      string `json:"locale"`
	} `json:"users"`
	Memberships []struct {
		OrgID     string `json:"orgId"`
		UserID    string `json:"userId"`
		Role      string `json:"role"`
		CreatedAt string `json:"createdAt"`
	} `json:"memberships"`
	Venues []struct {
		ID        string  `json:"id"`
		OrgID     string  `json:"orgId"`
		Name      string  `json:"name"`
		Address   *string `json:"address"`
		Timezone  string  `json:"timezone"`
		CreatedAt string  `json:"createdAt"`
		UpdatedAt string  `json:"updatedAt"`
	} `json:"venues"`
	Events []struct {
		ID                        string  `json:"id"`
		OrgID                     string  `json:"orgId"`
		VenueID                   string  `json:"venueId"`
		Title                     string  `json:"title"`
		Description               *string `json:"description"`
		Start                     string  `json:"start"`
		End                       string  `json:"end"`
		Capacity                  int64   `json:"capacity"`
		WaitlistEnabled           bool    `json:"waitlistEnabled"`
		CancellationWindowMinutes int64   `json:"cancellationWindowMinutes"`
		Status                    string  `json:"status"`
		CreatedAt                 string  `json:"createdAt"`
		UpdatedAt                 string  `json:"updatedAt"`
	} `json:"events"`
	Bookings []struct {
		ID          string  `json:"id"`
		OrgID       string  `json:"orgId"`
		EventID     string  `json:"eventId"`
		UserID      string  `json:"userId"`
		Seats       int64   `json:"seats"`
		Status      string  `json:"status"`
		CreatedAt   string  `json:"createdAt"`
		UpdatedAt   string  `json:"updatedAt"`
		CancelledAt *string `json:"cancelledAt"`
		CheckedInAt *string `json:"checkedInAt"`
	} `json:"bookings"`
	WebhookSubscriptions []struct {
		ID          string   `json:"id"`
		OrgID       string   `json:"orgId"`
		URL         string   `json:"url"`
		Events      []string `json:"events"`
		Secret      string   `json:"secret"`
		Description *string  `json:"description"`
		Active      bool     `json:"active"`
		CreatedAt   string   `json:"createdAt"`
	} `json:"webhookSubscriptions"`
	// Fixtures names the identities the conformance suite (and our tests) rely on.
	Fixtures struct {
		Orgs  map[string]string `json:"orgs"`
		Users map[string]struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"users"`
		Venues   map[string]string `json:"venues"`
		Events   map[string]string `json:"events"`
		Webhooks map[string]string `json:"webhooks"`
	} `json:"fixtures"`
}

// LoadSeed parses the embedded seed.
func LoadSeed() (*Seed, error) {
	var s Seed
	if err := json.Unmarshal(seedJSON, &s); err != nil {
		return nil, fmt.Errorf("seed-v1.json: %w", err)
	}
	return &s, nil
}

// Files exposes the raw embedded files (drift test).
func Files() map[string][]byte {
	return map[string][]byte{
		"openapi.yaml":      openapiYAML,
		"problems.yaml":     problemsYAML,
		"seed/seed-v1.json": seedJSON,
	}
}

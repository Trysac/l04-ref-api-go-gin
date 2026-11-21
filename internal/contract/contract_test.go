package contract

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The embedded copies must equal the pinned spec checkout (.aforo-spec, make spec).
func TestEmbeddedContractMatchesPinnedSpec(t *testing.T) {
	root := os.Getenv("AFORO_SPEC_DIR")
	if root == "" {
		root = filepath.Join("..", "..", ".aforo-spec")
	}
	if _, err := os.Stat(filepath.Join(root, "contract")); err != nil {
		t.Skip("no pinned spec checkout; run make spec")
	}
	for name, embedded := range Files() {
		onDisk, err := os.ReadFile(filepath.Join(root, "contract", filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !bytes.Equal(bytes.ReplaceAll(onDisk, []byte("\r\n"), []byte("\n")), embedded) {
			t.Errorf("%s drifted from the pinned spec: copy it again (make spec-sync)", name)
		}
	}
}

func TestContractParses(t *testing.T) {
	doc, err := OpenAPI()
	if err != nil || doc["openapi"] == nil {
		t.Fatalf("openapi: %v", err)
	}
	cat, err := Problems()
	if err != nil || len(cat.Problems) < 29 {
		t.Fatalf("problems: %v (%d)", err, len(cat.Problems))
	}
	seed, err := LoadSeed()
	if err != nil || len(seed.Bookings) != 420 {
		t.Fatalf("seed: %v", err)
	}
}

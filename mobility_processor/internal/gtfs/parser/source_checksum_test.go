package parser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareChecksSourceIdentityBeforeStructuralValidation(t *testing.T) {
	ctx := context.Background()
	cleaned, raw := fixture(t), fixture(t)
	extra := map[string]string{
		"trips.txt":      "R000,WK,invalid-single-stop,Main,0,SH-0,1,\n",
		"stop_times.txt": "invalid-single-stop,25:00:00,25:00:10,000123,0,0,0,1,\n",
	}
	for name, record := range extra {
		path := filepath.Join(raw, name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, append(data, record...), 0600); err != nil {
			t.Fatal(err)
		}
	}
	expected, err := Checksum(ctx, cleaned)
	if err != nil {
		t.Fatal(err)
	}
	opt := PrepareOptions{MaxRows: 100, ChunkRows: 2, ExpectedChecksum: expected}

	if _, err = Prepare(ctx, raw, opt); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("expected checksum rejection before CSV validation, got %v", err)
	}
	plan, err := Prepare(ctx, cleaned, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if plan.Checksum != expected || len(plan.Metadata.Trips) != 4 {
		t.Fatalf("unexpected prepared source: checksum %s, trips %d", plan.Checksum, len(plan.Metadata.Trips))
	}

	opt.ExpectedChecksum, err = Checksum(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Prepare(ctx, raw, opt); err == nil || !strings.Contains(err.Error(),
		"stop_times.txt source_id=invalid-single-stop: trip needs at least two stop occurrences") {
		t.Fatalf("matching checksum must still reject a single occurrence, got %v", err)
	}

	if err = os.WriteFile(filepath.Join(cleaned, "ope38-manifest.json"), []byte(`{"task":"OPE-38"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if sum, err := Checksum(ctx, cleaned); err != nil || sum != expected {
		t.Fatalf("provenance manifest changed canonical checksum: %s, %v", sum, err)
	}
}

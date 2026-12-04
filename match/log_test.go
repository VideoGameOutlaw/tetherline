package match

import (
	"bytes"
	"os"
	"testing"
)

// TestChecksumLogGolden compares against a log recorded on amd64. The same
// test runs on arm64 in CI, so it fails if the simulation depends on the
// architecture. Regenerate with: go run ./cmd/tetherline sums > match/testdata/checksums.txt
func TestChecksumLogGolden(t *testing.T) {
	want, err := os.ReadFile("testdata/checksums.txt")
	if err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	if err := WriteChecksumLog(&got, 40, 600); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("checksum log differs from the recorded one:\n%s", got.String())
	}
}

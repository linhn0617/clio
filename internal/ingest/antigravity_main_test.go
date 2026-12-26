package ingest

import (
	"os"
	"testing"
)

// TestMain points clio's data directory at a temporary one: an ingest pass with the
// Antigravity source sweeps it, and copies the summaries database into it.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "clio-ingest-test-*")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("XDG_DATA_HOME", dir); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

package ingest

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/linhn0617/clio/internal/model"
)

// The adapter is registered only when agy's brain directory exists, and its
// absence is silent.
func TestAntigravityRegisteredOnlyWithABrainDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	registered := func() (found bool, logged string) {
		var buf bytes.Buffer
		ing := NewWithBuiltinSources(openTestDB(t), slog.New(slog.NewTextHandler(&buf, nil)))
		for _, s := range ing.sources {
			found = found || s.Name() == model.SourceAntigravity
		}
		if _, err := ing.IngestAll(context.Background(), t.TempDir(), false); err != nil {
			t.Fatal(err)
		}
		return found, buf.String()
	}
	if found, logged := registered(); found || logged != "" {
		t.Errorf("without a brain dir: registered=%v log=%q", found, logged)
	}
	if err := os.MkdirAll(filepath.Join(home, ".gemini", "antigravity-cli", "brain"), 0o755); err != nil {
		t.Fatal(err)
	}
	if found, _ := registered(); !found {
		t.Error("with a brain dir the source is not registered")
	}
}

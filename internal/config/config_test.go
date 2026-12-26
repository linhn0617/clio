package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestDataDirIgnoresRelativeXDG(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "relative/dir")
	dir, err := DataDir()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dir, "relative/dir") {
		t.Fatalf("relative XDG_DATA_HOME must be ignored, got %q", dir)
	}
}

func TestDataDirHonorsAbsoluteXDG(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "xdg")
	t.Setenv("XDG_DATA_HOME", abs)
	dir, err := DataDir()
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(abs, "clio") {
		t.Fatalf("absolute XDG_DATA_HOME not honored: got %q want %q", dir, filepath.Join(abs, "clio"))
	}
}

func TestAntigravityBrainDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	dir, err := AntigravityBrainDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".gemini", "antigravity-cli", "brain"); dir != want {
		t.Fatalf("AntigravityBrainDir() = %q, want %q", dir, want)
	}
}

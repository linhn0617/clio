package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func runCapturingStdout(t *testing.T, cmd *cobra.Command, args ...string) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = orig }()
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	cmd.SetArgs(args)
	cmd.SetOut(w)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	execErr := cmd.Execute()
	_ = w.Close()
	out := <-done
	if execErr != nil {
		t.Fatalf("%s %v: %v", cmd.Name(), args, execErr)
	}
	return out
}

// Antigravity sessions are opt-in: a read command without --source never returns
// one, whatever the index holds.
func TestAntigravityRowsNeedSourceFlag(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "xdg"))
	brain := filepath.Join(home, ".gemini", "antigravity-cli", "brain")
	if err := os.CopyFS(brain, os.DirFS(filepath.Join("..", "ingest", "testdata", "antigravity", "brain"))); err != nil {
		t.Fatal(err)
	}
	runCapturingStdout(t, newIndexCmd())

	for name, tc := range map[string]struct {
		cmd  func() *cobra.Command
		args []string
	}{
		"search": {newSearchCmd, []string{"a.txt", "--include-tool-output"}},
		"list":   {newListCmd, nil},
	} {
		if out := runCapturingStdout(t, tc.cmd(), tc.args...); strings.Contains(out, "a98d8632") {
			t.Errorf("%s without --source returned an Antigravity row:\n%s", name, out)
		}
		out := runCapturingStdout(t, tc.cmd(), append([]string{"--source", "antigravity"}, tc.args...)...)
		if !strings.Contains(out, "a98d8632") {
			t.Errorf("%s --source antigravity did not return the session:\n%s", name, out)
		}
	}
}

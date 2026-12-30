package cli

import (
	"context"
	"testing"
	"time"

	"github.com/linhn0617/clio/internal/config"
	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/watcher"
)

// unfilledDB is clio's own database with one message whose end is not recorded yet.
func unfilledDB(t *testing.T) *db.DB {
	t.Helper()
	path, err := config.DBPath()
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	for _, q := range []string{
		`INSERT INTO messages(session_uuid, seq, role, content, raw_json) VALUES ('s', 0, 'user', '先做遮蔽', '{}')`,
		`DELETE FROM message_tails`,
		`UPDATE message_tails_state SET missing_through = (SELECT MAX(id) FROM messages)`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// Each way clio opens the index for writing goes on with the short-word index.
func TestShortWordIndexGetsFilled(t *testing.T) {
	for name, run := range map[string]func(t *testing.T, d *db.DB){
		"mcp": func(t *testing.T, d *db.DB) {
			orig := runWatcher
			t.Cleanup(func() { runWatcher = orig })
			runWatcher = func(context.Context, *watcher.Watcher) error { return nil }
			newMCPRuntime(d, "/p", discardLogger(), nil).watch(context.Background())
		},
		"read command": func(t *testing.T, _ *db.DB) {
			d, err := openAndCatchUp()
			if err != nil {
				t.Fatal(err)
			}
			d.Close()
		},
		"index": func(t *testing.T, _ *db.DB) {
			cmd := newIndexCmd()
			cmd.SetArgs(nil)
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			cmdHome(t)
			d := unfilledDB(t)
			run(t, d)
			var left, tails int
			if err := d.QueryRow(`SELECT missing_through, (SELECT count(*) FROM message_tails) FROM message_tails_state`).Scan(&left, &tails); err != nil {
				t.Fatal(err)
			}
			if left != 0 || tails != 1 {
				t.Errorf("missing through %d with %d ends recorded, want 0 and 1", left, tails)
			}
		})
	}
}

// clio index leaves the write lock free between steps, for a clio mcp that starts meanwhile.
func TestIndexRestsWhileFilling(t *testing.T) {
	cmdHome(t)
	d := unfilledDB(t)
	for _, q := range []string{
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 1500)
		 INSERT INTO messages(session_uuid, seq, role, content, raw_json) SELECT 's', i, 'user', '訊息', '{}' FROM n`,
		`UPDATE message_tails_state SET missing_through = (SELECT MAX(id) FROM messages)`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	orig := tailsRest
	t.Cleanup(func() { tailsRest = orig })
	tailsRest = 2 * time.Second
	start := time.Now()
	cmd := newIndexCmd()
	cmd.SetArgs(nil)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < tailsRest {
		t.Errorf("two steps took %v, so there was no rest of %v between them", took, tailsRest)
	}
}

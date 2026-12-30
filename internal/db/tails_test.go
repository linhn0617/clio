package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// openBefore creates a database with only the migrations that come before name.
func openBefore(t *testing.T, name string) *DB {
	t.Helper()
	sqlDB, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "old.sqlite")+"?_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	sqlDB.SetMaxOpenConns(1)
	d := &DB{DB: sqlDB}
	if _, err := d.Exec(`CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	entries, err := migrationsFS.ReadDir("migrations") // sorted by name
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() >= name {
			break
		}
		stmts, err := migrationsFS.ReadFile("migrations/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		if err := d.applyMigration(e.Name(), string(stmts)); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func TestFillTailsAfterUpgrade(t *testing.T) {
	d := openBefore(t, "0021_short_word_search.sql")
	exec := func(q string) {
		t.Helper()
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 2500)
		INSERT INTO messages(id, session_uuid, seq, role, content, raw_json)
		SELECT CASE WHEN i > 1200 THEN i + 1000000 ELSE i END, 's', i, 'user', '訊息' || i, '{}' FROM n`)
	if err := d.migrate(); err != nil {
		t.Fatal(err)
	}
	check := func(when string, wantTails int, wantDone bool) {
		t.Helper()
		var tails, wrong int
		var left int64
		if err := d.QueryRow(`SELECT (SELECT count(*) FROM message_tails), (SELECT missing_through FROM message_tails_state),
			(SELECT count(*) FROM messages m LEFT JOIN message_tails t USING (id)
			 WHERE m.id > (SELECT missing_through FROM message_tails_state) AND t.tail IS NOT substr(m.content, -2))`).Scan(&tails, &left, &wrong); err != nil {
			t.Fatal(err)
		}
		if tails != wantTails || wrong != 0 || (left == 0) != wantDone {
			t.Errorf("%s: %d ends, %d missing or wrong, missing through %d; want %d ends, done %v", when, tails, wrong, left, wantTails, wantDone)
		}
	}
	check("after the migration", 0, false)
	if err := d.FillTails(context.Background(), time.Nanosecond, 0); err != nil {
		t.Fatal(err)
	}
	check("after one step", tailsStep, false)
	exec(`INSERT INTO messages(session_uuid, seq, role, content, raw_json) VALUES ('s', 9999, 'user', '新的', '{}')`)
	check("with a new message", tailsStep+1, false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := d.FillTails(ctx, 0, 0); err == nil {
		t.Error("a cancelled fill reported success")
	}
	if err := d.FillTails(context.Background(), 0, 0); err != nil {
		t.Fatal(err)
	}
	check("when finished", 2501, true)
	exec(`DELETE FROM messages WHERE seq = 9999`)
	check("after a delete", 2500, true)
}

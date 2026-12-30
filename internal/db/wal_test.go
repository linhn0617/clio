package db

import (
	"os"
	"path/filepath"
	"testing"
)

// A read that is still open keeps SQLite from reusing the -wal file, so writes made
// meanwhile make it grow. Once the read ends, it has to shrink again although other
// processes keep the database open: SQLite only deletes the file when the last one closes.
func TestWALShrinksAfterLongRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db.sqlite")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ro, err := OpenReadOnly(path) // stays open throughout, as in `clio mcp`
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	write := func(seq, bytes int) {
		t.Helper()
		if _, err := d.Exec(`INSERT INTO messages(session_uuid, seq, role, content, raw_json)
			VALUES ('s', ?, 'user', 'hi', hex(zeroblob(?)))`, seq, bytes/2); err != nil {
			t.Fatal(err)
		}
	}
	walSize := func() int64 {
		t.Helper()
		fi, err := os.Stat(path + "-wal")
		if err != nil {
			t.Fatal(err)
		}
		return fi.Size()
	}

	tx, err := ro.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM messages`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	const big = 24
	for i := range big {
		write(i, 1<<20)
	}
	if got := walSize(); got <= walSizeLimit {
		t.Fatalf("-wal is %d bytes during the read, want more than the limit of %d", got, walSizeLimit)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	// One commit to copy everything back, the next to start the file over.
	write(big, 2)
	write(big+1, 2)
	if got := walSize(); got > walSizeLimit {
		t.Errorf("-wal is still %d bytes after the read, want at most %d", got, walSizeLimit)
	}
	if err := ro.QueryRow(`SELECT count(*) FROM messages`).Scan(&n); err != nil || n != big+2 {
		t.Errorf("messages = %d, %v; want %d", n, err, big+2)
	}
}

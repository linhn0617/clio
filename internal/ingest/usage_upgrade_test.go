package ingest

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/linhn0617/clio/internal/db"
)

// makeUsageOutdated stores what the uuid-keyed scan would have: doubled counts
// on rows of the old algorithm version.
func makeUsageOutdated(t *testing.T, d *db.DB, uuid string) {
	t.Helper()
	if _, err := d.Exec(`UPDATE session_usage SET input_tokens = 20, output_tokens = 10, total_tokens = 40, usage_version = 1 WHERE session_uuid = ?`, uuid); err != nil {
		t.Fatal(err)
	}
}

func usageState(t *testing.T, d *db.DB, uuid string) (total, version int64) {
	t.Helper()
	if err := d.QueryRow(`SELECT SUM(total_tokens), MIN(usage_version) FROM session_usage WHERE session_uuid = ?`, uuid).Scan(&total, &version); err != nil {
		t.Fatal(err)
	}
	return
}

func wantUsage(t *testing.T, d *db.DB, uuid string, total, version int64) {
	t.Helper()
	if gt, gv := usageState(t, d, uuid); gt != total || gv != version {
		t.Fatalf("%s total=%d version=%d; want %d, %d", uuid, gt, gv, total, version)
	}
}

// outdatedSession indexes one two-row response (10 in, 5 out, 3 read, 2 created:
// total 20) and then ages its aggregate to the doubled total 40.
func outdatedSession(t *testing.T) (*Ingester, *db.DB, string, string) {
	t.Helper()
	projects := t.TempDir()
	path := writeSession(t, projects, "-Users-x-proj", "sess-u", cuUser, cuRow("r-1", "msg-1", 5), cuRow("r-2", "msg-1", 5))
	database := openTestDB(t)
	ing := New(database, nil)
	if _, err := ing.IngestAll(context.Background(), projects, false); err != nil {
		t.Fatal(err)
	}
	wantUsage(t, database, "sess-u", 20, 2)
	makeUsageOutdated(t, database, "sess-u")
	return ing, database, projects, path
}

func appendRaw(t *testing.T, path, data string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(data); err != nil {
		t.Fatal(err)
	}
}

func TestOutdatedUsageRecomputedWithoutRewritingMessages(t *testing.T) {
	ctx := context.Background()
	ing, database, projects, _ := outdatedSession(t)
	gone := writeSession(t, projects, "-Users-x-proj", "sess-gone", strings.ReplaceAll(cuRow("g-1", "msg-g", 5), "sess-u", "sess-gone"))
	if _, err := ing.IngestAll(ctx, projects, false); err != nil {
		t.Fatal(err)
	}
	makeUsageOutdated(t, database, "sess-u") // the pass above had recomputed it
	makeUsageOutdated(t, database, "sess-gone")
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`UPDATE messages SET raw_json = ''`); err != nil {
		t.Fatal(err)
	}

	st, err := ing.IngestAll(ctx, projects, false)
	if err != nil {
		t.Fatal(err)
	}
	wantUsage(t, database, "sess-u", 20, 2)
	wantUsage(t, database, "sess-gone", 40, 1)
	if st.UsageRecomputed != 1 {
		t.Fatalf("UsageRecomputed=%d want 1", st.UsageRecomputed)
	}
	var restored, stale int
	if err := database.QueryRow(`SELECT (SELECT COUNT(*) FROM messages WHERE raw_json != ''), (SELECT SUM(usage_stale) FROM ingest_state)`).Scan(&restored, &stale); err != nil {
		t.Fatal(err)
	}
	if restored != 0 || stale != 0 {
		t.Fatalf("restored raw_json=%d stale files=%d; want 0, 0", restored, stale)
	}
	if st, err = ing.IngestAll(ctx, projects, false); err != nil || st.UsageRecomputed != 0 {
		t.Fatalf("second pass recomputed %d (err %v); want 0", st.UsageRecomputed, err)
	}
}

// A file ending in half a line grows without a complete new line: the pass
// commits nothing but must still recompute.
func TestOutdatedUsageRecomputedBehindPartialLine(t *testing.T) {
	ing, database, projects, path := outdatedSession(t)
	appendRaw(t, path, `{"type":"assist`)
	if _, err := ing.IngestAll(context.Background(), projects, false); err != nil {
		t.Fatal(err)
	}
	wantUsage(t, database, "sess-u", 20, 2)
}

func TestUsageRescanAbandonsChangedFile(t *testing.T) {
	ing, database, _, path := outdatedSession(t)
	reached := false
	ing.preCommitHook = func() { reached = true; appendRaw(t, path, cuUser+"\n") }
	if _, _, err := ing.IngestFile(context.Background(), path, false); err != nil {
		t.Fatal(err)
	}
	if !reached {
		t.Fatal("rescan never reached its write transaction")
	}
	wantUsage(t, database, "sess-u", 40, 1)
}

func TestUsageRescanFailureStaysPending(t *testing.T) {
	ctx := context.Background()
	ing, database, _, path := outdatedSession(t)
	ing.preRescanHook = func(f *os.File) { f.Close() } // the scan's seek fails
	if _, _, err := ing.IngestFile(ctx, path, false); err != nil {
		t.Fatal(err)
	}
	wantUsage(t, database, "sess-u", 40, 1)
	if _, _, stale := readUsageDiag(t, database, path); stale != 1 {
		t.Fatalf("usage_stale=%d want 1 after a failed scan", stale)
	}
	ing.preRescanHook = nil
	if _, _, err := ing.IngestFile(ctx, path, false); err != nil {
		t.Fatal(err)
	}
	wantUsage(t, database, "sess-u", 20, 2)
	if _, _, stale := readUsageDiag(t, database, path); stale != 0 {
		t.Fatalf("usage_stale=%d want 0 after the retry", stale)
	}
}

// A failed scan flags the file. The next pass clears the flag although the file did
// not change and its rows are current: here another process recomputed them while
// this one's scan was failing.
func TestUsageStaleFlagClearedAfterLostRace(t *testing.T) {
	ctx := context.Background()
	ing, database, _, path := outdatedSession(t)
	other := New(database, nil)
	ing.preRescanHook = func(f *os.File) {
		if _, _, err := other.IngestFile(ctx, path, false); err != nil {
			t.Error(err)
		}
		f.Close() // the scan's seek fails
	}
	if _, _, err := ing.IngestFile(ctx, path, false); err != nil {
		t.Fatal(err)
	}
	wantUsage(t, database, "sess-u", 20, 2)
	ing.preRescanHook = nil
	if _, _, err := ing.IngestFile(ctx, path, false); err != nil {
		t.Fatal(err)
	}
	wantUsage(t, database, "sess-u", 20, 2)
	if _, _, stale := readUsageDiag(t, database, path); stale != 0 {
		t.Fatalf("usage_stale=%d want 0 after the next pass", stale)
	}
}

// The same for a flag an ordinary ingest left, also when the session has no usage
// rows yet. Once cleared, unchanged passes scan nothing.
func TestUsageStaleFlagRetriedOnUnchangedFile(t *testing.T) {
	ctx := context.Background()
	ing, database, _, path := outdatedSession(t)
	if _, err := database.Exec(`DELETE FROM session_usage`); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`UPDATE ingest_state SET usage_stale = 1`); err != nil {
		t.Fatal(err)
	}
	scans := 0
	ing.preRescanHook = func(*os.File) { scans++ }
	for range 2 {
		if _, _, err := ing.IngestFile(ctx, path, false); err != nil {
			t.Fatal(err)
		}
	}
	wantUsage(t, database, "sess-u", 20, 2)
	if _, _, stale := readUsageDiag(t, database, path); stale != 0 || scans != 1 {
		t.Fatalf("usage_stale=%d scans=%d; want 0, 1", stale, scans)
	}
}

// Two copies of a session: only the file the session row points at is scanned.
func TestUsageRescanOnlyByOwningFile(t *testing.T) {
	ctx := context.Background()
	ing, database, projects, first := outdatedSession(t)
	owner := writeSession(t, projects, "-Users-x-other", "sess-u", cuUser, cuRow("r-9", "msg-9", 5))
	if _, _, err := ing.IngestFile(ctx, owner, false); err != nil {
		t.Fatal(err)
	}
	makeUsageOutdated(t, database, "sess-u")
	scans := 0
	ing.preRescanHook = func(*os.File) { scans++ }
	if _, _, err := ing.IngestFile(ctx, first, false); err != nil {
		t.Fatal(err)
	}
	if scans != 0 {
		t.Fatalf("non-owning file was scanned %d times", scans)
	}
	wantUsage(t, database, "sess-u", 40, 1)
	if _, _, err := ing.IngestFile(ctx, owner, false); err != nil {
		t.Fatal(err)
	}
	if scans != 1 {
		t.Fatalf("owner scans=%d want 1", scans)
	}
	wantUsage(t, database, "sess-u", 20, 2)
}

// Codex rows carry the column default; they are never a reason to rescan.
func TestMigrationLeavesCodexUsageAlone(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	path := writeUsageRollout(t, root, codexUsageUUID, cxMeta, cxUser, cxTok1, cxAsst)
	database := openTestDB(t)
	ing := New(database, nil)
	ing.AddSource(codexSource{root: root})
	if _, _, err := ing.IngestFile(ctx, path, false); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`UPDATE session_usage SET total_tokens = 999, usage_version = 1`); err != nil {
		t.Fatal(err)
	}
	scans := 0
	ing.preRescanHook = func(*os.File) { scans++ }
	if _, _, err := ing.IngestFile(ctx, path, false); err != nil {
		t.Fatal(err)
	}
	wantUsage(t, database, codexUsageUUID, 999, 1)
	if _, _, stale := readUsageDiag(t, database, path); stale != 0 || scans != 0 {
		t.Fatalf("codex file stale=%d scans=%d; want 0, 0", stale, scans)
	}
}

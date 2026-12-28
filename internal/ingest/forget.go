package ingest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/model"
)

// errForgotten aborts a commit whose session, or its parent, was forgotten.
var errForgotten = errors.New("session was forgotten")

// ErrNotIndexed means Forget found no such session.
var ErrNotIndexed = errors.New("session is not in the index")

type rowQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
}

// isForgotten reports whether any of ids was forgotten. Empty ones never count: a
// top-level session has an empty parent.
func isForgotten(q rowQuerier, ids ...string) (bool, error) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	var n int
	err := q.QueryRow(`SELECT count(*) FROM forgotten_sessions WHERE session_uuid <> ''
		AND session_uuid IN (?`+strings.Repeat(",?", len(ids)-1)+`)`, args...).Scan(&n)
	return n > 0, err
}

// skipForgotten reports whether a session about to be committed was forgotten, itself or
// as a subagent. A Codex subagent is linked by its content alone, so its id is recorded
// too, under the original request, and what it spawned leaves the index with it: that may
// have been read first. Claude Code subagents are found through their folder or parent;
// their ids are not recorded, since another conversation can have one of the same name.
func (ing *Ingester) skipForgotten(ctx context.Context, tx *sql.Tx, sess model.Session) (bool, error) {
	ids := []string{sess.UUID, sess.ParentSession}
	if sess.Source == "" || sess.Source == model.SourceClaudeCode {
		ids = append(ids, db.SubagentParents(sess.SourceFile)...)
	}
	skip, err := isForgotten(tx, ids...)
	if err != nil || !skip || sess.Source != model.SourceCodex || sess.UUID == "" || sess.ParentSession == "" {
		return skip, err
	}
	var root string
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(root_uuid,''),session_uuid) FROM forgotten_sessions WHERE session_uuid=?`, sess.ParentSession).Scan(&root)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return true, ing.removeFamily(ctx, tx, sess.UUID, root)
}

// pathIDs returns the id of the session a transcript belongs to, then those of the
// sessions whose folder holds it as a subagent's, without reading the file. The first
// can be empty: some Codex files name their session only inside.
func pathIDs(src Source, path string) []string {
	ids := []string{src.SessionIDFromPath(path)}
	if src.Name() == model.SourceClaudeCode {
		ids = append(ids, db.SubagentParents(path)...)
	}
	return ids
}

// ForgottenFiles returns a test for transcripts that are left out of the index
// because their session was forgotten. It reads the file when the path does not tell,
// so ask only about files that are not indexed.
func (ing *Ingester) ForgottenFiles() (func(path string) bool, error) {
	list, err := ing.forgotten(context.Background(), "")
	if err != nil {
		if strings.Contains(err.Error(), "no such table") { // read-only, not migrated yet
			return func(string) bool { return false }, nil
		}
		return nil, err
	}
	ids := make(map[string]bool, len(list))
	for _, f := range list {
		ids[f.UUID] = f.UUID != ""
	}
	return func(path string) bool {
		src := ing.sourceFor(path)
		if src == nil || len(list) == 0 {
			return false
		}
		for _, id := range pathIDs(src, path) {
			if ids[id] {
				return true
			}
		}
		f, err := os.Open(path)
		if err != nil {
			return false
		}
		defer f.Close()
		res, err := src.ParseFile(ing, f, 0, 0, path)
		return err == nil && (ids[res.Session.UUID] || ids[res.Session.ParentSession])
	}, nil
}

// ForgottenSession is one row of forgotten_sessions.
type ForgottenSession struct {
	UUID string
	At   int64
}

// Forgotten lists the sessions that were asked to be forgotten, newest first, without
// the subagents that went with them.
func (ing *Ingester) Forgotten(ctx context.Context) ([]ForgottenSession, error) {
	return ing.forgotten(ctx, ` WHERE root_uuid = ''`)
}

func (ing *Ingester) forgotten(ctx context.Context, where string) ([]ForgottenSession, error) {
	rows, err := ing.db.QueryContext(ctx, `SELECT session_uuid, forgotten_at FROM forgotten_sessions`+where+` ORDER BY forgotten_at DESC, session_uuid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ForgottenSession
	for rows.Next() {
		var f ForgottenSession
		if err := rows.Scan(&f.UUID, &f.At); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Forget deletes a session and its subagents from the index and records the id, in one
// transaction, so that no later pass reads them back in. Subagents are skipped through
// the given id, or recorded under it, so that Unforget restores them together.
func (ing *Ingester) Forget(ctx context.Context, uuid string) error {
	if uuid == "" {
		return errors.New("a session without an id cannot be forgotten")
	}
	tx, err := ing.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := ing.removeFamily(ctx, tx, uuid, ""); err != nil {
		return err
	}
	return tx.Commit()
}

func (ing *Ingester) removeFamily(ctx context.Context, tx *sql.Tx, uuid, root string) error {
	fam, err := db.LoadFamilies(ctx, tx)
	if err != nil {
		return err
	}
	members := fam.Of(uuid)
	if len(members) == 0 {
		if root == "" {
			return fmt.Errorf("%w: %s", ErrNotIndexed, uuid)
		}
		members = append([]db.FamilyMember{{UUID: uuid}}, fam.Descendants(uuid)...)
	}
	gone := map[string]bool{}
	files := map[string]bool{}
	for _, m := range members {
		gone[m.UUID], files[m.SourceFile] = true, true
	}

	// A session can have more than one tracked file (a copy in another folder), and
	// ingest_state holds their paths.
	rows, err := tx.QueryContext(ctx, `SELECT source_file FROM ingest_state`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var file string
		if err := rows.Scan(&file); err != nil {
			return err
		}
		if src := ing.sourceFor(file); src != nil {
			ids := pathIDs(src, file)
			if gone[ids[0]] || slices.Contains(ids[1:], uuid) {
				files[file] = true
			}
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}

	for id := range gone {
		for _, q := range []string{
			`DELETE FROM tool_calls WHERE message_id IN (SELECT id FROM messages WHERE session_uuid = ?)`,
			`DELETE FROM tool_targets WHERE session_uuid = ?`,
			`DELETE FROM messages WHERE session_uuid = ?`, // messages_fts follows by trigger
			`DELETE FROM session_usage WHERE session_uuid = ?`,
			`DELETE FROM source_conflicts WHERE uuid = ?`,
			`DELETE FROM sessions WHERE uuid = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return err
			}
		}
	}
	for file := range files {
		if _, err := tx.ExecContext(ctx, `DELETE FROM ingest_state WHERE source_file = ?`, file); err != nil {
			return err
		}
	}
	now := time.Now().Unix()
	if root == "" { // asked for by id, even if it was recorded with another before
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO forgotten_sessions(session_uuid, forgotten_at) VALUES (?, ?)`, uuid, now); err != nil {
			return err
		}
		root = uuid
	}
	for _, m := range members {
		if m.Source != model.SourceCodex && m.UUID != uuid {
			continue // see skipForgotten
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO forgotten_sessions(session_uuid, forgotten_at, root_uuid) VALUES (?, ?, ?)`, m.UUID, now, root); err != nil {
			return err
		}
	}
	return nil
}

// Unforget lets the session be indexed again and reports whether it was forgotten. The
// next pass reads it in, if its transcript still exists.
func (ing *Ingester) Unforget(ctx context.Context, uuid string) (bool, error) {
	res, err := ing.db.ExecContext(ctx, `DELETE FROM forgotten_sessions WHERE (session_uuid = ? AND root_uuid = '') OR root_uuid = ?`, uuid, uuid)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

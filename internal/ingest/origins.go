package ingest

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/linhn0617/clio/internal/config"
	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/model"
	"github.com/linhn0617/clio/internal/registry"
)

// originHeadBytes bounds how much of a transcript backfillOrigins reads.
const originHeadBytes = 4 << 20

// BackfillOrigins fills in, for sessions indexed by an earlier version, what ingest now
// records: whether the transcript names the project, and a Codex subagent's parent. It
// reads the start of each transcript once; the files are not indexed again. IngestAll
// does the same but leaves it for a later pass while another process writes, so that a
// search does not wait; a caller that relies on the result has to call this.
func (ing *Ingester) BackfillOrigins(ctx context.Context) error {
	return ing.backfillOrigins(ctx, true)
}

func (ing *Ingester) backfillOrigins(ctx context.Context, wait bool) error {
	projects, _ := config.ClaudeProjectsDir()
	return ing.backfillOriginsAt(ctx, wait, projects)
}

func (ing *Ingester) backfillOriginsAt(ctx context.Context, wait bool, projects string) error {
	type row struct{ uuid, source, file, project string }
	rows, err := ing.db.QueryContext(ctx, `SELECT uuid, COALESCE(source,''), source_file, COALESCE(project_path,'')
		FROM sessions WHERE project_recorded IS NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var todo []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.uuid, &r.source, &r.file, &r.project); err != nil {
			return err
		}
		todo = append(todo, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil || len(todo) == 0 {
		return err
	}

	type origin struct {
		uuid, parent, cwd string
		recorded          bool
	}
	var found []origin
	roots := append(ing.extraRoots(), projects)
	// Built-in adapters are not registered if their root is missing at startup.
	for _, source := range registry.Seed {
		if root, err := source.RootDir(); err == nil {
			roots = append(roots, root)
		}
	}
	unavailable := map[string]bool{}
	for _, r := range todo {
		if err := ctx.Err(); err != nil {
			return err
		}
		o := origin{uuid: r.uuid, recorded: r.source != "" && r.source != model.SourceClaudeCode}
		_, serr := os.Stat(r.file)
		switch {
		case errors.Is(serr, fs.ErrNotExist):
			offline := false
			for _, root := range roots {
				if root == "" || !pathUnder(r.file, root) {
					continue
				}
				if _, ok := unavailable[root]; !ok {
					_, err := os.ReadDir(root)
					unavailable[root] = err != nil
				}
				offline = offline || unavailable[root]
			}
			if offline {
				continue
			}
			if !o.recorded {
				if o.recorded, err = ing.storedCWD(ctx, r.uuid, r.project); err != nil {
					return err
				}
			}
		case o.recorded && r.source != model.SourceCodex:
		default:
			cwd, parent, err := readOrigin(r.file, r.source == model.SourceCodex)
			if err != nil {
				continue // unreadable for now: the next pass tries again
			}
			o.cwd = cwd
			o.recorded = o.recorded || cwd != ""
			if parent != r.uuid {
				o.parent = parent
			}
		}
		found = append(found, o)
	}

	if len(found) == 0 {
		return nil
	}
	conn, err := ing.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if !wait {
		var timeout int
		if err := conn.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&timeout); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `PRAGMA busy_timeout=0`); err != nil {
			return err
		}
		defer conn.ExecContext(context.Background(), fmt.Sprintf(`PRAGMA busy_timeout=%d`, timeout))
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		if !wait && db.IsBusy(err) {
			return nil
		}
		return err
	}
	defer tx.Rollback()
	for _, o := range found {
		res, err := tx.ExecContext(ctx, `UPDATE sessions SET project_recorded = ?, parent_session = COALESCE(NULLIF(parent_session,''), ?),
			project_path = COALESCE(?, project_path)
			WHERE uuid = ? AND project_recorded IS NULL`, o.recorded, nullEmpty(o.parent), nullEmpty(o.cwd), o.uuid)
		if err != nil {
			return err
		}
		if o.parent != "" {
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n != 0 {
				if _, err := ing.skipForgotten(ctx, tx, model.Session{UUID: o.uuid, ParentSession: o.parent, Source: model.SourceCodex}); err != nil {
					return err
				}
			}
		}
	}
	return tx.Commit()
}

// readOrigin returns the first folder a transcript names, or for Codex the parent its
// first line names.
func readOrigin(file string, codex bool) (cwd, parent string, err error) {
	f, err := os.Open(file)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	r := bufio.NewReader(io.LimitReader(f, originHeadBytes))
	for {
		line, err := r.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return "", "", err
		}
		if codex {
			var env codexEnvelope
			var payload codexPayload
			if json.Unmarshal(line, &env) != nil {
				return "", "", io.ErrUnexpectedEOF
			}
			if env.Type == "session_meta" && json.Unmarshal(env.Payload, &payload) == nil {
				return "", payload.subagentParent(), nil
			}
			return "", "", nil
		}
		var ev struct {
			CWD string `json:"cwd"`
		}
		if json.Unmarshal(line, &ev) == nil && ev.CWD != "" {
			return ev.CWD, "", nil
		}
		if err == io.EOF {
			return "", "", nil
		}
	}
}

// storedCWD reports whether an indexed event of the session names the project, for one
// whose transcript is gone.
func (ing *Ingester) storedCWD(ctx context.Context, uuid, project string) (bool, error) {
	rows, err := ing.db.QueryContext(ctx, `SELECT raw_json FROM messages
		WHERE session_uuid = ? AND raw_json LIKE '%"cwd"%' ORDER BY seq LIMIT 20`, uuid)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return false, err
		}
		var ev struct {
			CWD string `json:"cwd"`
		}
		if json.Unmarshal([]byte(raw), &ev) == nil && ev.CWD != "" && ev.CWD == project {
			return true, nil
		}
	}
	return false, rows.Err()
}

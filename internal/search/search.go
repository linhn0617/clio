package search

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/linhn0617/clio/internal/db"
)

// overscan: fetch Limit*overscan rows by bm25 before re-ranking by recency/role, so a
// recency-boosted hit ranked just outside the top-N by bm25 still survives re-ranking.
const overscan = 12

// Search runs a query and returns ranked results. A message must contain every
// term, unless the query uses OR, in which case any term qualifies.
func Search(ctx context.Context, database *db.DB, opt Options) ([]Result, error) {
	if strings.TrimSpace(opt.Query) == "" {
		return nil, fmt.Errorf("empty query")
	}
	if opt.Limit <= 0 {
		opt.Limit = 20
	}

	ts, anyTerm := parseQuery(opt.Query)
	if len(ts) == 0 {
		// Non-empty input that parses to zero terms (e.g. only quote characters)
		// has nothing searchable; return an empty set rather than building
		// malformed SQL with no content predicate.
		return nil, nil
	}
	if anyTerm {
		return searchAny(ctx, database, opt, ts)
	}
	long, short := partitionTerms(ts)

	var (
		rows *sql.Rows
		err  error
	)
	isLike := len(long) == 0
	if !isLike {
		rows, err = hybridQuery(ctx, database, opt, long, short)
	} else {
		rows, err = likeQuery(ctx, database, opt)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []Result
	for rows.Next() {
		var r Result
		var bm float64
		if err := rows.Scan(&r.MessageID, &r.Seq, &r.SessionUUID, &r.ProjectPath, &r.ParentSession, &r.AgentType, &r.Source, &r.Role, &r.TS, &r.Snippet, &bm); err != nil {
			return nil, err
		}
		if isLike {
			// likeQuery emits the raw message content (see its comment); window it
			// here in Go so the snippet is centered on the actual hit instead of
			// always being the first 160 chars (which may not contain the match).
			r.Snippet = windowSnippet(r.Snippet, ts)
		}
		r.Score = adjustedScore(bm, r.Role, r.TS)
		results = append(results, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	sort.SliceStable(results, func(i, j int) bool { return results[i].Score > results[j].Score })
	if len(results) > opt.Limit {
		results = results[:opt.Limit]
	}
	return results, nil
}

// SearchRelaxed is Search with a fallback: when a query of two or more terms
// matches nothing, it is retried matching any term, and relaxed reports that the
// returned results are such partial matches. Callers that set it must say so.
func SearchRelaxed(ctx context.Context, database *db.DB, opt Options) (results []Result, relaxed bool, err error) {
	results, err = Search(ctx, database, opt)
	if err != nil || len(results) > 0 {
		return results, false, err
	}
	ts, anyTerm := parseQuery(opt.Query)
	if anyTerm || len(distinctTerms(ts)) < 2 {
		return results, false, nil
	}
	if opt.Limit <= 0 {
		opt.Limit = 20
	}
	results, err = searchAny(ctx, database, opt, ts)
	return results, len(results) > 0, err
}

// searchAny returns messages containing any of ts, those matching more distinct
// terms first. Among equals, full-term index hits precede short-term-only hits
// (their scores are not comparable, as in Retrieve), then the usual score.
func searchAny(ctx context.Context, database *db.DB, opt Options, ts []string) ([]Result, error) {
	ts = distinctTerms(ts)
	long, short := partitionTerms(ts)

	type hit struct {
		Result
		matched int
		fts     bool
	}
	var hits []hit
	seen := map[int64]bool{}
	scan := func(rows *sql.Rows, err error, fts bool) error {
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			h := hit{fts: fts}
			r := &h.Result
			var bm float64
			if err := rows.Scan(&r.MessageID, &r.Seq, &r.SessionUUID, &r.ProjectPath, &r.ParentSession, &r.AgentType, &r.Source, &r.Role, &r.TS, &r.Snippet, &bm, &h.matched); err != nil {
				return err
			}
			if seen[r.MessageID] {
				continue
			}
			seen[r.MessageID] = true
			if !fts {
				r.Snippet = windowSnippet(r.Snippet, ts)
			}
			r.Score = adjustedScore(bm, r.Role, r.TS)
			hits = append(hits, h)
		}
		return rows.Err()
	}

	// FTS first, so a message found both ways keeps its bm25 score and snippet.
	if len(long) > 0 {
		rows, err := anyFTSResultQuery(ctx, database, opt, long, ts)
		if err := scan(rows, err, true); err != nil {
			return nil, err
		}
	}
	if len(short) > 0 {
		rows, err := anyLikeResultQuery(ctx, database, opt, short, ts)
		if err := scan(rows, err, false); err != nil {
			return nil, err
		}
	}

	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.matched != b.matched {
			return a.matched > b.matched
		}
		if a.fts != b.fts {
			return a.fts
		}
		return a.Score > b.Score
	})
	if len(hits) > opt.Limit {
		hits = hits[:opt.Limit]
	}
	var results []Result
	for _, h := range hits {
		results = append(results, h.Result)
	}
	return results, nil
}

// likeConds builds one substring predicate per term, with its bound patterns.
func likeConds(ts []string) (conds []string, args []any) {
	for _, t := range ts {
		conds = append(conds, `(m.content LIKE ? ESCAPE '\')`)
		args = append(args, "%"+db.EscapeLike(t)+"%")
	}
	return conds, args
}

// anyFTSResultQuery is the any-term FTS match with Search's result columns plus
// the number of terms (long and short) each message contains. Counting happens
// in SQL so the LIMIT keeps the best-covered messages, not just the best bm25.
// debt: the count uses LIKE, which folds ASCII case only, so an accented or
// Greek term in another case ranks as unmatched; revisit if such queries matter.
func anyFTSResultQuery(ctx context.Context, database *db.DB, opt Options, long, all []string) (*sql.Rows, error) {
	filt, fargs := commonFilters(opt)
	conds, args := likeConds(all)
	q := `SELECT m.id, m.seq, m.session_uuid, COALESCE(s.project_path,''), COALESCE(s.parent_session,''), COALESCE(s.agent_type,''), COALESCE(s.source,'claude-code'), m.role, COALESCE(m.ts,0),
		snippet(messages_fts,0,'[',']','…',64), bm25(messages_fts), (` + strings.Join(conds, " + ") + `) AS matched
		FROM messages_fts
		JOIN messages m ON m.id = messages_fts.rowid
		LEFT JOIN sessions s ON s.uuid = m.session_uuid
		WHERE messages_fts MATCH ?` + filt + `
		ORDER BY matched DESC, bm25(messages_fts) LIMIT ?`
	args = append(args, buildAnyMatchQuery(long))
	args = append(args, fargs...)
	args = append(args, opt.Limit*overscan)
	return database.QueryContext(ctx, q, args...)
}

// anyLikeResultQuery finds messages containing any short term, which the trigram
// index cannot match. Like likeQuery it returns raw content to be windowed.
func anyLikeResultQuery(ctx context.Context, database *db.DB, opt Options, short, all []string) (*sql.Rows, error) {
	filt, fargs := commonFilters(opt)
	conds, args := likeConds(all)
	shortConds, shortArgs := likeConds(short)
	q := `SELECT m.id, m.seq, m.session_uuid, COALESCE(s.project_path,''), COALESCE(s.parent_session,''), COALESCE(s.agent_type,''), COALESCE(s.source,'claude-code'), m.role, COALESCE(m.ts,0),
		m.content, 0.0, (` + strings.Join(conds, " + ") + `) AS matched
		FROM messages m
		LEFT JOIN sessions s ON s.uuid = m.session_uuid
		WHERE (` + strings.Join(shortConds, " OR ") + `)` + filt + `
		ORDER BY matched DESC, m.ts DESC LIMIT ?`
	args = append(args, shortArgs...)
	args = append(args, fargs...)
	args = append(args, opt.Limit*overscan)
	return database.QueryContext(ctx, q, args...)
}

func roleFilter(opt Options) (string, []any) {
	if opt.Role != "" {
		return " AND m.role = ?", []any{opt.Role}
	}
	if !opt.IncludeToolOutput {
		return " AND m.role IN ('user','assistant')", nil
	}
	return "", nil
}

func commonFilters(opt Options) (string, []any) {
	var sb strings.Builder
	var args []any
	if rf, ra := roleFilter(opt); rf != "" {
		sb.WriteString(rf)
		args = append(args, ra...)
	}
	if opt.Since > 0 {
		sb.WriteString(" AND m.ts >= ?")
		args = append(args, opt.Since)
	}
	if opt.ProjectPrefix != "" {
		sb.WriteString(` AND s.project_path LIKE ? ESCAPE '\'`)
		args = append(args, db.EscapeLike(opt.ProjectPrefix)+"%")
	}
	if opt.Touched != "" {
		sb.WriteString(` AND m.session_uuid IN (SELECT session_uuid FROM tool_targets WHERE kind='file' AND value LIKE ? ESCAPE '\')`)
		args = append(args, db.EscapeLike(opt.Touched)+"%")
	}
	if opt.Tool != "" {
		sb.WriteString(` AND m.session_uuid IN (SELECT session_uuid FROM tool_targets WHERE kind='tool' AND value = ?)`)
		args = append(args, opt.Tool)
	}
	if opt.Ran != "" {
		sb.WriteString(` AND m.session_uuid IN (SELECT session_uuid FROM tool_targets WHERE kind='command' AND value LIKE ? ESCAPE '\')`)
		args = append(args, "%"+db.EscapeLike(opt.Ran)+"%")
	}
	if clause, cargs := db.SourceFilter("s.source", opt.Source); clause != "" {
		sb.WriteString(clause)
		args = append(args, cargs...)
	}
	return sb.String(), args
}

// hybridQuery uses FTS MATCH for long terms and adds per-short-term LIKE filters.
func hybridQuery(ctx context.Context, database *db.DB, opt Options, long, short []string) (*sql.Rows, error) {
	filt, fargs := commonFilters(opt)

	// Build short-term LIKE clauses.
	var shortClauses strings.Builder
	var shortArgs []any
	for _, t := range short {
		shortClauses.WriteString(` AND m.content LIKE ? ESCAPE '\'`)
		shortArgs = append(shortArgs, "%"+db.EscapeLike(t)+"%")
	}

	matchExpr := buildMatchQuery(long)
	// messages_fts tokenizes as trigram, so a "token" here is ~1 char, not a word;
	// 10 (the old value) yields ~12 chars of snippet — a mid-word fragment with no
	// usable context. 64 is SQLite's hard max for snippet()'s token-count argument
	// and is enough to recover a readable window around the match.
	q := `SELECT m.id, m.seq, m.session_uuid, COALESCE(s.project_path,''), COALESCE(s.parent_session,''), COALESCE(s.agent_type,''), COALESCE(s.source,'claude-code'), m.role, COALESCE(m.ts,0),
		snippet(messages_fts,0,'[',']','…',64), bm25(messages_fts)
		FROM messages_fts
		JOIN messages m ON m.id = messages_fts.rowid
		LEFT JOIN sessions s ON s.uuid = m.session_uuid
		WHERE messages_fts MATCH ?` + shortClauses.String() + filt + `
		ORDER BY bm25(messages_fts) LIMIT ?`

	args := []any{matchExpr}
	args = append(args, shortArgs...)
	args = append(args, fargs...)
	args = append(args, opt.Limit*overscan)
	return database.QueryContext(ctx, q, args...)
}

func likeQuery(ctx context.Context, database *db.DB, opt Options) (*sql.Rows, error) {
	filt, fargs := commonFilters(opt)
	var conds []string
	var args []any
	for _, t := range terms(opt.Query) {
		conds = append(conds, `m.content LIKE ? ESCAPE '\'`)
		args = append(args, "%"+db.EscapeLike(t)+"%")
	}
	where := strings.Join(conds, " AND ")
	// LIKE has no bm25; emit the full content as the "snippet" column (0 score) and
	// let Search window it around the actual hit via windowSnippet — a plain
	// substr(1,160) here would silently return a snippet that may not even contain
	// the matched term if it occurs past the 160th char.
	q := `SELECT m.id, m.seq, m.session_uuid, COALESCE(s.project_path,''), COALESCE(s.parent_session,''), COALESCE(s.agent_type,''), COALESCE(s.source,'claude-code'), m.role, COALESCE(m.ts,0),
		m.content, 0.0
		FROM messages m
		LEFT JOIN sessions s ON s.uuid = m.session_uuid
		WHERE ` + where + filt + `
		ORDER BY m.ts DESC LIMIT ?`
	args = append(args, fargs...)
	args = append(args, opt.Limit*overscan)
	return database.QueryContext(ctx, q, args...)
}

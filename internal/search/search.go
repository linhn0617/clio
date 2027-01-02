package search

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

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
		results, _, err := searchAny(ctx, database, opt, ts)
		return results, err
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

	now := time.Now()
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
		r.Score = adjustedScore(bm, r.Role, r.TS, now)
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

// SearchRelaxed is Search with fallbacks. When a query of two or more terms matches
// nothing, it is retried matching any term; when that finds nothing either, its
// Chinese is split (see chinesePieces) and any piece matches. relaxed reports that
// the returned results are such partial matches. capped reports that an any-term scan
// (a fallback, or an OR query) left older messages unread for short terms, even
// when it found nothing. Callers that set either must say so.
func SearchRelaxed(ctx context.Context, database *db.DB, opt Options) (results []Result, relaxed, capped bool, err error) {
	if opt.Limit <= 0 {
		opt.Limit = 20
	}
	ts, anyTerm := parseQuery(opt.Query)
	if anyTerm && len(ts) > 0 {
		results, capped, err = searchAny(ctx, database, opt, ts)
		return results, false, capped, err
	}
	results, err = Search(ctx, database, opt)
	if err != nil || len(results) > 0 {
		return results, false, false, err
	}
	if len(distinctTerms(ts)) >= 2 {
		results, capped, err = fallbackSearch(ctx, database, opt, ts)
	}
	if err == nil && len(results) == 0 {
		var c bool
		switch pieces := chinesePieces(opt.Query); {
		case slices.Equal(pieces, distinctTerms(ts)):
			// Nothing was split, so this search has already been made.
		case len(pieces) == 1:
			// Unlike the any-term path, Search finds a short term in old messages too.
			opt.Query = `"` + pieces[0] + `"`
			results, err = Search(ctx, database, opt)
		case len(pieces) > 1:
			results, c, err = fallbackSearch(ctx, database, opt, pieces)
		}
		capped = capped || c
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, false, err
		}
		// The strict answer (nothing) is still correct, so keep it.
		slog.Warn("search: any-term fallback failed; returning no results", "err", err)
		return nil, false, false, nil
	}
	return results, len(results) > 0, capped, nil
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
		snippet(messages_fts,0,?,?,'…',64), bm25(messages_fts)
		FROM messages_fts
		JOIN messages m ON m.id = messages_fts.rowid
		LEFT JOIN sessions s ON s.uuid = m.session_uuid
		WHERE messages_fts MATCH ?` + shortClauses.String() + filt + `
		ORDER BY bm25(messages_fts) LIMIT ?`

	open, end := opt.hitMarks()
	args := []any{open, end, matchExpr}
	args = append(args, shortArgs...)
	args = append(args, fargs...)
	args = append(args, opt.Limit*overscan)
	return database.QueryContext(ctx, q, args...)
}

func likeQuery(ctx context.Context, database *db.DB, opt Options) (*sql.Rows, error) {
	filt, fargs := commonFilters(opt)
	var conds []string
	var args []any
	from := "messages m"
	few, err := smallSet(ctx, database, opt)
	if err != nil {
		return nil, err
	}
	if few != nil {
		// CROSS JOIN keeps this order: read the few messages that pass, and no others.
		from = `(` + few.query + `) few CROSS JOIN messages m ON m.id = few.id`
		args = append(args, few.args...)
	} else {
		plan, word, err := planShort(ctx, database, opt, terms(opt.Query), opt.Limit*overscan)
		if err != nil {
			return nil, err
		}
		include, iargs, exclude, eargs := filterIDSets(opt)
		switch {
		case plan == lookUp || plan == walkNewest:
			if plan == lookUp {
				ids, idargs := shortWordIDs(word)
				conds = append(conds, `+m.id IN (`+ids+`)`)
				args = append(args, idargs...)
			}
			// Walk the messages newest first and read only those in every id list. The
			// filters are lists too, so a message that fails one is not read either.
			from += " INDEXED BY idx_messages_ts"
			if include != "" {
				conds = append(conds, `+m.id IN (`+include+`)`)
				args = append(args, iargs...)
			}
			if exclude != "" {
				conds = append(conds, `+m.id NOT IN (`+exclude+`)`)
				args = append(args, eargs...)
			}
		case plan == readPassing && include != "":
			// All of them have to be read, which is faster in the order they are stored than
			// from the newest on. INTERSECT and EXCEPT give the ids in that order.
			if exclude != "" {
				include += ` EXCEPT ` + exclude
			}
			from = `(` + include + `) passing CROSS JOIN messages m ON m.id = passing.id`
			args = append(append(args, iargs...), eargs...)
		}
	}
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
		FROM ` + from + `
		LEFT JOIN sessions s ON s.uuid = m.session_uuid
		WHERE ` + where + filt + `
		ORDER BY m.ts DESC, m.id DESC LIMIT ?`
	args = append(args, fargs...)
	args = append(args, opt.Limit*overscan)
	return database.QueryContext(ctx, q, args...)
}

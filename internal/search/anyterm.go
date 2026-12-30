package search

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/linhn0617/clio/internal/db"
)

// Any-term queries keep at most this many terms per tier, in order of
// appearance, so a long paste can't over-deepen the FTS OR (SQLite's limit is
// 1000) or over-widen the per-row LIKE. ask shares these caps.
const (
	MaxLongTerms  = 48 // >=3 runes, matched through the FTS index
	MaxShortTerms = 16 // <3 runes, matched by LIKE
)

// The any-term path reads message text only for bounded candidate sets: reading
// every message holding a common word takes many seconds on a multi-gigabyte
// index.
const (
	// anyCandidates is how many index hits are fetched and scored, chosen by
	// number of long terms matched (exact, from the index alone), then bm25.
	// debt: short terms are counted only within these, so among more than
	// anyCandidates hits with equal long-term coverage, one that also holds a
	// short term can be missed.
	anyCandidates = 1000

	// maxCandidates caps each candidate list for a large --limit. The ids of both
	// lists are bound as variables in one statement, and SQLite takes 32766.
	// debt: a --limit above maxCandidates/overscan ranks no more candidates than
	// this; page with --since if anyone needs that many any-term hits.
	maxCandidates = 15000
)

// candidateCount is how many candidates one list keeps for a query's limit.
func candidateCount(limit, floor int) int {
	return min(max(floor, limit*overscan), maxCandidates)
}

// recentShortScan is how many of the newest messages passing the filters are
// scanned for short terms. Tests lower it.
// debt: an older message matching only short terms is not found by the any-term
// path, while strict search covers them all; shortWordIDs could look them up here
// too. Callers are only told that the
// cap was hit, and the TUI is not told at all.
var recentShortScan = 5000

// fallbackSearch is SearchRelaxed's retry; tests replace it to make it fail.
var fallbackSearch = searchAny

// capTerms applies the per-tier caps.
func capTerms(ts []string) (long, short []string) {
	long, short = partitionTerms(ts)
	return long[:min(len(long), MaxLongTerms)], short[:min(len(short), MaxShortTerms)]
}

// searchAny returns messages containing any of ts, those matching more distinct
// terms first. Among equals, full-term index hits precede short-term-only hits
// (their scores are not comparable, as in Retrieve), then the usual score.
// capped reports that older messages passing the filters were left unscanned for
// short terms, so the results may be incomplete.
func searchAny(ctx context.Context, database *db.DB, opt Options, ts []string) (results []Result, capped bool, err error) {
	long, short := capTerms(distinctTerms(ts))
	ts = append(append([]string(nil), long...), short...)

	bm25s := map[int64]float64{} // index hits
	var ids []any
	if len(long) > 0 {
		cands, err := anyFTSCandidates(ctx, database, opt, long)
		if err != nil {
			return nil, false, err
		}
		for _, c := range cands {
			bm25s[c.id] = c.bm25
			ids = append(ids, c.id)
		}
	}
	if len(short) > 0 {
		q, args := anyShortCandidates(opt, short, ts)
		err := eachRow(ctx, database, q, args, func(rows *sql.Rows) error {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			// A message found both ways keeps its bm25 score and snippet.
			if _, ok := bm25s[id]; !ok {
				ids = append(ids, id)
			}
			return nil
		})
		if err != nil {
			return nil, false, err
		}
		q, args = olderThanShortScan(opt)
		err = eachRow(ctx, database, q, args, func(*sql.Rows) error {
			capped = true
			return nil
		})
		if err != nil {
			return nil, false, err
		}
	}
	if len(ids) == 0 {
		return nil, capped, nil
	}

	type hit struct {
		Result
		matched int
		fts     bool
	}
	var hits []hit
	now := time.Now()
	// debt: the count uses LIKE, which folds ASCII case only, so an accented or
	// Greek term in another case ranks as unmatched; revisit if such queries matter.
	conds, args := likeConds(ts)
	args = append(args, ids...)
	filt, fargs := commonFilters(opt)
	args = append(args, fargs...)
	q := `SELECT m.id, m.seq, m.session_uuid, COALESCE(s.project_path,''), COALESCE(s.parent_session,''), COALESCE(s.agent_type,''), COALESCE(s.source,'claude-code'), m.role, COALESCE(m.ts,0),
		(` + strings.Join(conds, " + ") + `)
		FROM messages m
		LEFT JOIN sessions s ON s.uuid = m.session_uuid
		WHERE m.id IN (` + placeholders(len(ids)) + `)` + filt
	err = eachRow(ctx, database, q, args, func(rows *sql.Rows) error {
		var h hit
		r := &h.Result
		if err := rows.Scan(&r.MessageID, &r.Seq, &r.SessionUUID, &r.ProjectPath, &r.ParentSession, &r.AgentType, &r.Source, &r.Role, &r.TS, &h.matched); err != nil {
			return err
		}
		var bm float64
		bm, h.fts = bm25s[r.MessageID]
		r.Score = adjustedScore(bm, r.Role, r.TS, now)
		hits = append(hits, h)
		return nil
	})
	if err != nil {
		return nil, false, err
	}

	sort.Slice(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.matched != b.matched {
			return a.matched > b.matched
		}
		if a.fts != b.fts {
			return a.fts
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return a.MessageID > b.MessageID
	})
	hits = hits[:min(len(hits), opt.Limit)]

	// Snippets are built only for the hits that are returned.
	var ftsIDs, likeIDs []any
	for _, h := range hits {
		results = append(results, h.Result)
		if h.fts {
			ftsIDs = append(ftsIDs, h.MessageID)
		} else {
			likeIDs = append(likeIDs, h.MessageID)
		}
	}
	snippets := map[int64]string{}
	addSnippets := func(q string, args []any, window bool) error {
		return eachRow(ctx, database, q, args, func(rows *sql.Rows) error {
			var id int64
			var text string
			if err := rows.Scan(&id, &text); err != nil {
				return err
			}
			if window {
				text = windowSnippet(text, ts)
			}
			snippets[id] = text
			return nil
		})
	}
	if len(ftsIDs) > 0 {
		open, end := opt.hitMarks()
		// The + keeps FTS5 from re-running the MATCH once per id.
		q := `SELECT rowid, snippet(messages_fts,0,?,?,'…',64) FROM messages_fts
			WHERE messages_fts MATCH ? AND +rowid IN (` + placeholders(len(ftsIDs)) + `)`
		if err := addSnippets(q, slices.Concat([]any{open, end, buildAnyMatchQuery(long)}, ftsIDs), false); err != nil {
			return nil, false, err
		}
	}
	if len(likeIDs) > 0 {
		q := `SELECT id, content FROM messages WHERE id IN (` + placeholders(len(likeIDs)) + `)`
		if err := addSnippets(q, likeIDs, true); err != nil {
			return nil, false, err
		}
	}
	for i := range results {
		results[i].Snippet = snippets[results[i].MessageID]
	}
	return results, capped, nil
}

type ftsCandidate struct {
	id      int64
	bm25    float64
	covered int // distinct long terms matched
}

// anyFTSCandidates returns the index hits that pass the filters, keeping those
// matching the most terms, then the best bm25.
func anyFTSCandidates(ctx context.Context, database *db.DB, opt Options, long []string) ([]ftsCandidate, error) {
	// Which messages hold two or more of the terms; the rest hold one. bm25 alone
	// won't do: it ranks a long message with every term below short ones with one
	// common term. Unfiltered, since it is only looked up for filtered hits.
	covered := map[int64]int{}
	if len(long) > 1 {
		parts := make([]string, len(long))
		args := make([]any, len(long))
		for i, phrase := range quotedTerms(long) {
			parts[i] = `SELECT rowid AS id FROM messages_fts WHERE messages_fts MATCH ?`
			args[i] = phrase
		}
		q := `SELECT id, count(*) FROM (` + strings.Join(parts, " UNION ALL ") + `) GROUP BY id HAVING count(*) > 1`
		err := eachRow(ctx, database, q, args, func(rows *sql.Rows) error {
			var id int64
			var n int
			if err := rows.Scan(&id, &n); err != nil {
				return err
			}
			covered[id] = n
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	include, iargs, exclude, eargs := filterIDSets(opt)
	q := `SELECT rowid, bm25(messages_fts) FROM messages_fts WHERE messages_fts MATCH ?`
	args := []any{buildAnyMatchQuery(long)}
	// The + makes these plain membership tests; without it FTS5 would be driven
	// by the id list, one MATCH per id.
	if include != "" {
		q += ` AND +rowid IN (` + include + `)`
		args = append(args, iargs...)
	}
	if exclude != "" {
		q += ` AND +rowid NOT IN (` + exclude + `)`
		args = append(args, eargs...)
	}
	var out []ftsCandidate
	err := eachRow(ctx, database, q, args, func(rows *sql.Rows) error {
		c := ftsCandidate{covered: 1}
		if err := rows.Scan(&c.id, &c.bm25); err != nil {
			return err
		}
		if n, ok := covered[c.id]; ok {
			c.covered = n
		}
		out = append(out, c)
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b ftsCandidate) int {
		return cmp.Or(cmp.Compare(b.covered, a.covered), cmp.Compare(a.bm25, b.bm25), cmp.Compare(b.id, a.id))
	})
	return out[:min(len(out), candidateCount(opt.Limit, anyCandidates))], nil
}

// newestFirst selects the ids passing the filters, newest timestamp first and
// untimestamped messages last. Write order (id) is not time order: a full reindex
// inserts file by file in path order.
func newestFirst(opt Options) (string, []any) {
	include, iargs, exclude, eargs := filterIDSets(opt)
	// Walking idx_messages_ts yields the order without a sort and stops at the
	// limit; the + keeps the id lists as mere membership tests.
	q := `SELECT id FROM messages INDEXED BY idx_messages_ts`
	var conds []string
	var args []any
	if include != "" {
		conds = append(conds, `+id IN (`+include+`)`)
		args = append(args, iargs...)
	}
	if exclude != "" {
		conds = append(conds, `+id NOT IN (`+exclude+`)`)
		args = append(args, eargs...)
	}
	if len(conds) > 0 {
		q += ` WHERE ` + strings.Join(conds, " AND ")
	}
	return q + ` ORDER BY ts DESC, id DESC`, args
}

// olderThanShortScan returns a row only if the filters pass more messages than
// the short-term scan reads.
func olderThanShortScan(opt Options) (string, []any) {
	q, args := newestFirst(opt)
	return q + ` LIMIT 1 OFFSET ?`, append(args, recentShortScan)
}

// anyShortCandidates selects, among the newest messages passing the filters,
// those containing any short term, best covered first.
func anyShortCandidates(opt Options, short, all []string) (string, []any) {
	recent, args := newestFirst(opt)
	recent += ` LIMIT ?`
	args = append(args, recentShortScan)

	shortConds, shortArgs := likeConds(short)
	conds, cargs := likeConds(all)
	q := `SELECT m.id FROM messages m
		WHERE m.id IN (` + recent + `) AND (` + strings.Join(shortConds, " OR ") + `)
		ORDER BY (` + strings.Join(conds, " + ") + `) DESC, m.ts DESC LIMIT ?`
	args = append(args, shortArgs...)
	args = append(args, cargs...)
	return q, append(args, candidateCount(opt.Limit, 0))
}

// idSet is one filter as a subquery of the ids of the messages that pass it.
type idSet struct {
	query string
	args  []any
	// places, for a filter on activity, selects the recorded calls that match, of which
	// every one belongs to a message that passes. Counting a few of them is quick, while
	// query has to read them all before its first id.
	places string
}

// idSets expresses opt's filters other than source as id sets, the one on role first if
// there is one. Each names the index that holds all it needs: left to itself, SQLite reads
// the whole messages table for a set it is to intersect with another, as that gives the
// ids in order.
func idSets(opt Options) []idSet {
	var sets []idSet
	add := func(index, where string, args ...any) {
		sets = append(sets, idSet{query: `SELECT id FROM messages INDEXED BY ` + index + ` WHERE ` + where, args: args})
	}
	activity := func(where string, arg any) {
		add("idx_messages_session_seq", `session_uuid IN (SELECT session_uuid FROM tool_targets WHERE `+where+`)`, arg)
		sets[len(sets)-1].places = `SELECT 1 FROM tool_targets WHERE ` + where
	}
	if opt.Role != "" {
		add("idx_messages_role", `role = ?`, opt.Role)
	} else if !opt.IncludeToolOutput {
		add("idx_messages_role", `role IN ('user','assistant')`)
	}
	if opt.Since > 0 {
		add("idx_messages_ts", `ts >= ?`, opt.Since)
	}
	if opt.ProjectPrefix != "" {
		add("idx_messages_session_seq", `session_uuid IN (SELECT uuid FROM sessions WHERE project_path LIKE ? ESCAPE '\')`, db.EscapeLike(opt.ProjectPrefix)+"%")
	}
	if opt.Touched != "" {
		activity(`kind='file' AND value LIKE ? ESCAPE '\'`, db.EscapeLike(opt.Touched)+"%")
	}
	if opt.Tool != "" {
		activity(`kind='tool' AND value = ?`, opt.Tool)
	}
	if opt.Ran != "" {
		activity(`kind='command' AND value LIKE ? ESCAPE '\'`, "%"+db.EscapeLike(opt.Ran)+"%")
	}
	return sets
}

// filterIDSets joins opt's filters into subqueries of message ids, each answerable from
// indexes, so rows that fail a filter are never read from the messages table. include is
// the ids that pass ("" = no restriction), exclude those the source filter rejects.
// commonFilters remains the authoritative check on whatever is then fetched.
func filterIDSets(opt Options) (include string, iargs []any, exclude string, eargs []any) {
	var sets []string
	for _, set := range idSets(opt) {
		sets = append(sets, set.query)
		iargs = append(iargs, set.args...)
	}
	if clause, args := db.SourceFilter("source", opt.Source); clause != "" {
		exclude = `SELECT id FROM messages WHERE session_uuid IN (SELECT uuid FROM sessions WHERE NOT (1` + clause + `))`
		eargs = args
	}
	return strings.Join(sets, " INTERSECT "), iargs, exclude, eargs
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func eachRow(ctx context.Context, database *db.DB, q string, args []any, f func(*sql.Rows) error) error {
	rows, err := database.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := f(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// likeConds builds one substring predicate per term, with its bound patterns.
func likeConds(ts []string) (conds []string, args []any) {
	for _, t := range ts {
		conds = append(conds, `(m.content LIKE ? ESCAPE '\')`)
		args = append(args, "%"+db.EscapeLike(t)+"%")
	}
	return conds, args
}

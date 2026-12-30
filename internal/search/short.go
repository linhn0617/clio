package search

import (
	"context"
	"unicode"

	"github.com/linhn0617/clio/internal/db"
)

// shortWordIndex reports whether short words can be looked up. Until db.FillTails is done
// they cannot: reading the messages it has left by id takes longer than reading them all in
// the order they are stored. A database opened read-only while an older clio serves it does
// not have the tables.
func shortWordIndex(ctx context.Context, database *db.DB) (bool, error) {
	var n int
	if err := database.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master
		WHERE name IN ('message_terms', 'message_tails', 'message_tails_state')`).Scan(&n); err != nil || n < 3 {
		return false, err
	}
	var missing int64
	err := database.QueryRowContext(ctx, `SELECT missing_through FROM message_tails_state`).Scan(&missing)
	return missing == 0, err
}

// maxPerMessage is how many times a word may occur, for each message in the index, and
// still be looked up. The whole list of places has to be read before the first result, so
// for a word as common as "a" it takes longer than reading messages from the newest until
// there are enough. Tests change it.
var maxPerMessage = 1

// fewEnough is a number of places that is not worth finding a rarer word for.
const fewEnough = 1000

// fewMessages is a number of messages that is quicker to read than a word's places in the
// whole index. Tests change it.
var fewMessages = 2000

// smallSet returns a filter of opt that leaves at most fewMessages messages, or nil. The
// role is not asked: every role has many.
func smallSet(ctx context.Context, database *db.DB, opt Options) (*idSet, error) {
	few := func(query string, args []any) (bool, error) {
		var n int
		err := database.QueryRowContext(ctx, `SELECT count(*) FROM (`+query+` LIMIT ?)`,
			append(append([]any(nil), args...), fewMessages+1)...).Scan(&n)
		return n <= fewMessages, err
	}
	for _, set := range idSets(Options{Since: opt.Since, ProjectPrefix: opt.ProjectPrefix, Touched: opt.Touched,
		Tool: opt.Tool, Ran: opt.Ran, IncludeToolOutput: true}) {
		if set.places != "" {
			if ok, err := few(set.places, set.args); err != nil {
				return nil, err
			} else if !ok {
				continue
			}
		}
		if ok, err := few(set.query, set.args); err != nil {
			return nil, err
		} else if ok {
			return &set, nil
		}
	}
	return nil, nil
}

// wordToLookUp returns the short word of the query that is worth looking up: the one with
// the fewest places or the first with few enough, or "" for none. One is enough: the text
// is compared with the others for the messages that have it, which takes less than listing
// their places too. common says that there is none because every word is very common.
func wordToLookUp(ctx context.Context, database *db.DB, words []string) (word string, common bool, err error) {
	indexed, err := shortWordIndex(ctx, database)
	if err != nil || !indexed {
		return "", false, err
	}
	var messages int
	if err := database.QueryRowContext(ctx, `SELECT count(*) FROM message_tails`).Scan(&messages); err != nil {
		return "", false, err
	}
	tooMany := messages*maxPerMessage + 1
	fewest := tooMany
	common = true
	for _, t := range words {
		if !canLookUp(t) {
			common = false
			continue
		}
		from, to := trigramRange(t)
		var n int
		if err := database.QueryRowContext(ctx, `SELECT count(*) FROM
			(SELECT 1 FROM message_terms WHERE term >= ? AND term <= ? LIMIT ?)`, from, to, fewest).Scan(&n); err != nil {
			return "", false, err
		}
		if n < fewest {
			word, fewest = t, n
		}
		if fewest <= fewEnough {
			break
		}
	}
	return word, common && fewest == tooMany, nil
}

// canLookUp reports whether the index stores every character of t the way LIKE compares it.
func canLookUp(t string) bool {
	for _, r := range t {
		// The index folds the case of all letters and LIKE that of ASCII ones only. How
		// SQLite folds the others is not worth repeating here. It also stores U+FFFE,
		// U+FFFF and invalid bytes as U+FFFD.
		if r > unicode.MaxASCII && unicode.SimpleFold(r) != r || r >= unicode.ReplacementChar && r <= 0xFFFF {
			return false
		}
	}
	return true
}

// trigramRange encloses the trigrams that start with t. No character starts with the byte
// 0xFF, and SQLite reads some invalid text as characters above the last valid one.
func trigramRange(t string) (from, to string) {
	from = asciiLower(t)
	return from, from + "\xff"
}

// shortWordIDs selects the ids of every message that can contain t, a word that canLookUp
// and has one or two characters, without reading the messages (see migration 0021). It
// selects some that do not contain it, so the caller still has to compare the text.
func shortWordIDs(t string) (query string, args []any) {
	from, to := trigramRange(t)
	return `SELECT doc FROM message_terms WHERE term >= ? AND term <= ?
		UNION ALL SELECT id FROM message_tails WHERE tail LIKE ? ESCAPE '\'`,
		[]any{from, to, "%" + db.EscapeLike(t) + "%"}
}

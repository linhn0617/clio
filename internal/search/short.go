package search

import (
	"context"
	"unicode"

	"github.com/linhn0617/clio/internal/db"
	"github.com/linhn0617/clio/internal/registry"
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
// there are enough. Tests lower it.
var maxPerMessage = 8

// fewEnough is a number of places that is not worth finding a rarer word for.
const fewEnough = 1000

// wordToLookUp returns the short word of the query that is worth looking up: the one with
// the fewest places or the first with few enough, or "" for none. One is enough: the text
// is compared with the others for the messages that have it, which takes less than listing
// their places too.
func wordToLookUp(ctx context.Context, database *db.DB, opt Options, words []string) (string, error) {
	// debt: these filters can leave so few messages that reading them is faster than
	// listing a word's places in the whole index. Such a search is as slow as before.
	if opt.Since > 0 || opt.ProjectPrefix != "" || opt.Role != "" || opt.Touched != "" || opt.Tool != "" || opt.Ran != "" ||
		opt.Source != "" && opt.Source != registry.DefaultSource() && opt.Source != registry.All {
		return "", nil
	}
	indexed, err := shortWordIndex(ctx, database)
	if err != nil || !indexed {
		return "", err
	}
	var messages int
	if err := database.QueryRowContext(ctx, `SELECT count(*) FROM message_tails`).Scan(&messages); err != nil {
		return "", err
	}
	best, fewest := "", messages*maxPerMessage+1
	for _, t := range words {
		if !canLookUp(t) {
			continue
		}
		from, to := trigramRange(t)
		var n int
		if err := database.QueryRowContext(ctx, `SELECT count(*) FROM
			(SELECT 1 FROM message_terms WHERE term >= ? AND term <= ? LIMIT ?)`, from, to, fewest).Scan(&n); err != nil {
			return "", err
		}
		if n < fewest {
			best, fewest = t, n
		}
		if fewest <= fewEnough {
			break
		}
	}
	return best, nil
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

package db

import (
	"context"
	"time"
)

// tailsStep is how many messages one FillTails step reads. A step holds the write lock,
// for a fraction of a second; other writers wait up to their busy_timeout.
const tailsStep = 1000

// FillTails records the ends of the messages indexed before message_tails existed, newest
// first, until all are done, budget runs out or ctx is cancelled. It rests between steps,
// and what is done stays done, so a later call goes on from there. budget <= 0 means no
// limit.
func (d *DB) FillTails(ctx context.Context, budget, rest time.Duration) error {
	start := time.Now()
	for {
		left, err := d.fillTailsStep(ctx)
		if err != nil {
			return err
		}
		if left == 0 || budget > 0 && time.Since(start) >= budget {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(rest):
		}
	}
}

// fillTailsStep does one step and returns the id up to which ends are still missing.
func (d *DB) fillTailsStep(ctx context.Context) (left int64, err error) {
	const missing = `SELECT missing_through FROM message_tails_state WHERE id = 1`
	if err := d.QueryRowContext(ctx, missing).Scan(&left); err != nil || left == 0 {
		return left, err
	}
	tx, err := d.BeginTx(ctx, nil) // IMMEDIATE: another process may be filling too
	if err != nil {
		return left, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, missing).Scan(&left); err != nil || left == 0 {
		return left, err
	}
	// The next step starts below the last message of this one: ids can have wide gaps.
	var next int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MIN(id), 1) - 1 FROM
		(SELECT id FROM messages NOT INDEXED WHERE id <= ? ORDER BY id DESC LIMIT ?)`, left, tailsStep).Scan(&next); err != nil {
		return left, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO message_tails(id, tail)
		SELECT id, substr(content, -2) FROM messages NOT INDEXED WHERE id > ? AND id <= ?`, next, left); err != nil {
		return left, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE message_tails_state SET missing_through = ? WHERE id = 1`, next); err != nil {
		return left, err
	}
	return next, tx.Commit()
}

package search

import (
	"context"
	"testing"
	"time"
)

// BenchmarkSearchAnyTerm runs the any-term path over 60k messages in which the
// query words are very common and most rows are (large) tool output.
func BenchmarkSearchAnyTerm(b *testing.B) {
	d := testDB(b)
	if _, err := d.Exec(`INSERT INTO sessions(uuid, project_path, source_file, turn_count) VALUES ('s1','/p','s1.jsonl',0)`); err != nil {
		b.Fatal(err)
	}
	if _, err := d.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 60000)
		INSERT INTO messages(session_uuid, seq, ts, role, content, raw_json)
		SELECT 's1', i, ?, CASE WHEN i % 8 = 0 THEN 'user' ELSE 'tool' END,
			'how to fix the error in go ' || i || ' ' || replace(hex(zeroblob(600)), '00', 'ab '), '{}' FROM n`,
		time.Now().Unix()); err != nil {
		b.Fatal(err)
	}
	for name, q := range map[string]string{"long": "how to fix the zzzznotexist", "mixed": "the error is in go to id zzzznotexist"} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				res, relaxed, _, err := SearchRelaxed(context.Background(), d, Options{Query: q})
				if err != nil || !relaxed || len(res) == 0 {
					b.Fatalf("relaxed=%v n=%d err=%v", relaxed, len(res), err)
				}
			}
		})
	}
}

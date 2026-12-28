package db

import "fmt"

// UsageVersion is the Claude usage algorithm this build writes to
// session_usage.usage_version (migration 0019).
const UsageVersion = 2

// OutdatedUsageSQL is a condition that holds for a session_usage row (table or
// alias name) an older Claude usage algorithm computed, whose totals may be
// overstated. Codex and Antigravity rows never match. A database without the
// column, read before any writer migrated it, holds only old Claude rows. Call
// it before opening rows: it queries the database.
func (d *DB) OutdatedUsageSQL(alias string) string {
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM pragma_table_info('session_usage') WHERE name = 'usage_version'`).Scan(&n); err == nil && n == 0 {
		return "(" + alias + ".source = 'claude-code')"
	}
	return fmt.Sprintf("(%s.source = 'claude-code' AND %s.usage_version < %d)", alias, alias, UsageVersion)
}

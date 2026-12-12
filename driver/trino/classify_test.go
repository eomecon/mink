package trino

import (
	"testing"

	"github.com/eomecon/mink"
)

// TestStatementClassification documents how the core's keyword heuristic reads
// Trino statements. The driver keeps QueryOnly false: Trino is SQL, so SELECT
// and SHOW must produce rows while INSERT and CREATE report a count.
//
// The known miss is DENY, a Trino-specific write whose keyword is not in the
// core's write list: it is read as a query, reports outcome rows with count 0,
// and still ran. That is the safe direction (a read guessed as a write would
// silently drop the rows) and is recorded in the README.
func TestStatementClassification(t *testing.T) {
	cases := []struct {
		sql   string
		query bool
	}{
		{"select * from t", true},
		{"WITH x AS (SELECT 1) SELECT * FROM x", true},
		{"VALUES (1, 2)", true},
		{"TABLE t", true},
		{"SHOW CATALOGS", true},
		{"SHOW TABLES FROM hive.default", true},
		{"DESCRIBE t", true},
		{"EXPLAIN SELECT 1", true},
		{"EXPLAIN ANALYZE SELECT 1", true},
		{"CALL system.sync_partition_metadata('hive', 't', 'FULL')", true},
		{"insert into t values 1", false},
		{"update t set a = 1", false},
		{"delete from t", false},
		{"merge into t using s on t.id = s.id when matched then delete", false},
		{"create table t (i integer)", false},
		{"drop table t", false},
		{"alter table t rename to u", false},
		{"truncate table t", false},
		{"use hive.default", false},
		{"set session query_max_run_time = '1h'", false},
		{"reset session query_max_run_time", false},
		{"start transaction", false},
		{"commit", false},
		{"rollback", false},
		{"prepare p from select 1", false},
		{"execute p", true},
		{"deallocate prepare p", false},
		{"comment on table t is 'x'", false},
		{"analyze t", false},
		{"grant select on t to role r", false},
		{"revoke select on t from role r", false},
		// Trino-specific write the core's list does not know.
		{"DENY select on t to user alice", true},
	}
	for _, tc := range cases {
		if got := mink.IsQuery(tc.sql); got != tc.query {
			t.Errorf("IsQuery(%q) = %v, want %v", tc.sql, got, tc.query)
		}
	}
}

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// unsuffixedTimestampColumns maps each timestamp column allowed to keep a name
// without "_at" to the reason. All are newer than the v31 rewrite. Do not add.
var unsuffixedTimestampColumns = map[string]string{
	"fallback_player_states.since":                        "shipped in schema v48 as the start of the reported state",
	"fallback_player_states.ack_wait_since":               "shipped in schema v48 as the start of an acknowledgement wait",
	"fallback_player_states.observations_ignored_through": "shipped in schema v48 as the end of the ignored window",
	"weather_delay_pending_decision.deadline":             "shipped in schema v43 as the time the default action applies",
	"weather_delay_trigger_suppression.until":             "shipped in schema v43 as the end of a suppression",
}

// timestampNameWords are last words that suggest a column holds a time.
var timestampNameWords = []string{"since", "until", "deadline", "through", "time", "when", "timestamp", "expires", "expiry"}

// timestampLikeNames returns the unlisted columns whose name suggests a time
// but does not end in "_at". It needs no stored rows.
func timestampLikeNames(cols []textColumn) []string {
	var found []string
	for _, c := range cols {
		words := strings.Split(strings.ToLower(c.column), "_")
		if slices.Contains(timestampNameWords, words[len(words)-1]) && unsuffixedTimestampColumns[c.String()] == "" {
			found = append(found, c.String())
		}
	}
	slices.Sort(found)
	return found
}

type textColumn struct{ table, column string }

func (c textColumn) String() string { return c.table + "." + c.column }

func textColumns(ctx context.Context, db *sql.DB) ([]textColumn, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT m.name, p.name FROM sqlite_master m JOIN pragma_table_info(m.name) p
		 WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite\_%' ESCAPE '\' AND upper(p.type) = 'TEXT'`)
	if err != nil {
		return nil, fmt.Errorf("list text columns: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var cols []textColumn
	for rows.Next() {
		var c textColumn
		if err := rows.Scan(&c.table, &c.column); err != nil {
			return nil, fmt.Errorf("scan text column: %w", err)
		}
		cols = append(cols, c)
	}
	return cols, rows.Err()
}

// misnamedTimestampColumns returns, for each unlisted TEXT column without "_at"
// that holds a value dbToTime accepts, one such value.
func misnamedTimestampColumns(ctx context.Context, db *sql.DB) (map[string]string, error) {
	cols, err := textColumns(ctx, db)
	if err != nil {
		return nil, err
	}
	unchecked := map[string][]string{}
	for _, c := range cols {
		if !strings.HasSuffix(c.column, "_at") && unsuffixedTimestampColumns[c.String()] == "" {
			unchecked[c.table] = append(unchecked[c.table], c.column)
		}
	}
	found := map[string]string{}
	for table, columns := range unchecked {
		held, err := timestampColumns(ctx, db, table, columns)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", table, err)
		}
		maps.Copy(found, held)
	}
	return found, nil
}

// timestampColumns reads table once and returns a timestamp value for each of
// columns that holds one.
func timestampColumns(ctx context.Context, db *sql.DB, table string, columns []string) (map[string]string, error) {
	quoted := make([]string, len(columns))
	values := make([]sql.NullString, len(columns))
	targets := make([]any, len(columns))
	for i, column := range columns {
		quoted[i] = v31QuoteIdent(column)
		targets[i] = &values[i]
	}
	rows, err := db.QueryContext(ctx, fmt.Sprintf(`SELECT %s FROM %s`, strings.Join(quoted, ", "), v31QuoteIdent(table)))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	found := map[string]string{}
	for rows.Next() {
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		for i, value := range values {
			if _, err := dbToTime(value.String); value.Valid && err == nil {
				found[table+"."+columns[i]] = value.String
			}
		}
	}
	return found, rows.Err()
}

// checkTimestampColumnNames scans what a test left in its store. A store the
// test already closed is not scanned.
func checkTimestampColumnNames(t *testing.T, st *Store) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timestampScanTimeout)
	defer cancel()
	if err := st.db.PingContext(ctx); err != nil && strings.Contains(err.Error(), "database is closed") {
		return
	}
	found, err := misnamedTimestampColumns(ctx, st.db)
	if errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("check timestamp column names: %v: the test likely left a transaction open or rows unclosed", err)
		return
	}
	if err != nil {
		t.Errorf("check timestamp column names: %v", err)
	}
	for _, name := range slices.Sorted(maps.Keys(found)) {
		t.Errorf("%s stores the timestamp %q: name the column ending in \"_at\". "+
			"If it is plain text that only looks like a timestamp, use a different value in the test", name, found[name])
	}
}

// The store has one connection, so a test still holding it stalls the scan.
const timestampScanTimeout = 3 * time.Second

func staleExceptions(ctx context.Context, db *sql.DB, exceptions map[string]string) ([]string, error) {
	cols, err := textColumns(ctx, db)
	if err != nil {
		return nil, err
	}
	real := make(map[string]bool, len(cols))
	for _, c := range cols {
		real[c.String()] = true
	}
	var stale []string
	for name := range exceptions {
		if !real[name] {
			stale = append(stale, name)
		}
	}
	slices.Sort(stale)
	return stale, nil
}

func TestMisnamedTimestampColumnIsReported(t *testing.T) {
	st := openTestStore(t, nil)
	ctx := context.Background()
	stamp := timeToDB(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))

	for _, tc := range []struct {
		column, value string
		want          map[string]string
	}{
		{"finished", stamp, map[string]string{"scratch.finished": stamp}},
		{"finished_at", stamp, nil},
		{"value", `{"finished":"` + stamp + `"}`, nil},
		{"value", "playing", nil},
		{"value", "2026-01-02T03:04:05Z", nil},
	} {
		if _, err := st.db.ExecContext(ctx, `CREATE TABLE scratch (`+tc.column+` TEXT)`); err != nil {
			t.Fatalf("create: %v", err)
		}
		if _, err := st.db.ExecContext(ctx, `INSERT INTO scratch VALUES (?)`, tc.value); err != nil {
			t.Fatalf("insert: %v", err)
		}
		got, err := misnamedTimestampColumns(ctx, st.db)
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		if !maps.Equal(got, tc.want) {
			t.Errorf("column %q value %q: reported %v, want %v", tc.column, tc.value, got, tc.want)
		}
		if _, err := st.db.ExecContext(ctx, `DROP TABLE scratch`); err != nil {
			t.Fatalf("drop: %v", err)
		}
	}
}

func TestTimestampColumnExceptionsNameRealColumns(t *testing.T) {
	st := openTestStore(t, nil)
	ctx := context.Background()

	stale, err := staleExceptions(ctx, st.db, unsuffixedTimestampColumns)
	if err != nil {
		t.Fatalf("check exceptions: %v", err)
	}
	for name, reason := range unsuffixedTimestampColumns {
		if strings.TrimSpace(reason) == "" {
			t.Errorf("exception %s has no reason", name)
		}
	}
	if len(stale) != 0 {
		t.Errorf("exceptions naming no TEXT column: %v", stale)
	}

	got, err := staleExceptions(ctx, st.db, map[string]string{"fallback_player_states.gone": "gone"})
	if err != nil {
		t.Fatalf("check exceptions: %v", err)
	}
	if want := []string{"fallback_player_states.gone"}; !slices.Equal(got, want) {
		t.Errorf("stale = %v, want %v", got, want)
	}
}

func TestNoTimestampLikeColumnNameLacksSuffix(t *testing.T) {
	st := openTestStore(t, nil)

	cols, err := textColumns(context.Background(), st.db)
	if err != nil {
		t.Fatalf("list columns: %v", err)
	}
	if found := timestampLikeNames(cols); len(found) != 0 {
		t.Errorf("columns named like a timestamp: %v: name each ending in \"_at\"", found)
	}

	got := timestampLikeNames([]textColumn{{"scratch", "valid_until"}, {"scratch", "until_at"}, {"scratch", "runtime"}})
	if want := []string{"scratch.valid_until"}; !slices.Equal(got, want) {
		t.Errorf("reported %v, want %v", got, want)
	}
}

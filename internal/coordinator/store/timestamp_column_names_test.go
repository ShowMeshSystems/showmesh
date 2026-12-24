package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// unsuffixedTimestampColumns lists the timestamp columns allowed to keep a
// name without "_at". All are newer than the v31 rewrite. Do not add to it.
var unsuffixedTimestampColumns = map[string]bool{
	"fallback_player_states.since":            true,
	"fallback_player_states.ack_wait_since":   true,
	"weather_delay_pending_decision.deadline": true,
	"weather_delay_trigger_suppression.until": true,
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

// misnamedTimestampColumns returns each TEXT column without "_at" that holds a
// value dbToTime accepts, apart from the listed exceptions.
func misnamedTimestampColumns(ctx context.Context, db *sql.DB) ([]string, error) {
	cols, err := textColumns(ctx, db)
	if err != nil {
		return nil, err
	}
	unchecked := map[string][]string{}
	for _, c := range cols {
		if !strings.HasSuffix(c.column, "_at") && !unsuffixedTimestampColumns[c.String()] {
			unchecked[c.table] = append(unchecked[c.table], c.column)
		}
	}
	var found []string
	for table, columns := range unchecked {
		held, err := timestampColumns(ctx, db, table, columns)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", table, err)
		}
		found = append(found, held...)
	}
	slices.Sort(found)
	return found, nil
}

// timestampColumns reads table once and returns those of columns holding a
// timestamp.
func timestampColumns(ctx context.Context, db *sql.DB, table string, columns []string) ([]string, error) {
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
	held := map[int]bool{}
	for rows.Next() {
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		for i, value := range values {
			if _, err := dbToTime(value.String); value.Valid && err == nil {
				held[i] = true
			}
		}
	}
	var found []string
	for i := range held {
		found = append(found, table+"."+columns[i])
	}
	return found, rows.Err()
}

// checkTimestampColumnNames scans what a test left in its store. A store the
// test already closed is not scanned.
func checkTimestampColumnNames(t *testing.T, st *Store) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := st.db.PingContext(ctx); err != nil && strings.Contains(err.Error(), "database is closed") {
		return
	}
	found, err := misnamedTimestampColumns(ctx, st.db)
	if err != nil {
		t.Errorf("check timestamp column names: %v", err)
	}
	for _, name := range found {
		t.Errorf("%s stores a timestamp: name the column ending in \"_at\"", name)
	}
}

func staleExceptions(ctx context.Context, db *sql.DB, exceptions map[string]bool) ([]string, error) {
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
		want          []string
	}{
		{"finished", stamp, []string{"scratch.finished"}},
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
		if !slices.Equal(got, tc.want) {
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
	if len(stale) != 0 {
		t.Errorf("exceptions naming no TEXT column: %v", stale)
	}

	got, err := staleExceptions(ctx, st.db, map[string]bool{"fallback_player_states.gone": true})
	if err != nil {
		t.Fatalf("check exceptions: %v", err)
	}
	if want := []string{"fallback_player_states.gone"}; !slices.Equal(got, want) {
		t.Errorf("stale = %v, want %v", got, want)
	}
}

package store

import (
	"context"
	"fmt"
	"time"
)

// schemaV51 adds companion_status: one row per account and companion with
// the last contact and the last status it sent. The status is history, not
// evidence that the companion is still running. Rows go with their account.
const schemaV51 = `
CREATE TABLE IF NOT EXISTS companion_status (
    principal_id   TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
    companion_id   TEXT NOT NULL,
    principal_name TEXT NOT NULL,
    name           TEXT NOT NULL,
    last_report_at TEXT NOT NULL,
    status_json    TEXT NOT NULL,
    PRIMARY KEY (principal_id, companion_id)
);
`

// CompanionStatusRecord is the last status one companion sent under one
// account. StatusJSON is opaque to this package.
type CompanionStatusRecord struct {
	PrincipalID   string
	CompanionID   string
	PrincipalName string
	Name          string
	LastReportAt  time.Time
	StatusJSON    string
}

// ListCompanionStatuses returns every stored companion status.
func (s *Store) ListCompanionStatuses(ctx context.Context) ([]CompanionStatusRecord, error) {
	guardNotInTx(ctx, "Store.ListCompanionStatuses")
	rows, err := s.db.QueryContext(ctx, `
		SELECT principal_id, companion_id, principal_name, name, last_report_at, status_json
		FROM companion_status ORDER BY companion_id, principal_id`)
	if err != nil {
		return nil, fmt.Errorf("store: list companion statuses: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []CompanionStatusRecord{}
	for rows.Next() {
		var (
			rec        CompanionStatusRecord
			lastReport string
		)
		if err := rows.Scan(&rec.PrincipalID, &rec.CompanionID, &rec.PrincipalName, &rec.Name, &lastReport, &rec.StatusJSON); err != nil {
			return nil, fmt.Errorf("store: scan companion status: %w", err)
		}
		if rec.LastReportAt, err = dbToTime(lastReport); err != nil {
			return nil, fmt.Errorf("store: parse companion status last_report_at: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list companion statuses: %w", err)
	}
	return out, nil
}

func putCompanionStatus(ctx context.Context, q querier, rec CompanionStatusRecord) error {
	if rec.PrincipalID == "" || rec.CompanionID == "" {
		return fmt.Errorf("store: put companion status: principal id and companion id are required")
	}
	if _, err := q.ExecContext(ctx, `
		INSERT INTO companion_status (principal_id, companion_id, principal_name, name, last_report_at, status_json)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (principal_id, companion_id) DO UPDATE SET
			principal_name = excluded.principal_name,
			name           = excluded.name,
			last_report_at = excluded.last_report_at,
			status_json    = excluded.status_json
	`, rec.PrincipalID, rec.CompanionID, rec.PrincipalName, rec.Name, timeToDB(rec.LastReportAt), rec.StatusJSON); err != nil {
		return fmt.Errorf("store: put companion status: %w", err)
	}
	return nil
}

// PutCompanionStatus overwrites one companion's stored status.
func (s *Store) PutCompanionStatus(ctx context.Context, rec CompanionStatusRecord) error {
	guardNotInTx(ctx, "Store.PutCompanionStatus")
	return putCompanionStatus(ctx, s.db, rec)
}

// PutCompanionStatus is [Store.PutCompanionStatus] inside a transaction.
func (t *Tx) PutCompanionStatus(ctx context.Context, rec CompanionStatusRecord) error {
	return putCompanionStatus(ctx, t.tx, rec)
}

// DeleteCompanionStatus removes one companion's stored status, if any.
func (t *Tx) DeleteCompanionStatus(ctx context.Context, principalID, companionID string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM companion_status WHERE principal_id = ? AND companion_id = ?`,
		principalID, companionID); err != nil {
		return fmt.Errorf("store: delete companion status: %w", err)
	}
	return nil
}

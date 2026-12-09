package store

import (
	"context"
	"fmt"
	"time"
)

// VerifyRunRecord persists a summary audit log of a `mockforge verify` execution.
type VerifyRunRecord struct {
	ID          int64  `json:"id"`
	RunAt       string `json:"run_at"`
	HostFilter  string `json:"host_filter"`
	TotalRoutes int    `json:"total_routes"`
	CleanCount  int    `json:"clean_count"`
	DriftCount  int    `json:"drift_count"`
	ErrorCount  int    `json:"error_count"`
	Strict      bool   `json:"strict"`
	Passed      bool   `json:"passed"`
	SummaryJSON string `json:"summary_json"`
}

// SaveVerifyRun inserts a verification run summary into the SQLite verify_runs table.
func (s *Store) SaveVerifyRun(ctx context.Context, rec VerifyRunRecord) (int64, error) {
	if s == nil || s.index == nil {
		return 0, fmt.Errorf("store index is nil")
	}
	if rec.RunAt == "" {
		rec.RunAt = time.Now().UTC().Format(time.RFC3339)
	}
	return s.index.InsertVerifyRun(ctx, rec)
}

// ListVerifyRuns returns the most recent verify_runs audit records (newest first).
func (s *Store) ListVerifyRuns(ctx context.Context, limit int) ([]VerifyRunRecord, error) {
	if s == nil || s.index == nil {
		return nil, fmt.Errorf("store index is nil")
	}
	if limit <= 0 {
		limit = 20
	}
	return s.index.ListVerifyRuns(ctx, limit)
}

func (idx *sqliteIndex) InsertVerifyRun(ctx context.Context, rec VerifyRunRecord) (int64, error) {
	const q = `
INSERT INTO verify_runs (
	run_at, host_filter, total_routes, clean_count, drift_count, error_count, strict, passed, summary_json
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);
`
	res, err := idx.db.ExecContext(ctx, q,
		rec.RunAt,
		rec.HostFilter,
		rec.TotalRoutes,
		rec.CleanCount,
		rec.DriftCount,
		rec.ErrorCount,
		boolToInt(rec.Strict),
		boolToInt(rec.Passed),
		rec.SummaryJSON,
	)
	if err != nil {
		return 0, fmt.Errorf("insert verify_run: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read verify_run id: %w", err)
	}
	return id, nil
}

func (idx *sqliteIndex) ListVerifyRuns(ctx context.Context, limit int) ([]VerifyRunRecord, error) {
	const q = `
SELECT id, run_at, host_filter, total_routes, clean_count, drift_count, error_count, strict, passed, summary_json
FROM verify_runs
ORDER BY id DESC
LIMIT ?;
`
	rows, err := idx.db.QueryContext(ctx, q, limit)
	if err != nil {
		return nil, fmt.Errorf("list verify_runs: %w", err)
	}
	defer rows.Close()

	var out []VerifyRunRecord
	for rows.Next() {
		var (
			rec          VerifyRunRecord
			strictInt    int
			passedInt    int
		)
		if err := rows.Scan(
			&rec.ID, &rec.RunAt, &rec.HostFilter, &rec.TotalRoutes,
			&rec.CleanCount, &rec.DriftCount, &rec.ErrorCount,
			&strictInt, &passedInt, &rec.SummaryJSON,
		); err != nil {
			return nil, fmt.Errorf("scan verify_run: %w", err)
		}
		rec.Strict = strictInt != 0
		rec.Passed = passedInt != 0
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate verify_runs: %w", err)
	}
	return out, nil
}

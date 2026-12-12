package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	_ "modernc.org/sqlite"
)

// IndexRecord holds metadata stored in SQLite for fast O(1) fingerprint lookup and route queries.
type IndexRecord struct {
	Fingerprint   string
	Host          string
	Method        string
	RouteTemplate string
	Path          string
	FilePath      string
	Format        string
	Status        int
	Streaming     bool
	Scrubbed      bool
	RecordedAt    string
}

type sqliteIndex struct {
	db *sql.DB
}

func openIndex(dbPath string) (*sqliteIndex, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite index %q: %w", dbPath, err)
	}
	// SQLite serializes writes; a single pooled connection eliminates SQLITE_BUSY under high concurrency.
	db.SetMaxOpenConns(1)

	pragmas := []string{
		"PRAGMA journal_mode = WAL;",
		"PRAGMA synchronous = NORMAL;",
		"PRAGMA busy_timeout = 5000;",
		"PRAGMA foreign_keys = ON;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("configure sqlite (%s): %w", p, err)
		}
	}

	schema := `
CREATE TABLE IF NOT EXISTS cassettes (
	fingerprint    TEXT PRIMARY KEY,
	host           TEXT NOT NULL,
	method         TEXT NOT NULL,
	route_template TEXT NOT NULL,
	path           TEXT NOT NULL,
	file_path      TEXT NOT NULL,
	format         TEXT NOT NULL,
	status         INTEGER NOT NULL,
	streaming      INTEGER NOT NULL DEFAULT 0,
	scrubbed       INTEGER NOT NULL DEFAULT 1,
	recorded_at    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_cassettes_route
	ON cassettes(host, method, route_template);
CREATE TABLE IF NOT EXISTS schemas (
	host           TEXT NOT NULL,
	method         TEXT NOT NULL,
	route_template TEXT NOT NULL,
	kind           TEXT NOT NULL,
	sample_count   INTEGER NOT NULL DEFAULT 0,
	schema_json    TEXT NOT NULL,
	updated_at     TEXT NOT NULL,
	PRIMARY KEY (host, method, route_template, kind)
);
CREATE INDEX IF NOT EXISTS idx_schemas_host ON schemas(host);
CREATE TABLE IF NOT EXISTS verify_runs (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	run_at       TEXT NOT NULL,
	host_filter  TEXT NOT NULL,
	total_routes INTEGER NOT NULL,
	clean_count  INTEGER NOT NULL,
	drift_count  INTEGER NOT NULL,
	error_count  INTEGER NOT NULL,
	strict       INTEGER NOT NULL DEFAULT 0,
	passed       INTEGER NOT NULL DEFAULT 1,
	summary_json TEXT NOT NULL
);
`
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init sqlite schema: %w", err)
	}

	return &sqliteIndex{db: db}, nil
}

func (idx *sqliteIndex) Upsert(ctx context.Context, rec IndexRecord) error {
	const q = `
INSERT INTO cassettes (
	fingerprint, host, method, route_template, path, file_path, format, status, streaming, scrubbed, recorded_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(fingerprint) DO UPDATE SET
	host = excluded.host,
	method = excluded.method,
	route_template = excluded.route_template,
	path = excluded.path,
	file_path = excluded.file_path,
	format = excluded.format,
	status = excluded.status,
	streaming = excluded.streaming,
	scrubbed = excluded.scrubbed,
	recorded_at = excluded.recorded_at;
`
	_, err := idx.db.ExecContext(
		ctx,
		q,
		rec.Fingerprint,
		rec.Host,
		rec.Method,
		rec.RouteTemplate,
		rec.Path,
		rec.FilePath,
		rec.Format,
		rec.Status,
		boolToInt(rec.Streaming),
		boolToInt(rec.Scrubbed),
		rec.RecordedAt,
	)
	if err != nil {
		return fmt.Errorf("upsert cassette index %q: %w", rec.Fingerprint, err)
	}
	return nil
}

func (idx *sqliteIndex) ReplaceAll(ctx context.Context, recs []IndexRecord) error {
	tx, err := idx.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin index rebuild tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, "DELETE FROM cassettes;"); err != nil {
		return fmt.Errorf("clear cassettes index: %w", err)
	}

	const q = `
INSERT INTO cassettes (
	fingerprint, host, method, route_template, path, file_path, format, status, streaming, scrubbed, recorded_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
`
	stmt, err := tx.PrepareContext(ctx, q)
	if err != nil {
		return fmt.Errorf("prepare index insert: %w", err)
	}
	defer stmt.Close()

	for _, rec := range recs {
		if _, err := stmt.ExecContext(
			ctx,
			rec.Fingerprint,
			rec.Host,
			rec.Method,
			rec.RouteTemplate,
			rec.Path,
			rec.FilePath,
			rec.Format,
			rec.Status,
			boolToInt(rec.Streaming),
			boolToInt(rec.Scrubbed),
			rec.RecordedAt,
		); err != nil {
			return fmt.Errorf("insert index record %q: %w", rec.Fingerprint, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit index rebuild: %w", err)
	}
	return nil
}

func (idx *sqliteIndex) Lookup(ctx context.Context, fingerprint string) (IndexRecord, bool, error) {
	const q = `
SELECT fingerprint, host, method, route_template, path, file_path, format, status, streaming, scrubbed, recorded_at
FROM cassettes
WHERE fingerprint = ?;
`
	var rec IndexRecord
	var streamingInt, scrubbedInt int
	err := idx.db.QueryRowContext(ctx, q, fingerprint).Scan(
		&rec.Fingerprint,
		&rec.Host,
		&rec.Method,
		&rec.RouteTemplate,
		&rec.Path,
		&rec.FilePath,
		&rec.Format,
		&rec.Status,
		&streamingInt,
		&scrubbedInt,
		&rec.RecordedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return IndexRecord{}, false, nil
	}
	if err != nil {
		return IndexRecord{}, false, fmt.Errorf("lookup cassette %q: %w", fingerprint, err)
	}
	rec.Streaming = streamingInt != 0
	rec.Scrubbed = scrubbedInt != 0
	return rec, true, nil
}

func (idx *sqliteIndex) FindByRoute(ctx context.Context, host, method, routeTemplate string) ([]IndexRecord, error) {
	const q = `
SELECT fingerprint, host, method, route_template, path, file_path, format, status, streaming, scrubbed, recorded_at
FROM cassettes
WHERE host = ? AND method = ? AND route_template = ?
ORDER BY recorded_at DESC;
`
	rows, err := idx.db.QueryContext(ctx, q, host, method, routeTemplate)
	if err != nil {
		return nil, fmt.Errorf("query cassettes by route: %w", err)
	}
	defer rows.Close()

	var recs []IndexRecord
	for rows.Next() {
		var rec IndexRecord
		var streamingInt, scrubbedInt int
		if err := rows.Scan(
			&rec.Fingerprint,
			&rec.Host,
			&rec.Method,
			&rec.RouteTemplate,
			&rec.Path,
			&rec.FilePath,
			&rec.Format,
			&rec.Status,
			&streamingInt,
			&scrubbedInt,
			&rec.RecordedAt,
		); err != nil {
			return nil, fmt.Errorf("scan route candidate: %w", err)
		}
		rec.Streaming = streamingInt != 0
		rec.Scrubbed = scrubbedInt != 0
		recs = append(recs, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate route candidates: %w", err)
	}
	return recs, nil
}

func (idx *sqliteIndex) ListAll(ctx context.Context) ([]IndexRecord, error) {
	const q = `
SELECT fingerprint, host, method, route_template, path, file_path, format, status, streaming, scrubbed, recorded_at
FROM cassettes
ORDER BY recorded_at ASC;
`
	rows, err := idx.db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("list all cassettes: %w", err)
	}
	defer rows.Close()

	var recs []IndexRecord
	for rows.Next() {
		var rec IndexRecord
		var streamingInt, scrubbedInt int
		if err := rows.Scan(
			&rec.Fingerprint,
			&rec.Host,
			&rec.Method,
			&rec.RouteTemplate,
			&rec.Path,
			&rec.FilePath,
			&rec.Format,
			&rec.Status,
			&streamingInt,
			&scrubbedInt,
			&rec.RecordedAt,
		); err != nil {
			return nil, fmt.Errorf("scan cassette record: %w", err)
		}
		rec.Streaming = streamingInt != 0
		rec.Scrubbed = scrubbedInt != 0
		recs = append(recs, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate cassette records: %w", err)
	}
	return recs, nil
}

func (idx *sqliteIndex) UpsertSchema(ctx context.Context, rec SchemaRecord) error {
	const q = `
INSERT INTO schemas (host, method, route_template, kind, sample_count, schema_json, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(host, method, route_template, kind) DO UPDATE SET
	sample_count = excluded.sample_count,
	schema_json  = excluded.schema_json,
	updated_at   = excluded.updated_at;
`
	if _, err := idx.db.ExecContext(ctx, q,
		rec.Host, rec.Method, rec.RouteTemplate, rec.Kind, rec.SampleCount, rec.SchemaJSON, rec.UpdatedAt,
	); err != nil {
		return fmt.Errorf("upsert schema (%s %s %s %s): %w", rec.Host, rec.Method, rec.RouteTemplate, rec.Kind, err)
	}
	return nil
}

func (idx *sqliteIndex) GetSchema(ctx context.Context, host, method, routeTemplate, kind string) (SchemaRecord, bool, error) {
	const q = `
SELECT host, method, route_template, kind, sample_count, schema_json, updated_at
FROM schemas
WHERE host = ? AND method = ? AND route_template = ? AND kind = ?;
`
	var rec SchemaRecord
	err := idx.db.QueryRowContext(ctx, q, host, method, routeTemplate, kind).Scan(
		&rec.Host, &rec.Method, &rec.RouteTemplate, &rec.Kind, &rec.SampleCount, &rec.SchemaJSON, &rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return SchemaRecord{}, false, nil
	}
	if err != nil {
		return SchemaRecord{}, false, fmt.Errorf("get schema: %w", err)
	}
	return rec, true, nil
}

func (idx *sqliteIndex) ListHostSchemas(ctx context.Context, host string) ([]SchemaRecord, error) {
	const q = `
SELECT host, method, route_template, kind, sample_count, schema_json, updated_at
FROM schemas
WHERE host = ?
ORDER BY method ASC, route_template ASC, kind ASC;
`
	rows, err := idx.db.QueryContext(ctx, q, host)
	if err != nil {
		return nil, fmt.Errorf("list host schemas: %w", err)
	}
	defer rows.Close()

	var out []SchemaRecord
	for rows.Next() {
		var rec SchemaRecord
		if err := rows.Scan(
			&rec.Host, &rec.Method, &rec.RouteTemplate, &rec.Kind, &rec.SampleCount, &rec.SchemaJSON, &rec.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan host schema: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate host schemas: %w", err)
	}
	return out, nil
}

func (idx *sqliteIndex) ClearSchemas(ctx context.Context) error {
	if _, err := idx.db.ExecContext(ctx, "DELETE FROM schemas;"); err != nil {
		return fmt.Errorf("clear schemas: %w", err)
	}
	return nil
}

func (idx *sqliteIndex) IntegrityCheck(ctx context.Context) error {
	var result string
	if err := idx.db.QueryRowContext(ctx, "PRAGMA integrity_check;").Scan(&result); err != nil {
		return fmt.Errorf("sqlite integrity_check: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("sqlite integrity_check failed: %s", result)
	}
	return nil
}

func (idx *sqliteIndex) CheckpointAndClose() error {
	if idx == nil || idx.db == nil {
		return nil
	}
	_, chkErr := idx.db.Exec("PRAGMA wal_checkpoint(TRUNCATE);")
	closeErr := idx.db.Close()
	if chkErr != nil {
		return fmt.Errorf("wal checkpoint: %w", chkErr)
	}
	return closeErr
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

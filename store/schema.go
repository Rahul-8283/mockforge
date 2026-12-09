package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SchemaKind classifies an inferred JSON Schema entry stored per endpoint or host.
const (
	SchemaKindRequest  = "request"
	SchemaKindResponse = "response"
	SchemaKindError    = "error"
)

// SchemaRecord stores a merged Draft 2020-12 JSON Schema in SQLite and host JSON exports.
type SchemaRecord struct {
	Host          string `json:"host"`
	Method        string `json:"method"`
	RouteTemplate string `json:"route_template"`
	Kind          string `json:"kind"`
	SampleCount   int    `json:"sample_count"`
	SchemaJSON    string `json:"schema_json"`
	UpdatedAt     string `json:"updated_at"`
}

type hostSchemaExport struct {
	Host      string               `json:"host"`
	UpdatedAt string               `json:"updated_at"`
	Endpoints []hostEndpointSchema `json:"endpoints"`
}

type hostEndpointSchema struct {
	Method        string          `json:"method"`
	RouteTemplate string          `json:"route_template"`
	Kind          string          `json:"kind"`
	SampleCount   int             `json:"sample_count"`
	Schema        json.RawMessage `json:"schema"`
}

// SchemasDir returns the directory holding exported per-host JSON schema files.
func (s *Store) SchemasDir() string {
	return s.schemasDir
}

// SetOnRecordSaved registers an optional callback invoked asynchronously when a recorded
// (non-synthesized) cassette is saved.
func (s *Store) SetOnRecordSaved(fn func(*Cassette)) {
	s.onSaveMu.Lock()
	s.onRecordSaved = fn
	s.onSaveMu.Unlock()
}

// WaitBackground waits for any in-flight async schema inference callbacks to finish.
func (s *Store) WaitBackground() {
	s.bgWG.Wait()
}

// SaveSchemaRecord persists a schema record to SQLite and exports <storage.dir>/schemas/<host>.json atomically.
func (s *Store) SaveSchemaRecord(ctx context.Context, rec SchemaRecord) error {
	if rec.UpdatedAt == "" {
		rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	mu := s.lockFor("schema:" + rec.Host)
	mu.Lock()
	defer mu.Unlock()

	if err := s.index.UpsertSchema(ctx, rec); err != nil {
		return err
	}
	return s.exportHostSchemaLocked(ctx, rec.Host)
}

// GetSchemaRecord retrieves a stored schema for (host, method, routeTemplate, kind).
func (s *Store) GetSchemaRecord(ctx context.Context, host, method, routeTemplate, kind string) (SchemaRecord, bool, error) {
	return s.index.GetSchema(ctx, host, method, routeTemplate, kind)
}

// GetHostSchemas returns all stored schema records for host.
func (s *Store) GetHostSchemas(ctx context.Context, host string) ([]SchemaRecord, error) {
	return s.index.ListHostSchemas(ctx, host)
}

// ClearSchemas removes all schema rows from SQLite (used before full schema rebuild).
func (s *Store) ClearSchemas(ctx context.Context) error {
	return s.index.ClearSchemas(ctx)
}

// ListCassettes loads all cassettes currently indexed on disk.
func (s *Store) ListCassettes(ctx context.Context) ([]*Cassette, error) {
	recs, err := s.index.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*Cassette, 0, len(recs))
	for _, rec := range recs {
		c, found, err := s.Get(ctx, rec.Fingerprint)
		if err != nil || !found {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

func (s *Store) exportHostSchemaLocked(ctx context.Context, host string) error {
	recs, err := s.index.ListHostSchemas(ctx, host)
	if err != nil {
		return err
	}
	if len(recs) == 0 {
		return nil
	}

	export := hostSchemaExport{
		Host:      host,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		Endpoints: make([]hostEndpointSchema, 0, len(recs)),
	}
	for _, r := range recs {
		export.Endpoints = append(export.Endpoints, hostEndpointSchema{
			Method:        r.Method,
			RouteTemplate: r.RouteTemplate,
			Kind:          r.Kind,
			SampleCount:   r.SampleCount,
			Schema:        json.RawMessage(r.SchemaJSON),
		})
	}

	data, err := json.MarshalIndent(export, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal host schema export: %w", err)
	}
	data = append(data, '\n')

	if err := os.MkdirAll(s.schemasDir, 0o755); err != nil {
		return fmt.Errorf("create schemas dir: %w", err)
	}
	safeHost := sanitizeFilenamePart(strings.ToLower(strings.TrimSpace(host)))
	if safeHost == "" {
		safeHost = "unknown-host"
	}
	target := filepath.Join(s.schemasDir, safeHost+".json")
	return writeFileAtomic(s.tmpDir, target, data)
}

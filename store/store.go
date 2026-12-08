package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Rahul-8283/mockforge/matcher"
)

// Options configures the dual-layer cassette store and SQLite WAL index.
type Options struct {
	Dir                string
	Format             string
	MaxCaptureBytes    int64
	DisableMemoryCache bool
}

type cachedCassette struct {
	cassette *Cassette
	filePath string
	modTime  time.Time
}

// Store persists scrubbed YAML/JSON cassettes atomically and maintains an embedded SQLite WAL index.
type Store struct {
	dir             string
	cassettesDir    string
	schemasDir      string
	tmpDir          string
	dbPath          string
	format          string
	maxCaptureBytes int64
	memCacheEnabled bool

	index *sqliteIndex

	fpLocksMu sync.Mutex
	fpLocks   map[string]*sync.Mutex

	cacheMu sync.RWMutex
	cache   map[string]cachedCassette

	onSaveMu      sync.RWMutex
	onRecordSaved func(*Cassette)
	bgWG          sync.WaitGroup
}

// Open initializes the cassette directories, opens the SQLite WAL index, and auto-rebuilds
// the index from disk cassettes if index.db does not yet exist.
func Open(opts Options) (*Store, error) {
	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		dir = ".mockforge"
	}
	format, err := NormalizeFormat(opts.Format)
	if err != nil {
		return nil, err
	}
	maxCapture := opts.MaxCaptureBytes
	if maxCapture <= 0 {
		maxCapture = DefaultMaxCaptureBytes
	}

	cassettesDir := filepath.Join(dir, "cassettes")
	schemasDir := filepath.Join(dir, "schemas")
	tmpDir := filepath.Join(dir, "tmp")
	dbPath := filepath.Join(dir, "index.db")

	if err := os.MkdirAll(cassettesDir, 0o755); err != nil {
		return nil, fmt.Errorf("create cassettes dir: %w", err)
	}
	if err := os.MkdirAll(schemasDir, 0o755); err != nil {
		return nil, fmt.Errorf("create schemas dir: %w", err)
	}
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, fmt.Errorf("create tmp dir: %w", err)
	}

	_, statErr := os.Stat(dbPath)
	indexMissing := errors.Is(statErr, os.ErrNotExist)

	idx, err := openIndex(dbPath)
	if err != nil {
		return nil, err
	}

	s := &Store{
		dir:             dir,
		cassettesDir:    cassettesDir,
		schemasDir:      schemasDir,
		tmpDir:          tmpDir,
		dbPath:          dbPath,
		format:          format,
		maxCaptureBytes: maxCapture,
		memCacheEnabled: !opts.DisableMemoryCache,
		index:           idx,
		fpLocks:         make(map[string]*sync.Mutex),
		cache:           make(map[string]cachedCassette),
	}

	if indexMissing {
		if _, err := s.RebuildIndex(context.Background()); err != nil {
			_ = idx.CheckpointAndClose()
			return nil, fmt.Errorf("auto-rebuild sqlite index: %w", err)
		}
	}

	return s, nil
}

// MaxCaptureBytes returns the configured maximum non-streaming body capture limit.
func (s *Store) MaxCaptureBytes() int64 {
	return s.maxCaptureBytes
}

// CassettesDir returns the directory holding cassette YAML/JSON artifacts.
func (s *Store) CassettesDir() string {
	return s.cassettesDir
}

// DBPath returns the path to the SQLite index database.
func (s *Store) DBPath() string {
	return s.dbPath
}

// IntegrityCheck runs SQLite PRAGMA integrity_check on the index database.
func (s *Store) IntegrityCheck(ctx context.Context) error {
	return s.index.IntegrityCheck(ctx)
}

// Save atomically writes a scrubbed Cassette to disk and upserts its SQLite index entry.
func (s *Store) Save(ctx context.Context, c *Cassette) (string, error) {
	if c == nil {
		return "", errors.New("cannot save nil cassette")
	}
	if strings.TrimSpace(c.Fingerprint) == "" {
		return "", errors.New("cassette fingerprint is required")
	}
	if !c.Scrubbed {
		return "", errors.New("refusing to persist unredacted cassette (scrubbed=false)")
	}

	if c.Version == 0 {
		c.Version = 1
	}
	if c.Source == "" {
		c.Source = "recorded"
	}
	if c.RecordedAt == "" {
		c.RecordedAt = time.Now().UTC().Format(time.RFC3339)
	}

	mu := s.lockFor(c.Fingerprint)
	mu.Lock()
	defer mu.Unlock()

	relPath := CassetteRelPath(c.Host, c.Request.Method, c.RouteTemplate, c.Fingerprint, s.format)
	absPath := filepath.Join(s.cassettesDir, relPath)
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return "", fmt.Errorf("create cassette host dir: %w", err)
	}

	data, err := MarshalCassette(c, s.format)
	if err != nil {
		return "", err
	}

	if err := writeFileAtomic(s.tmpDir, absPath, data); err != nil {
		return "", err
	}

	rec := IndexRecord{
		Fingerprint:   c.Fingerprint,
		Host:          c.Host,
		Method:        c.Request.Method,
		RouteTemplate: c.RouteTemplate,
		Path:          c.Request.Path,
		FilePath:      relPath,
		Format:        s.format,
		Status:        c.Response.Status,
		Streaming:     c.Response.Streaming,
		Scrubbed:      c.Scrubbed,
		RecordedAt:    c.RecordedAt,
	}
	if err := s.index.Upsert(ctx, rec); err != nil {
		return "", err
	}

	if s.memCacheEnabled {
		if info, statErr := os.Stat(absPath); statErr == nil {
			s.cacheMu.Lock()
			s.cache[c.Fingerprint] = cachedCassette{
				cassette: c,
				filePath: absPath,
				modTime:  info.ModTime(),
			}
			s.cacheMu.Unlock()
		}
	}

	if c.Source == "recorded" {
		s.onSaveMu.RLock()
		cb := s.onRecordSaved
		s.onSaveMu.RUnlock()
		if cb != nil {
			s.bgWG.Add(1)
			go func(snap *Cassette) {
				defer s.bgWG.Done()
				cb(snap)
			}(c)
		}
	}

	return absPath, nil
}

// Get looks up a cassette by fingerprint via the hot memory cache or SQLite index + disk.
func (s *Store) Get(ctx context.Context, fingerprint string) (*Cassette, bool, error) {
	if fingerprint == "" {
		return nil, false, nil
	}

	if s.memCacheEnabled {
		s.cacheMu.RLock()
		entry, ok := s.cache[fingerprint]
		s.cacheMu.RUnlock()
		if ok {
			if info, err := os.Stat(entry.filePath); err == nil && info.ModTime().Equal(entry.modTime) {
				return entry.cassette, true, nil
			}
		}
	}

	rec, found, err := s.index.Lookup(ctx, fingerprint)
	if err != nil || !found {
		return nil, false, err
	}

	absPath := rec.FilePath
	if !filepath.IsAbs(absPath) {
		absPath = filepath.Join(s.cassettesDir, absPath)
	}
	c, info, err := loadCassetteFile(absPath, rec.Format)
	if err != nil {
		return nil, false, err
	}

	if s.memCacheEnabled {
		s.cacheMu.Lock()
		s.cache[fingerprint] = cachedCassette{
			cassette: c,
			filePath: absPath,
			modTime:  info.ModTime(),
		}
		s.cacheMu.Unlock()
	}

	return c, true, nil
}

// FindCandidates implements matcher.CandidateLookup for replay miss diagnostics.
func (s *Store) FindCandidates(ctx context.Context, host, method, routeTemplate string) ([]matcher.CandidateRecord, error) {
	recs, err := s.index.FindByRoute(ctx, host, method, routeTemplate)
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		return nil, nil
	}

	out := make([]matcher.CandidateRecord, 0, len(recs))
	for _, rec := range recs {
		c, found, err := s.Get(ctx, rec.Fingerprint)
		if err != nil || !found {
			continue
		}
		reqBody, _ := DecodePayload(c.Request.Body, c.Request.BodyEncoding)
		contentType := headerLookupCI(c.Request.Headers, "content-type")
		out = append(out, matcher.CandidateRecord{
			Fingerprint:   c.Fingerprint,
			Host:          c.Host,
			Method:        c.Request.Method,
			RouteTemplate: c.RouteTemplate,
			Path:          c.Request.Path,
			Query:         c.Request.Query,
			Headers:       c.Request.Headers,
			Body:          reqBody,
			ContentType:   contentType,
		})
	}
	return out, nil
}

// RebuildIndex walks cassettes/ on disk and deterministically repopulates the SQLite index.
func (s *Store) RebuildIndex(ctx context.Context) (int, error) {
	var files []string
	err := filepath.WalkDir(s.cassettesDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext == ".yaml" || ext == ".yml" || ext == ".json" {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("walk cassettes dir: %w", err)
	}
	sort.Strings(files)

	recs := make([]IndexRecord, 0, len(files))
	for _, path := range files {
		formatHint := FormatYAML
		if strings.EqualFold(filepath.Ext(path), ".json") {
			formatHint = FormatJSON
		}
		c, _, err := loadCassetteFile(path, formatHint)
		if err != nil {
			return 0, fmt.Errorf("load cassette %q during rebuild: %w", path, err)
		}
		if c.Fingerprint == "" {
			continue
		}
		rel, err := filepath.Rel(s.cassettesDir, path)
		if err != nil {
			rel = path
		}
		recs = append(recs, IndexRecord{
			Fingerprint:   c.Fingerprint,
			Host:          c.Host,
			Method:        c.Request.Method,
			RouteTemplate: c.RouteTemplate,
			Path:          c.Request.Path,
			FilePath:      rel,
			Format:        formatHint,
			Status:        c.Response.Status,
			Streaming:     c.Response.Streaming,
			Scrubbed:      c.Scrubbed,
			RecordedAt:    c.RecordedAt,
		})
	}

	if err := s.index.ReplaceAll(ctx, recs); err != nil {
		return 0, err
	}

	if s.memCacheEnabled {
		s.cacheMu.Lock()
		s.cache = make(map[string]cachedCassette)
		s.cacheMu.Unlock()
	}

	return len(recs), nil
}

// Close waits for background hooks, checkpoints the SQLite WAL, and closes the database handle.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.bgWG.Wait()
	return s.index.CheckpointAndClose()
}

func (s *Store) lockFor(fingerprint string) *sync.Mutex {
	s.fpLocksMu.Lock()
	defer s.fpLocksMu.Unlock()
	mu, ok := s.fpLocks[fingerprint]
	if !ok {
		mu = &sync.Mutex{}
		s.fpLocks[fingerprint] = mu
	}
	return mu
}

func writeFileAtomic(tmpDir, targetPath string, data []byte) error {
	f, err := os.CreateTemp(tmpDir, "cassette-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp cassette file: %w", err)
	}
	tmpPath := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("write temp cassette file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("sync temp cassette file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close temp cassette file: %w", err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return fmt.Errorf("atomic rename cassette %q: %w", targetPath, err)
	}
	cleanup = false
	return nil
}

func loadCassetteFile(absPath, formatHint string) (*Cassette, os.FileInfo, error) {
	info, err := os.Stat(absPath)
	if err != nil {
		return nil, nil, fmt.Errorf("stat cassette %q: %w", absPath, err)
	}
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil, nil, fmt.Errorf("read cassette %q: %w", absPath, err)
	}
	c, err := UnmarshalCassette(raw, formatHint)
	if err != nil {
		return nil, nil, fmt.Errorf("parse cassette %q: %w", absPath, err)
	}
	return c, info, nil
}

func headerLookupCI(headers map[string]string, target string) string {
	for k, v := range headers {
		if strings.EqualFold(k, target) {
			return v
		}
	}
	return ""
}

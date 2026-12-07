package store

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func sampleCassette(fp, host, method, route string) *Cassette {
	return &Cassette{
		Version:       1,
		Fingerprint:   fp,
		Host:          host,
		RouteTemplate: route,
		Source:        "recorded",
		Scrubbed:      true,
		RecordedAt:    time.Now().UTC().Format(time.RFC3339),
		Request: RecordedRequest{
			Method:  method,
			Path:    route,
			Query:   "stream=false",
			Headers: map[string]string{"Content-Type": "application/json"},
			Body:    `{"model":"gpt-4o-mini"}`,
		},
		Response: RecordedResponse{
			Status:  200,
			Headers: map[string]string{"Content-Type": "application/json"},
			Body:    `{"id":"cmpl_1","ok":true}`,
		},
	}
}

func TestStoreSaveGetYAMLRoundTripAndUnredactedGuard(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(Options{Dir: dir, Format: FormatYAML})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	// Must refuse unredacted cassettes.
	unredacted := sampleCassette("fp_bad", "api.openai.com", "POST", "/v1/chat/completions")
	unredacted.Scrubbed = false
	if _, err := s.Save(context.Background(), unredacted); err == nil {
		t.Fatal("expected Save to reject scrubbed=false cassette")
	}

	c := sampleCassette("abcdef1234567890", "api.openai.com", "POST", "/v1/chat/completions")
	c.Response.Streaming = true
	c.Response.Body = ""
	c.Response.Chunks = []StreamChunk{
		{DeltaMS: 12, Data: "data: {\"token\":\"hi\"}\n\n"},
		{DeltaMS: 25, Data: "data: [DONE]\n\n"},
	}

	path, err := s.Save(context.Background(), c)
	if err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if filepath.Ext(path) != ".yaml" {
		t.Errorf("expected .yaml extension, got %q", path)
	}

	// Verify tmp dir is clean after atomic rename.
	tmpEntries, err := os.ReadDir(filepath.Join(dir, "tmp"))
	if err != nil {
		t.Fatalf("read tmp dir: %v", err)
	}
	if len(tmpEntries) != 0 {
		t.Errorf("expected empty tmp dir after atomic rename, got %d entries", len(tmpEntries))
	}

	got, found, err := s.Get(context.Background(), c.Fingerprint)
	if err != nil || !found {
		t.Fatalf("Get failed: found=%v err=%v", found, err)
	}
	if got.Fingerprint != c.Fingerprint || len(got.Response.Chunks) != 2 || got.Response.Chunks[1].DeltaMS != 25 {
		t.Fatalf("round-trip mismatch: %+v", got)
	}

	if err := s.IntegrityCheck(context.Background()); err != nil {
		t.Fatalf("IntegrityCheck failed: %v", err)
	}
}

func TestStoreJSONFormatAndIndexRebuildOnFreshClone(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(Options{Dir: dir, Format: FormatJSON})
	if err != nil {
		t.Fatalf("Open JSON store failed: %v", err)
	}

	c := sampleCassette("1122334455667788", "api.stripe.com", "POST", "/v1/charges")
	path, err := s.Save(context.Background(), c)
	if err != nil {
		t.Fatalf("Save JSON cassette failed: %v", err)
	}
	if filepath.Ext(path) != ".json" {
		t.Errorf("expected .json extension, got %q", path)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// Simulate fresh repo clone: delete index.db + WAL/SHM files, keep cassettes/.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(filepath.Join(dir, "index.db"+suffix))
	}

	reopened, err := Open(Options{Dir: dir, Format: FormatJSON, DisableMemoryCache: true})
	if err != nil {
		t.Fatalf("reopen store after index.db removal failed: %v", err)
	}
	defer reopened.Close()

	got, found, err := reopened.Get(context.Background(), c.Fingerprint)
	if err != nil || !found {
		t.Fatalf("expected rebuilt index to find cassette, found=%v err=%v", found, err)
	}
	if got.Host != "api.stripe.com" || got.Response.Body != c.Response.Body {
		t.Fatalf("rebuilt cassette mismatch: %+v", got)
	}

	cands, err := reopened.FindCandidates(context.Background(), "api.stripe.com", "POST", "/v1/charges")
	if err != nil || len(cands) != 1 {
		t.Fatalf("FindCandidates = (%d, %v), want (1, nil)", len(cands), err)
	}
}

func TestCompressionDecompressionAndBinaryBase64(t *testing.T) {
	plain := []byte(`{"message":"hello gzip"}`)

	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write(plain)
	_ = gw.Close()

	decGzip, err := DecompressBody("gzip", gzBuf.Bytes())
	if err != nil || !bytes.Equal(decGzip, plain) {
		t.Fatalf("gzip decompress = (%q, %v), want %q", decGzip, err, plain)
	}

	var zlBuf bytes.Buffer
	zw := zlib.NewWriter(&zlBuf)
	_, _ = zw.Write(plain)
	_ = zw.Close()

	decDeflate, err := DecompressBody("deflate", zlBuf.Bytes())
	if err != nil || !bytes.Equal(decDeflate, plain) {
		t.Fatalf("deflate decompress = (%q, %v), want %q", decDeflate, err, plain)
	}

	stripped := StripStaleEncodingHeaders(map[string]string{
		"Content-Type":     "application/json",
		"Content-Encoding": "gzip",
		"Content-Length":   "42",
	})
	if _, ok := stripped["Content-Encoding"]; ok {
		t.Error("expected Content-Encoding stripped")
	}
	if _, ok := stripped["Content-Length"]; ok {
		t.Error("expected Content-Length stripped")
	}

	binData := []byte{0x89, 0x50, 0x4e, 0x47, 0x00, 0xff}
	bodyStr, enc := EncodePayload("image/png", binData)
	if enc != "base64" {
		t.Fatalf("expected base64 encoding for binary image, got %q", enc)
	}
	decoded, err := DecodePayload(bodyStr, enc)
	if err != nil || !bytes.Equal(decoded, binData) {
		t.Fatalf("DecodePayload mismatch: err=%v len=%d", err, len(decoded))
	}
}

func TestStoreConcurrentReadWriteUnderRace(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(Options{Dir: dir, Format: FormatYAML})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers*2)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			// Half share the same fingerprint to stress per-fingerprint locking, half are distinct.
			fp := "shared-fp-0001"
			if id%2 == 0 {
				fp = fmt.Sprintf("distinct-fp-%02d", id)
			}
			c := sampleCassette(fp, "api.openai.com", "POST", "/v1/chat/completions")
			if _, err := s.Save(context.Background(), c); err != nil {
				errs <- err
				return
			}
			if _, found, err := s.Get(context.Background(), fp); err != nil || !found {
				errs <- fmt.Errorf("Get(%s) found=%v err=%v", fp, found, err)
			}
		}(i)
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent store error: %v", err)
	}
}

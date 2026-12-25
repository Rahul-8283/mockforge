package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Rahul-8283/mockforge/redact"
	"github.com/Rahul-8283/mockforge/store"
)

func TestFixtures_ValidScrubbedCassettesAndSQLiteRoundTrip(t *testing.T) {
	fixturesDir := filepath.Join("..", "fixtures")
	entries, err := os.ReadDir(fixturesDir)
	if err != nil {
		t.Fatalf("read fixtures dir %q: %v", fixturesDir, err)
	}

	scrubber := redact.New()
	st, err := store.Open(store.Options{Dir: t.TempDir(), Format: store.FormatYAML})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	var loaded int
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext != ".yaml" && ext != ".yml" && ext != ".json" {
			continue
		}
		loaded++

		fullPath := filepath.Join(fixturesDir, entry.Name())
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			t.Fatalf("read fixture %s: %v", entry.Name(), err)
		}
		if scrubber.ContainsSecret(string(raw)) {
			t.Fatalf("fixture %s contains an unredacted secret pattern", entry.Name())
		}

		formatHint := store.FormatYAML
		if ext == ".json" {
			formatHint = store.FormatJSON
		}
		c, err := store.UnmarshalCassette(raw, formatHint)
		if err != nil {
			t.Fatalf("UnmarshalCassette(%s): %v", entry.Name(), err)
		}
		if c.Version != 1 || c.Fingerprint == "" || c.Host == "" || !c.Scrubbed {
			t.Fatalf("fixture %s missing required cassette metadata: %+v", entry.Name(), c)
		}
		if c.Response.Streaming && len(c.Response.Chunks) == 0 {
			t.Fatalf("streaming fixture %s must define at least one chunk", entry.Name())
		}

		if _, err := st.Save(context.Background(), c); err != nil {
			t.Fatalf("st.Save(%s): %v", entry.Name(), err)
		}
		got, found, err := st.Get(context.Background(), c.Fingerprint)
		if err != nil || !found {
			t.Fatalf("st.Get(%s): found=%v err=%v", c.Fingerprint, found, err)
		}
		if got.Host != c.Host || got.Response.Status != c.Response.Status || len(got.Response.Chunks) != len(c.Response.Chunks) {
			t.Fatalf("round-trip mismatch for fixture %s", entry.Name())
		}
	}

	if loaded < 2 {
		t.Fatalf("expected at least 2 sample cassette fixtures in test/fixtures/, got %d", loaded)
	}
}

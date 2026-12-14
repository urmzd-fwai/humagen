package spec

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/urmzd/humagen/pkg/drive"
)

// memory.search_cache_bytes left out stays out, so the drive keeps its own
// default; it is refused when negative, read as the reference writes it, and
// written whole, so what humagen writes it reads back.
func TestMemorySearchCache(t *testing.T) {
	var s System
	s.Defaults()
	if s.Spec.Memory.SearchCacheBytes != 0 {
		t.Fatalf("left out = %d, want 0 for drive.DefaultSearchCache", s.Spec.Memory.SearchCacheBytes)
	}
	if err := (Memory{SearchCacheBytes: -1}).check(); err == nil {
		t.Fatal("a negative cache was accepted")
	}
	if err := (Memory{SearchCacheBytes: 1 << 30}).check(); err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, b := range regexp.MustCompile("(?s)```yaml\n(.*?)```").FindAllStringSubmatch(string(doc), -1) {
		all = append(all, b[1])
	}
	path := filepath.Join(t.TempDir(), "humagen.yaml")
	writeFile(t, path, strings.Join(all, "---\n"))
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.System.Spec.Memory.SearchCacheBytes; got != 256<<20 {
		t.Fatalf("the example's memory.search_cache_bytes = %d", got)
	}
	s.Spec.Memory.SearchCacheBytes = 2 * drive.DefaultSearchCache
	b, err := Marshal(Config{System: s})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "search_cache_bytes: 268435456\n") {
		t.Fatalf("written as:\n%s", b)
	}
	writeFile(t, path, string(b))
	if back, err := Load(path); err != nil || back.System.Spec.Memory.SearchCacheBytes != 2*drive.DefaultSearchCache {
		t.Fatalf("read back %+v, %v", back.System.Spec.Memory, err)
	}
}

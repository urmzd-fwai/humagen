package spec

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/urmzd/humagen/pkg/drive"
)

// memory.search_cache_bytes is left out as the drive's default, refused when
// negative, and the reference's example reads as written.
func TestMemorySearchCache(t *testing.T) {
	var s System
	s.Defaults()
	if s.Spec.Memory.SearchCacheBytes != drive.DefaultSearchCache {
		t.Fatalf("left out = %d", s.Spec.Memory.SearchCacheBytes)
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
}

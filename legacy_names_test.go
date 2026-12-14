package humagen

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// namesLegacy reports whether s says a name from before the Humagen rename,
// in any case: saige, the SDK's old name, or fiber, the old runtime's.
func namesLegacy(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "saige") || strings.Contains(s, "fiber")
}

// legacyAllowance is one file that may still say a legacy name. With no
// token the whole file may say the names; with a token, only that exact
// string may.
type legacyAllowance struct {
	path  string
	token string
	why   string
}

// legacyAllowed lists every place a legacy name may stay, with why. Stored
// data still holds the names, so the code that reads that data keeps them,
// and history keeps what it said.
var legacyAllowed = []legacyAllowance{
	{path: "CHANGELOG.md", why: "release history, written by the release tool"},
	{path: "internal/app/migrate_legacy_postgres.go", why: "renames the fiber_* tables of a database from before the rename"},
	{path: "internal/app/migrate_legacy_postgres_test.go", why: "builds fiber_* tables to test that rename"},
	{path: "internal/app/ownership_inventory.go", why: "reads the fiber_* tables of a restore taken before the rename"},
	{path: "internal/app/ownership_inventory_test.go", why: "builds fiber_* tables to test that read"},
	{path: "pkg/agents/rehash.go", why: "rewrites policy hashes stored under the fiber/policy/v1 domain"},
	{path: "pkg/agents/rehash_test.go", why: "computes the fiber/policy/v1 hashes those records carry"},
	{path: "pkg/agents/testdata/legacy_records.json", why: "agent definitions the old SDK stored, byte for byte, with apiVersion saige/v1"},
	{path: "internal/wire/legacy_names_test.go", why: "proves a stored saige/v1 agent definition still loads"},
	{path: "pkg/journal/legacy_names_test.go", why: "proves a stored run.failed row whose error names fiber still reads"},
	{path: "internal/runschema/legacy_names_test.go", why: "proves a ledger run recorded under fiber activity names still reads"},
	{path: "legacy_names_test.go", why: "this guard names what it guards"},
	{path: "docs/guides/upgrading.md", why: "upgrade steps off the old SDK import path, the fiber_* tables and the humagen/saige trace scope"},
	{path: "docs/reference/spec.md", token: "saige/v1", why: "the apiVersion stored definitions carry, which Humagen still writes for one release"},
	{path: "docs/rfcs/0006-replicas-and-durable-bus.md", why: "historical record of where orchestration moved"},
	{path: "deploy/data-guard/testdata/review_request.json", why: "a recorded review request, kept byte for byte as the detector's regression input"},
	{path: "api/openapi.yaml", token: "saige_accounting_id", why: "the SDK's UsageCall wire field; the contract mirrors what the server sends until the SDK renames it"},
	{path: "packages/client/src/generated/types.ts", token: "saige_accounting_id", why: "generated from api/openapi.yaml"},
}

// legacyUnchecked are files the guard skips, with why.
var legacyUnchecked = map[string]string{
	"go.sum":         "checksums, where the letters can occur by chance",
	"pnpm-lock.yaml": "integrity hashes, where the letters can occur by chance",
}

// The legacy names stay out of live code, docs and fixtures, in file paths
// and in content. A new mention fails here; a place that must keep one is
// added to legacyAllowed with its reason. An allowance that no longer
// matches anything fails too, so the list only shrinks.
func TestLegacyNamesStayRetired(t *testing.T) {
	out, err := exec.Command("git", "ls-files", "-z").Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	used := make([]bool, len(legacyAllowed))
	for _, path := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		if _, skip := legacyUnchecked[path]; path == "" || skip {
			continue
		}
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue // deleted in the working tree
		} else if err != nil {
			t.Fatal(err)
		}
		if !info.Mode().IsRegular() {
			continue // a link is checked where it points
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		whole := -1
		tokens := map[int]string{}
		for i, a := range legacyAllowed {
			switch {
			case a.path != path:
			case a.token == "":
				whole = i
			default:
				tokens[i] = a.token
			}
		}
		if whole >= 0 {
			used[whole] = used[whole] || namesLegacy(text)
			continue
		}
		if namesLegacy(path) {
			t.Errorf("%s: the path names saige or fiber", path)
		}
		if strings.IndexByte(text, 0) >= 0 || !namesLegacy(text) {
			continue // binary, or nothing to check
		}
		for n, line := range strings.Split(text, "\n") {
			if !namesLegacy(line) {
				continue
			}
			for i, tok := range tokens {
				if strings.Contains(line, tok) {
					used[i] = true
					line = strings.ReplaceAll(line, tok, "")
				}
			}
			if namesLegacy(line) {
				t.Errorf("%s:%s names saige or fiber; use the current name, or add the place to legacyAllowed with why", path, strconv.Itoa(n+1))
			}
		}
	}
	for i, a := range legacyAllowed {
		if !used[i] {
			t.Errorf("legacyAllowed lists %s %q, which no longer names saige or fiber there; remove the entry", a.path, a.token)
		}
	}
}

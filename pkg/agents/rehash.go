package agents

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/urmzd/humagen-sdk/orchestration/definition"
	"github.com/urmzd/humagen/pkg/state"
)

// legacyPolicyDomain is the domain definition.Policy.Hash used before
// humagen-sdk #230 renamed it to definition.PolicyDomain. Only the domain
// changed: the policy is encoded the same way under both.
const legacyPolicyDomain = "fiber/policy/v1"

// rehashed marks, in the tenant "", that every policy hash an older release
// stored under legacyPolicyDomain has been rewritten under
// definition.PolicyDomain.
const rehashed = "rehashed:v1"

// policyHash is definition.Policy.Hash under domain: sha256 over the domain,
// a zero byte and the normalized policy's JSON.
func policyHash(domain string, p definition.Policy) string {
	raw, err := json.Marshal(p.Normalize())
	if err != nil {
		// A Policy is strings, bools and maps of strings: it always encodes.
		panic(fmt.Sprintf("agents: encode policy: %v", err))
	}
	h := sha256.New()
	h.Write([]byte(domain))
	h.Write([]byte{0})
	h.Write(raw)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// outcome is what rehashing did to one stored record.
type outcome int

const (
	// skipped is a head with no latest version: there is no hash to check.
	skipped outcome = iota
	current
	rewritten
	// unexplained is a hash that is neither the current nor the legacy hash
	// of the record's policy, or a record that does not decode. It is left
	// as it is: rewriting it would bless a record that was changed by hand.
	unexplained
)

// tally is how many records of one kind one pass found in each outcome.
type tally struct{ rewritten, current, unexplained int }

// rehashCounts is what one pass found, versions and heads apart.
type rehashCounts struct{ versions, heads tally }

func (n rehashCounts) total() int {
	return n.versions.rewritten + n.versions.current + n.versions.unexplained +
		n.heads.rewritten + n.heads.current + n.heads.unexplained
}

// rehash gives every stored version, and every head's latest version, the
// policy hash definition.PolicyDomain gives its policy, the first time any
// process opens the store after the domain changed. The resolver hashes the
// policy again and does not trust the stored hash (humagen-sdk #273), so a
// version with the legacy hash still passes its pin check. It is marked
// stale (definition.Loaded.PolicyHashStale), and the runtime warns on every
// run that pins it until the pass rewrites the hash.
//
// A process that opens the store at the same time makes the same pass: each
// record is rewritten at the version it was read, so one writer rewrites it
// and the other reads it again and finds it current.
func (s *Store) rehash() error {
	if _, err := s.heads.Lookup("", rehashed); err == nil {
		return nil
	} else if !errors.Is(err, state.ErrNotFound) {
		return err
	}
	n, err := s.rehashAll()
	if err != nil {
		return err
	}
	if n.total() > 0 {
		s.log.Info("agents: policy hashes moved to the current domain",
			"domain", definition.PolicyDomain, "legacy_domain", legacyPolicyDomain,
			"versions_rewritten", n.versions.rewritten, "heads_rewritten", n.heads.rewritten,
			"versions_already_current", n.versions.current, "heads_already_current", n.heads.current,
			"versions_unexplained", n.versions.unexplained, "heads_unexplained", n.heads.unexplained)
	}
	o, err := op("", rehashed, head{}, state.Missing)
	if err != nil {
		return err
	}
	if err := s.write(o); err != nil && !errors.Is(err, state.ErrConflict) {
		return err
	}
	return nil
}

// rehashAll makes one pass over every tenant's versions and heads. Running
// it again changes nothing.
func (s *Store) rehashAll() (rehashCounts, error) {
	var n rehashCounts
	c, cancel := ctx()
	recs, err := s.st.Load(c, VersionsNamespace)
	cancel()
	if err != nil {
		return n, err
	}
	for _, r := range recs {
		if r.Tenant == "" {
			continue
		}
		got, rec, err := s.rehashOne(r)
		if err != nil {
			return n, fmt.Errorf("%q/%q: %w", r.Tenant, r.Key, err)
		}
		t := &n.versions
		if strings.HasPrefix(r.Key, headPrefix) {
			t = &n.heads
		}
		switch got {
		case current:
			t.current++
		case rewritten:
			t.rewritten++
		case unexplained:
			t.unexplained++
			s.log.Warn("agents: a stored policy hash is neither the current nor the legacy hash of its policy; left as it is",
				"tenant", r.Tenant, "key", r.Key, "agent", rec.Name+"@"+rec.Version,
				"stored", rec.PolicyHash, "want", rec.Policy.Hash())
		}
	}
	return n, nil
}

// rehashOne checks one record and rewrites it, at the version it was read,
// when its hash is the legacy one. When another writer moved the record
// first, it reads it again and checks again. It returns the record checked:
// the version, or the head's latest version.
func (s *Store) rehashOne(r state.Record) (outcome, definition.Record, error) {
	var (
		got outcome
		rec definition.Record
	)
	err := state.Retry(func() error {
		var fixed []byte
		got, rec, fixed = rehashValue(r.Key, r.Value)
		if got != rewritten {
			return nil
		}
		err := s.write(state.PutAt(r.Tenant, r.Key, fixed, r.Version))
		if !errors.Is(err, state.ErrConflict) {
			return err
		}
		c, cancel := ctx()
		defer cancel()
		fresh, lerr := s.st.Lookup(c, VersionsNamespace, r.Tenant, r.Key)
		if lerr != nil {
			return lerr
		}
		r = fresh
		return state.ErrConflict
	})
	return got, rec, err
}

// rehashValue decides what to do with one stored value: a version, or a
// head whose latest version is checked. When the hash is the legacy one it
// returns the value with that hash replaced and every other member as it
// was stored.
func rehashValue(key string, raw []byte) (outcome, definition.Record, []byte) {
	if !strings.HasPrefix(key, headPrefix) {
		return rehashRecord(raw)
	}
	var h map[string]json.RawMessage
	if err := json.Unmarshal(raw, &h); err != nil {
		return unexplained, definition.Record{}, nil
	}
	latest, ok := h["latest"]
	if !ok {
		return skipped, definition.Record{}, nil
	}
	got, rec, fixed := rehashRecord(latest)
	if got == unexplained && rec.Name == "" && rec.PolicyHash == "" {
		// A head that holds no version yet.
		return skipped, rec, nil
	}
	if got != rewritten {
		return got, rec, nil
	}
	h["latest"] = fixed
	out, err := json.Marshal(h)
	if err != nil {
		return unexplained, rec, nil
	}
	return rewritten, rec, out
}

// rehashRecord is rehashValue for one definition.Record. Its policy is
// decoded as the resolver decodes it: Get unmarshals the record, and Parse
// normalizes the policy before Verify hashes it, as Hash does too.
func rehashRecord(raw []byte) (outcome, definition.Record, []byte) {
	var rec definition.Record
	if err := json.Unmarshal(raw, &rec); err != nil {
		return unexplained, rec, nil
	}
	want := rec.Policy.Hash()
	switch rec.PolicyHash {
	case want:
		return current, rec, nil
	case policyHash(legacyPolicyDomain, rec.Policy):
	default:
		return unexplained, rec, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return unexplained, rec, nil
	}
	hash, err := json.Marshal(want)
	if err != nil {
		return unexplained, rec, nil
	}
	fields["policy_hash"] = hash
	out, err := json.Marshal(fields)
	if err != nil {
		return unexplained, rec, nil
	}
	return rewritten, rec, out
}

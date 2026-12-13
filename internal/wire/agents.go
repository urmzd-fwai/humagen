package wire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/definition"
	"github.com/urmzd/humagen/pkg/agents"
	"github.com/urmzd/humagen/pkg/state"
)

// Page is one page of a listing.
type Page struct {
	Size  int
	Token string
}

// MaxPageSize bounds a page of agents.
const MaxPageSize = 500

// AgentCatalog is how Humagen reads agent definitions.
type AgentCatalog interface {
	// Get returns one revision, or the latest with rev 0.
	Get(ctx context.Context, tenant, name string, rev int) (Revision, error)
	// List returns a page of the tenant's latest revisions.
	List(ctx context.Context, tenant string, page Page) ([]Revision, string, error)
	// History returns every revision of one agent, oldest first.
	History(ctx context.Context, tenant, name string) ([]Revision, error)
}

// AgentStore keeps every revision of every agent definition. Revision N is
// the SDK definition at version N.0.0.
type AgentStore interface {
	AgentCatalog
	// Create writes revision 1 of a new agent, or the next revision of a
	// deleted one.
	Create(ctx context.Context, tenant string, spec AgentSpec, by string) (Revision, error)
	// Revise writes the next revision. expectedRev 0 skips the check.
	Revise(ctx context.Context, tenant string, spec AgentSpec, expectedRev int, by string) (Revision, error)
	// Delete retires an agent. Its revisions stay readable.
	Delete(ctx context.Context, tenant, name string, expectedRev int) error
	// Retire retires an agent for good: its revisions stay readable and its
	// name stays taken (ErrRetired on a create).
	Retire(ctx context.Context, tenant, name string, expectedRev int, by string) error
	// Resolver pins a run's definition from the store.
	Resolver() *definition.Resolver
}

// Errors a store or a definition reports.
var (
	ErrNotFound = errors.New("registry: not found")
	ErrExists   = errors.New("registry: already exists")
	ErrConflict = errors.New("registry: conflict")
	// ErrRetired reports a name a person retired: it stays taken.
	ErrRetired     = errors.New("registry: retired")
	ErrInvalidPage = errors.New("registry: invalid")
)

// Agents is an AgentStore over SDK definitions in pkg/agents.
type Agents struct {
	*DefinitionCatalog
	src       *agents.Store
	providers []string
	// accept admits a provider outside providers: one added while the
	// server runs. Nil admits none.
	accept func(string) bool
	now    func() time.Time
	// wrote is told the tenant of every write: a create, a revision, a
	// deletion or a retirement, made or attempted (OnWrite).
	wrote atomic.Pointer[func(tenant string)]
}

var _ AgentStore = (*Agents)(nil)

// OnWrite has fn told the tenant of every write to its agents through this
// store, after the write, whether it was taken or refused. It replaces any
// fn set before.
func (a *Agents) OnWrite(fn func(tenant string)) { a.wrote.Store(&fn) }

func (a *Agents) written(tenant string) {
	if fn := a.wrote.Load(); fn != nil && *fn != nil {
		(*fn)(tenant)
	}
}

// NewAgents returns a store over src that accepts the named providers.
func NewAgents(src *agents.Store, providers ...string) *Agents {
	if len(providers) == 0 {
		providers = KnownProviders()
	}
	return &Agents{DefinitionCatalog: NewDefinitionCatalog(src), src: src, providers: providers, now: time.Now}
}

// NewMemoryAgents is an agent store held in memory.
func NewMemoryAgents(providers ...string) *Agents { return NewMemoryAgentsAccepting(nil, providers...) }

// NewMemoryAgentsAccepting is NewMemoryAgents that also admits any provider
// accept reports, such as one an administrator adds while the server runs.
func NewMemoryAgentsAccepting(accept func(string) bool, providers ...string) *Agents {
	if len(providers) == 0 {
		providers = KnownProviders()
	}
	a := NewAgents(agents.New(agents.WithChecks(definition.Checks{Providers: providers, Accept: accept})), providers...)
	a.accept = accept
	return a
}

// OpenAgents is an agent store kept in st that accepts the named providers.
func OpenAgents(st state.Store, providers ...string) (*Agents, error) {
	return OpenAgentsAccepting(st, nil, nil, providers...)
}

// OpenAgentsAccepting is OpenAgents that also admits any provider accept
// reports. log receives what the store moves when it opens; nil logs to
// slog.Default().
func OpenAgentsAccepting(st state.Store, accept func(string) bool, log *slog.Logger, providers ...string) (*Agents, error) {
	if len(providers) == 0 {
		providers = KnownProviders()
	}
	src, err := agents.Open(st, agents.WithChecks(definition.Checks{Providers: providers, Accept: accept}), agents.WithLogger(log))
	if err != nil {
		return nil, err
	}
	a := NewAgents(src, providers...)
	a.accept = accept
	return a, nil
}

// Source is the definition source the store writes, which a runtime resolves
// pins from.
func (a *Agents) Source() *agents.Store { return a.src }

// Knows reports whether a definition naming provider pins here.
func (a *Agents) Knows(provider string) bool { return slices.Contains(a.providers, provider) }

// Resolver pins definitions from the store, checked against its providers.
func (a *Agents) Resolver() *definition.Resolver {
	return definition.NewResolver(a.src, definition.Checks{Providers: a.providers, Accept: a.accept})
}

// Create implements AgentStore.
func (a *Agents) Create(ctx context.Context, tenant string, spec AgentSpec, by string) (Revision, error) {
	defer a.written(tenant)
	if tenant == "" {
		return Revision{}, fmt.Errorf("%w: no tenant", ErrInvalidAgent)
	}
	if by != "platform" {
		spec.Package = nil
	}
	spec = spec.Normalize()
	all, err := a.src.Versions(ctx, tenant, spec.Name)
	if err != nil && !errors.Is(err, definition.ErrNotFound) {
		return Revision{}, err
	}
	if len(all) > 0 {
		why, retired, err := a.src.Retired(tenant, spec.Name)
		if err != nil {
			return Revision{}, err
		}
		if !retired {
			return Revision{}, fmt.Errorf("%w: agent %q is already at revision %d", ErrExists, spec.Name, len(all))
		}
		if why.Kept {
			return Revision{}, fmt.Errorf("%w: @%s was retired, and its name stays taken so nothing it left passes to a new agent; pick another name", ErrRetired, spec.Name)
		}
		if err := a.src.Revive(ctx, tenant, spec.Name); err != nil {
			return Revision{}, err
		}
	}
	return a.write(ctx, tenant, spec, all, by)
}

// Revise implements AgentStore.
func (a *Agents) Revise(ctx context.Context, tenant string, spec AgentSpec, expectedRev int, by string) (Revision, error) {
	defer a.written(tenant)
	if expectedRev < 0 {
		return Revision{}, fmt.Errorf("%w: expected revision %d is negative", ErrInvalidAgent, expectedRev)
	}
	spec = spec.Normalize()
	if _, err := a.src.Latest(ctx, tenant, spec.Name); err != nil {
		return Revision{}, catalogErr(err)
	}
	all, err := a.src.Versions(ctx, tenant, spec.Name)
	if err != nil {
		return Revision{}, catalogErr(err)
	}
	if expectedRev != 0 && expectedRev != len(all) {
		return Revision{}, fmt.Errorf("%w: agent %q is at revision %d, not %d; re-read it and reapply the change", ErrConflict, spec.Name, len(all), expectedRev)
	}
	if by != "platform" && len(all) > 0 {
		previous, err := RevisionOf(all[len(all)-1], len(all))
		if err != nil {
			return Revision{}, err
		}
		spec.Package = previous.Spec.Package
	}
	return a.write(ctx, tenant, spec, all, by)
}

// write appends spec after the versions held, unless it is the latest's
// content again, which is no new revision.
func (a *Agents) write(ctx context.Context, tenant string, spec AgentSpec, held []definition.Record, by string) (Revision, error) {
	rev := len(held) + 1
	canonical, err := NewRevisionAccepting(spec, rev, by, a.now(), a.providers, a.accept)
	if err != nil {
		return Revision{}, err
	}
	if n := len(held); n > 0 {
		last, err := RevisionOf(held[n-1], n)
		if err == nil && last.Spec.SameContent(canonical.Spec) && (canonical.Spec.Package == nil || last.CreatedBy == by) && samePackage(last.Spec.Package, canonical.Spec.Package) {
			return last, nil
		}
	}
	rec, err := RecordOf(canonical.Spec, rev)
	if err != nil {
		return Revision{}, err
	}
	rec.Tenant, rec.CreatedBy = tenant, by
	stored, err := a.src.Put(ctx, rec)
	if err != nil {
		if errors.Is(err, definition.ErrInvalid) {
			return Revision{}, fmt.Errorf("%w: %w", ErrInvalidAgent, err)
		}
		return Revision{}, err
	}
	return RevisionOf(stored, rev)
}

// Delete implements AgentStore.
func (a *Agents) Delete(ctx context.Context, tenant, name string, expectedRev int) error {
	defer a.written(tenant)
	if expectedRev < 0 {
		return fmt.Errorf("%w: expected revision %d is negative", ErrInvalidAgent, expectedRev)
	}
	name = NormalizeName(name)
	if _, err := a.src.Latest(ctx, tenant, name); err != nil {
		return catalogErr(err)
	}
	all, err := a.src.Versions(ctx, tenant, name)
	if err != nil {
		return catalogErr(err)
	}
	if expectedRev != 0 && expectedRev != len(all) {
		return fmt.Errorf("%w: agent %q is at revision %d, not %d; re-read it before retiring it", ErrConflict, name, len(all), expectedRev)
	}
	return a.src.Retire(ctx, tenant, name, "humagen")
}

// Retire retires an agent for good: its name stays taken (agents.Store.Keep).
// expectedRev, when not 0, is the revision the caller read.
func (a *Agents) Retire(ctx context.Context, tenant, name string, expectedRev int, by string) error {
	defer a.written(tenant)
	if expectedRev < 0 {
		return fmt.Errorf("%w: expected revision %d is negative", ErrInvalidAgent, expectedRev)
	}
	name = NormalizeName(name)
	if _, err := a.src.Latest(ctx, tenant, name); err != nil {
		return catalogErr(err)
	}
	all, err := a.src.Versions(ctx, tenant, name)
	if err != nil {
		return catalogErr(err)
	}
	if expectedRev != 0 && expectedRev != len(all) {
		return fmt.Errorf("%w: agent %q is at revision %d, not %d; re-read it before retiring it", ErrConflict, name, len(all), expectedRev)
	}
	return a.src.Keep(ctx, tenant, name, by)
}

// RecordOf converts a spec to the SDK definition stored as revision rev.
func RecordOf(spec AgentSpec, rev int) (definition.Record, error) {
	raw, err := json.Marshal(spec)
	if err != nil {
		return definition.Record{}, err
	}
	var old definition.AgentSpec
	if err := json.Unmarshal(raw, &old); err != nil {
		return definition.Record{}, err
	}
	rec, err := definition.FromAgentSpec(old, rev)
	if err != nil {
		var names *definition.NameError
		if errors.As(err, &names) {
			return definition.Record{}, fmt.Errorf("%w: %w", ErrInvalidAgent, err)
		}
		return definition.Record{}, fmt.Errorf("%w: %w", ErrInvalidAgent, err)
	}
	// What the Humagen SDK's format has no field for goes in its metadata extension,
	// without rewriting files from before it was used.
	var metadata []string
	if spec.Package != nil {
		name, _ := json.Marshal(spec.Package.Name)
		version, _ := json.Marshal(spec.Package.Version)
		metadata = append(metadata, "  humagen_package: "+string(name), "  humagen_package_version: "+string(version))
	}
	if effort := strings.ToLower(strings.TrimSpace(spec.Effort)); effort != "" {
		value, _ := json.Marshal(effort)
		metadata = append(metadata, "  humagen_effort: "+string(value))
	}
	// Each fallback's effort, in the fallbacks' order, as one JSON string:
	// the SDK's metadata holds strings.
	if efforts := fallbackEfforts(spec.Fallbacks); efforts != nil {
		list, _ := json.Marshal(efforts)
		value, _ := json.Marshal(string(list))
		metadata = append(metadata, "  humagen_fallback_efforts: "+string(value))
	}
	if spec.MaxSteps != 0 {
		// The Humagen SDK's metadata holds strings.
		metadata = append(metadata, "  humagen_max_steps: \""+strconv.Itoa(spec.MaxSteps)+"\"")
	}
	if spec.Output != nil {
		schema, _ := json.Marshal(string(normalizeOutput(spec.Output).Schema))
		metadata = append(metadata, "  humagen_output_schema: "+string(schema))
	}
	if r := spec.Normalize().Review; r.Approve != "" {
		value, _ := json.Marshal(r.Approve)
		metadata = append(metadata, "  humagen_review_approve: "+string(value))
	}
	if r := spec.Normalize().Review; r.BlockOn != "" {
		value, _ := json.Marshal(r.BlockOn)
		metadata = append(metadata, "  humagen_review_block_on: "+string(value))
	}
	if skills := normalizeSkills(spec.Skills); skills != nil {
		loadable, _ := json.Marshal(strings.Join(skills.Loadable, ","))
		metadata = append(metadata, "  humagen_skills_loadable: "+string(loadable))
	}
	if len(spec.Workflows) > 0 {
		workflowJSON, err := json.Marshal(spec.Workflows)
		if err != nil {
			return definition.Record{}, err
		}
		value, _ := json.Marshal(string(workflowJSON))
		metadata = append(metadata, "  humagen_workflows: "+string(value))
	}
	if len(metadata) > 0 {
		rec.Content = strings.Replace(rec.Content, "---\n", "---\nmetadata:\n"+strings.Join(metadata, "\n")+"\n", 1)
	}
	return rec, nil
}

func samePackage(a, b *PackageBase) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// Policy is what a definition says about who it calls and who acts for it.
type Policy struct {
	Access       Access
	Approvals    []string
	Approvers    []string
	SelfApproval bool
	Answerers    []string
	TaggedOnly   bool
}

// PolicyOf reads a definition's policy fields.
func PolicyOf(spec AgentSpec) Policy {
	return Policy{
		Access: spec.Access, Approvals: spec.Approvals, Approvers: spec.Approvers,
		SelfApproval: spec.SelfApproval, Answerers: spec.Answerers, TaggedOnly: spec.TaggedOnly,
	}
}

// RevOf reads the revision number a definition version holds: N for N.0.0.
func RevOf(version string) int {
	major, _, _ := strings.Cut(version, ".")
	n := 0
	for _, c := range major {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// VersionOf is the definition version revision rev is stored as: "N.0.0".
func VersionOf(rev int) string {
	if rev <= 0 {
		return ""
	}
	return strconv.Itoa(rev) + ".0.0"
}

// fallbackEfforts is each fallback's effort in order, or nil when none has one.
func fallbackEfforts(fallbacks []ModelRef) []string {
	if !slices.ContainsFunc(fallbacks, func(fb ModelRef) bool { return strings.TrimSpace(fb.Effort) != "" }) {
		return nil
	}
	out := make([]string, len(fallbacks))
	for i, fb := range fallbacks {
		out[i] = strings.ToLower(strings.TrimSpace(fb.Effort))
	}
	return out
}

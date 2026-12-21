package platform

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen/internal/computer"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/images"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
)

// A computer belongs to one person in one session. Its lifetime covers many
// connections. Neither the session's scratch files nor an agent's memory is
// mounted or copied back. Only a side thread can have a computer its own
// agent may operate, and that takes a separate choice at creation.
const (
	computerTTL        = time.Hour
	computerReview     = 5 * time.Second
	maxOwnerComputers  = 4
	maxTenantComputers = 32
)

// ComputerClass is an operator-approved set of limits for a computer.
type ComputerClass struct {
	Name      string `json:"name"`
	CPUMillis int64  `json:"cpuMillis"`
	MemoryMiB int64  `json:"memoryMiB"`
	DiskMiB   int64  `json:"diskMiB"`
	PIDs      int64  `json:"pids"`
}

// A deployment that offers additional sizes selects the leaser for the
// complete approved class, including its bounds, on each new computer.
type computerClassLeaser interface {
	ComputerClasses() []ComputerClass
	LeaseComputer(context.Context, isolation.Request, ComputerClass) (isolation.Instance, error)
}

// ComputerClasses lists optional sizes in the operator's display order.
func (p *Platform) ComputerClasses() []ComputerClass {
	if l, ok := p.cfg.Sandbox.Leaser.(computerClassLeaser); ok && p.PersonCommands() {
		return append([]ComputerClass{}, l.ComputerClasses()...)
	}
	return []ComputerClass{}
}

func (p *Platform) computerLeaser(name string) (isolation.Leaser, *ComputerClass, error) {
	if name == "" {
		return p.cfg.Sandbox.Leaser, nil, nil
	}
	if l, ok := p.cfg.Sandbox.Leaser.(computerClassLeaser); ok {
		for _, class := range l.ComputerClasses() {
			if class.Name == name {
				return isolation.LeaserFunc(func(ctx context.Context, req isolation.Request) (isolation.Instance, error) {
					return l.LeaseComputer(ctx, req, class)
				}), &class, nil
			}
		}
	}
	return nil, nil, fmt.Errorf("%w: choose an available computer size", ErrSandbox)
}

// ComputerInput selects an approved image by ID. Empty uses the session's
// selection. Omit Agent for a computer only the person can operate.
type ComputerInput struct {
	Class string `json:"class,omitempty"`
	Name  string `json:"name,omitempty"`
	Image string `json:"image,omitempty"`
	Agent bool   `json:"agent,omitempty"`
}

// Computer is a live lease's private description. No service address, login
// material, command history or browser state is part of the record.
type Computer struct {
	Resources  *ComputerClass `json:"resources,omitempty"`
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Image      string         `json:"image"`
	Digest     string         `json:"digest"`
	CreatedAt  time.Time      `json:"createdAt"`
	ExpiresAt  time.Time      `json:"expiresAt"`
	SSHHostKey string         `json:"sshHostKey"`
	Agent      bool           `json:"agent"`
}

type computerRecord struct {
	Computer
	Owner   string `json:"owner"`
	Session string `json:"session"`
	Ready   bool   `json:"ready"`
}

// One capped, versioned directory per tenant reserves capacity across API
// replicas before a slow image pull. A stop may land on any replica. Only
// the process with the actual SDK lease can attach to it. Losing that
// process never recreates a different instance behind an existing ID.
type computerRegistry struct {
	once      sync.Once
	directory *state.Table[[]computerRecord]
	mu        sync.Mutex
	closed    bool
	live      map[string]*computerLease
	wait      sync.WaitGroup
}

type computerLease struct {
	record    computerRecord
	who       auth.Principal
	project   string
	egress    []string
	lifetime  context.Context
	cancel    context.CancelFunc
	instance  isolation.Instance
	terminals *computer.Terminals
	done      chan struct{}
}

func (p *Platform) computerDirectory() *state.Table[[]computerRecord] {
	r := &p.computers
	r.once.Do(func() {
		st := p.sharedState()
		if st == nil {
			st = state.NewMemory()
		}
		r.directory = state.NewTable[[]computerRecord](st, "computers")
	})
	return r.directory
}

func (r *computerRegistry) shutdown() {
	r.mu.Lock()
	r.closed = true
	for _, lease := range r.live {
		lease.cancel()
	}
	r.mu.Unlock()
	r.wait.Wait()
}

func (r *computerRegistry) find(tenant, owner, session, id string) *computerLease {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.live[id]
	if c == nil || c.who.Tenant != tenant || c.record.Owner != owner || c.record.Session != session {
		return nil
	}
	return c
}

func (p *Platform) reserveComputer(tenant string, entry computerRecord) error {
	_, err := p.computerDirectory().Update(tenant, "leases", func(records []computerRecord, _ bool) ([]computerRecord, error) {
		now := p.now()
		records = slices.DeleteFunc(records, func(r computerRecord) bool { return !r.ExpiresAt.After(now) })
		count := 0
		for _, r := range records {
			if r.Owner == entry.Owner {
				count++
			}
		}
		if count >= maxOwnerComputers || len(records) >= maxTenantComputers {
			return nil, fmt.Errorf("%w: stop a computer before starting another", ErrWorkspaceBusy)
		}
		return append(records, entry), nil
	})
	return err
}

// changeComputer publishes a new lease or revokes one. A late start cannot
// put back a reservation that was already revoked or expired.
func (p *Platform) changeComputer(tenant, owner, session, id string, ready *Computer) error {
	_, err := p.computerDirectory().Update(tenant, "leases", func(records []computerRecord, _ bool) ([]computerRecord, error) {
		for i, r := range records {
			if r.ID == id && r.Owner == owner && r.Session == session {
				if ready == nil {
					return slices.Delete(records, i, i+1), nil
				}
				if !r.ExpiresAt.After(p.now()) {
					break
				}
				records[i].Ready, records[i].Computer = true, *ready
				return records, nil
			}
		}
		return nil, threads.ErrNotFound
	})
	return err
}

// computerSession admits only a current, ordinary session participant who
// can also post. No idle check: computer files and turns are independent.
func (p *Platform) computerSession(ctx context.Context, who auth.Principal, id string) (threads.Thread, error) {
	if err := ctx.Err(); err != nil {
		return threads.Thread{}, err
	}
	if who.Tenant == "" || who.Subject == "" || who.Kind != auth.User || !who.Can(auth.RunsWrite) {
		return threads.Thread{}, auth.ErrForbidden
	}
	if p.cfg.RequirePrimaryPerson && p.People.RequireActive(ctx, who.Tenant, who.Subject) != nil {
		return threads.Thread{}, auth.ErrForbidden
	}
	if !p.Seer(who).Ordinary().Session(id) {
		return threads.Thread{}, threads.ErrNotFound
	}
	th, err := p.Threads.Get(who.Tenant, id)
	if err != nil || th.Session == nil || th.Archive != nil {
		return threads.Thread{}, threads.ErrNotFound
	}
	if err := p.MayPost(who, Place{Project: th.Project, Thread: id}); err != nil {
		return threads.Thread{}, err
	}
	if !p.PersonCommands() {
		return threads.Thread{}, ErrUnisolated
	}
	return th, nil
}

// computerPolicy resolves the effective egress ceiling without loading a
// person's accounts. No connector compartment or unrestricted network.
func (p *Platform) computerPolicy(who auth.Principal, th threads.Thread, image string, agent bool) (images.Image, []string, error) {
	if agent && (!threads.Side(th) || th.CreatedBy != who.Subject || th.Session.Agent == "") {
		return images.Image{}, nil, auth.ErrForbidden
	}
	var img images.Image
	if image != images.Default {
		var err error
		img, err = p.Images.Get(who.Tenant, image)
		if err != nil || !p.imagesOn() || !p.imageAllowed(img) || img.Status != images.Ready || img.Digest == "" {
			return images.Image{}, nil, ErrImageGone
		}
	}
	tree := p.Projects.Tree(who.Tenant)
	if project, ok := tree.Get(th.Project); !ok || project.Archived {
		return images.Image{}, nil, auth.ErrForbidden
	}
	hosts := []string{}
	if p.cfg.Sandbox.Egress {
		policy, err := p.resolveSettings(who.Tenant, th.Project, tree.Ancestors(th.Project), who.Subject)
		if err != nil {
			return images.Image{}, nil, err
		}
		hosts = policy.Ceilings.EgressHosts()
	}
	return img, hosts, nil
}

// ListComputers only returns the caller's own computers in this session.
func (p *Platform) ListComputers(ctx context.Context, who auth.Principal, session string) ([]Computer, error) {
	if _, err := p.computerSession(ctx, who, session); err != nil {
		return nil, err
	}
	out := []Computer{}
	item, err := p.computerDirectory().Lookup(who.Tenant, "leases")
	if errors.Is(err, state.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	now := p.now()
	for _, r := range item.Value {
		if r.Ready && r.Session == session && r.Owner == who.Subject && r.ExpiresAt.After(now) {
			out = append(out, r.Computer)
		}
	}
	return out, nil
}

func computerAudit(action string, who auth.Principal, session, id string) audit.Change {
	return audit.Change{Action: "session.computer." + action, Resource: "computer", ID: id, Thread: session, Subject: who.Subject, Scope: "personal", Rule: string(auth.RunsWrite)}
}

// StartComputer keeps an isolated SDK instance alive independently of the
// HTTP request. Starting (including capacity waits) is still cancellable.
func (p *Platform) StartComputer(ctx context.Context, who auth.Principal, session string, in ComputerInput) (_ Computer, err error) {
	th, err := p.computerSession(ctx, who, session)
	if err != nil {
		return Computer{}, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = "Computer"
	}
	if images.CheckName(in.Name) != nil || strings.ContainsFunc(in.Name, unicode.IsControl) {
		return Computer{}, fmt.Errorf("%w: use a name of at most 60 characters on one line", ErrSandbox)
	}
	if in.Image == "" {
		in.Image = th.Session.Image
		if in.Image == "" {
			in.Image = images.Default
		}
	}
	img, hosts, err := p.computerPolicy(who, th, in.Image, in.Agent)
	if err != nil {
		return Computer{}, err
	}
	leaser, resources, err := p.computerLeaser(in.Class)
	if err != nil {
		return Computer{}, err
	}
	var token [16]byte
	_, _ = rand.Read(token[:])
	now := p.now().UTC()
	info := Computer{
		ID: "pc-" + hex.EncodeToString(token[:]), Name: in.Name, Image: in.Image, Digest: img.Digest,
		Resources: resources, Agent: in.Agent, CreatedAt: now, ExpiresAt: now.Add(computerTTL),
	}
	record := computerRecord{Computer: info, Session: session, Owner: who.Subject}
	who.AuditRead = nil // Never retain an HTTP request in a live lease.
	attempt, err := p.BeginAudit(who, computerAudit("start", who, session, info.ID))
	if err != nil {
		return Computer{}, err
	}
	defer func() {
		if ferr := attempt.Finish(err); ferr != nil {
			p.LogAuditCompletionFailure(ferr)
		}
	}()
	r := &p.computers
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return Computer{}, ErrSandboxUnavailable
	}
	r.wait.Add(1)
	r.mu.Unlock()
	if err = p.reserveComputer(who.Tenant, record); err != nil {
		r.wait.Done()
		return Computer{}, err
	}
	life, cancel := context.WithTimeout(context.Background(), computerTTL)
	c := &computerLease{record: record, who: who, project: th.Project, egress: hosts, lifetime: life, cancel: cancel, done: make(chan struct{})}
	defer func() {
		if err != nil {
			p.releaseComputer(c)
		}
	}()
	start, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	c.instance, err = p.leaserWithImage(leaser, who.Tenant, img, nil).Lease(start, isolation.Request{Tenant: who.Tenant, Run: info.ID, Egress: hosts})
	if err != nil {
		return Computer{}, ErrSandboxUnavailable
	}
	if err = p.reviewComputer(ctx, who, c); err != nil {
		return Computer{}, err
	}
	c.terminals = computer.NewTerminals(life, c.instance)
	info.SSHHostKey = c.terminals.HostKey()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return Computer{}, ErrSandboxUnavailable
	}
	if r.live == nil {
		r.live = map[string]*computerLease{}
	}
	r.live[info.ID] = c
	r.mu.Unlock()
	if err = p.changeComputer(who.Tenant, who.Subject, session, info.ID, &info); err != nil {
		return Computer{}, err
	}
	go p.watchComputer(c)
	return info, nil
}

func (p *Platform) releaseComputer(c *computerLease) {
	r := &p.computers
	defer r.wait.Done()
	defer close(c.done)
	c.cancel()
	r.mu.Lock()
	delete(r.live, c.record.ID)
	r.mu.Unlock()
	if c.instance != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := c.instance.Close(ctx)
		cancel()
		if err != nil {
			p.log.Warn("computer: closing a lease", "id", c.record.ID, "error", err)
		}
	}
	if err := p.changeComputer(c.who.Tenant, c.who.Subject, c.record.Session, c.record.ID, nil); err != nil && !errors.Is(err, threads.ErrNotFound) {
		p.log.Warn("computer: removing a lease", "id", c.record.ID, "error", err)
	}
}

func (p *Platform) reviewComputer(ctx context.Context, who auth.Principal, c *computerLease) error {
	if c.lifetime.Err() != nil || !c.record.ExpiresAt.After(p.now()) {
		return threads.ErrNotFound
	}
	th, err := p.computerSession(ctx, who, c.record.Session)
	if err != nil {
		return err
	}
	_, hosts, err := p.computerPolicy(who, th, c.record.Image, c.record.Agent)
	if err != nil {
		return err
	}
	if th.Project != c.project || !slices.Equal(hosts, c.egress) {
		return auth.ErrForbidden
	}
	return nil
}

func (p *Platform) watchComputer(c *computerLease) {
	defer p.releaseComputer(c)
	ticker := time.NewTicker(computerReview)
	defer ticker.Stop()
	for {
		select {
		case <-c.lifetime.Done():
			return
		case <-ticker.C:
			if _, err := p.computerFor(c.lifetime, c.who, c.record.Session, c.record.ID); err != nil {
				return
			}
		}
	}
}

func (p *Platform) computerFor(ctx context.Context, who auth.Principal, session, id string) (*computerLease, error) {
	c := p.computers.find(who.Tenant, who.Subject, session, id)
	if c == nil {
		return nil, threads.ErrNotFound
	}
	if err := p.reviewComputer(ctx, who, c); err != nil {
		return nil, err
	}
	item, err := p.computerDirectory().Lookup(who.Tenant, "leases")
	if err != nil {
		return nil, err
	}
	for _, entry := range item.Value {
		if entry.ID == id && entry.Ready && entry.Session == session && entry.Owner == who.Subject && c.lifetime.Err() == nil {
			return c, nil
		}
	}
	return nil, threads.ErrNotFound
}

// ComputerInstance and ComputerTerminals return a lifetime ending on lease
// expiry, lost access, explicit stop or shutdown. Callers must bind their
// stream to that lifetime. Only the registry may close the instance.
func (p *Platform) ComputerInstance(ctx context.Context, who auth.Principal, session, id string) (isolation.Instance, context.Context, error) {
	c, err := p.computerFor(ctx, who, session, id)
	if err != nil {
		return nil, nil, err
	}
	return c.instance, c.lifetime, nil
}

func (p *Platform) ComputerTerminals(ctx context.Context, who auth.Principal, session, id string) (*computer.Terminals, context.Context, error) {
	c, err := p.computerFor(ctx, who, session, id)
	if err != nil {
		return nil, nil, err
	}
	return c.terminals, c.lifetime, nil
}

// agentComputer is only for an already authorized turn of the owner's side
// thread. It never chooses another computer on a missing or stale grant.
func (p *Platform) agentComputer(ctx context.Context, tenant, subject, session, id string) (isolation.Instance, context.Context, error) {
	c := p.computers.find(tenant, subject, session, id)
	if c == nil || !c.record.Agent {
		return nil, nil, threads.ErrNotFound
	}
	return p.ComputerInstance(ctx, c.who, session, id)
}

// StopComputer revokes the grant on all replicas. Existing connections on
// the owning replica close immediately or at its next policy check.
func (p *Platform) StopComputer(ctx context.Context, who auth.Principal, session, id string) (err error) {
	if _, err = p.computerSession(ctx, who, session); err != nil {
		return err
	}
	// Never record a caller-supplied label or secret as a resource ID.
	if !strings.HasPrefix(id, "pc-") || len(id) != 35 {
		return threads.ErrNotFound
	}
	if _, err := hex.DecodeString(id[3:]); err != nil {
		return threads.ErrNotFound
	}
	attempt, err := p.BeginAudit(who, computerAudit("stop", who, session, id))
	if err != nil {
		return err
	}
	defer func() {
		if ferr := attempt.Finish(err); ferr != nil {
			p.LogAuditCompletionFailure(ferr)
		}
	}()
	if err = p.changeComputer(who.Tenant, who.Subject, session, id, nil); err != nil {
		return err
	}
	if c := p.computers.find(who.Tenant, who.Subject, session, id); c != nil {
		c.cancel()
		select {
		case <-c.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

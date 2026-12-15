package projects

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/urmzd/humagen/pkg/state"
)

// ownersNamespace keeps the owner index: one record per person who has a
// personal project, under the tenant and keyed by the person's subject,
// naming the project. It is a namespace of its own, not a key in namespace,
// so a binary from before the index still reads the tenant's tree.
const ownersNamespace = "projects.personal"

// owner is one record of the owner index.
type owner struct {
	Project string `json:"project"`
	Subject string `json:"subject"`
}

// EnsurePersonal provisions exactly one durable private project per human
// subject. The opaque identity contains no subject or display name.
//
// A person who has one is found by two keyed reads, the owner index and the
// project's record, without reading the tenant's tree or taking the store's
// lock. The first call for a person reads the tree once: to find a project a
// release from before the index made, which it then indexes, or to make one.
// Two processes making one person's project at once make one: the make is a
// write at the tenant's head, so the one that lands second reads the tenant
// again and finds the first one's project (create).
func (s *Store) EnsurePersonal(tenantName, subject string, at time.Time) (Project, error) {
	if subject == "" || subject == Everyone {
		return Project{}, fmt.Errorf("%w: a personal project needs a human subject", ErrInvalid)
	}
	if err := validWho(subject); err != nil {
		return Project{}, err
	}
	return retry(func() (Project, error) { return s.ensurePersonal(tenantName, subject, at) })
}

// ensurePersonal is one attempt at EnsurePersonal.
func (s *Store) ensurePersonal(tenantName, subject string, at time.Time) (Project, error) {
	index, err := s.owners.Lookup(tenantName, subject)
	switch {
	case errors.Is(err, state.ErrNotFound):
		return s.indexPersonal(tenantName, subject, at, state.Missing)
	case err != nil:
		return Project{}, fmt.Errorf("projects: read the owner index: %w", err)
	}
	if index.Value.Subject != subject || !ValidName(index.Value.Project) {
		return Project{}, fmt.Errorf("%w: the owner index of a person holds another person or no project", ErrInvalid)
	}
	p, err := s.record(tenantName, index.Value.Project)
	switch {
	case err == nil && p.PersonalOwner == subject:
		return p, nil
	case err == nil, errors.Is(err, ErrNotFound):
		// The index names a project that is not this person's: written
		// over by hand, or kept past a reset of the tenant's projects. The
		// tree decides, and the index moves to what it holds.
		return s.indexPersonal(tenantName, subject, at, index.Version)
	}
	return Project{}, err
}

// indexPersonal finds or makes a person's personal project in the tree, and
// writes the owner index to name it: created when version is state.Missing,
// or moved from version. When another process wrote the index first it
// reports state.ErrConflict, and the next attempt reads that index.
func (s *Store) indexPersonal(tenantName, subject string, at time.Time, version int64) (Project, error) {
	p, err := s.provisionPersonal(tenantName, subject, at)
	if err != nil {
		return Project{}, err
	}
	b := s.owners.Batch()
	entry := owner{Project: p.Name, Subject: subject}
	if version == state.Missing {
		b.Create(tenantName, subject, entry)
	} else {
		b.PutAt(tenantName, subject, entry, version)
	}
	if err := b.Commit(); err != nil {
		return Project{}, fmt.Errorf("projects: write the owner index: %w", err)
	}
	return p, nil
}

// provisionPersonal returns the person's personal project from the tree,
// making it when the tree holds none. It takes the store's lock as every
// write does, so this process's writes rarely conflict; the head, not the
// lock, keeps another process from making a second one.
func (s *Store) provisionPersonal(tenantName, subject string, at time.Time) (Project, error) {
	snap, err := s.read(tenantName)
	if err != nil {
		return Project{}, err
	}
	if p, ok := snap.t.personal(subject); ok {
		return p.clone(), nil
	}
	// A random identity avoids revealing a subject through a guessed name or
	// permitting a caller to preclaim a personal home.
	var id [24]byte
	if _, err := rand.Read(id[:]); err != nil {
		return Project{}, err
	}
	name := "personal-" + hex.EncodeToString(id[:])
	p := Project{Name: name, Title: "Personal", Kind: Team, PersonalOwner: subject, Members: []Entry{{Who: subject, Role: Owner}}, Experts: []Expert{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.create(tenantName, p, Writer{By: subject}, at, subject, true)
}

// personal returns the person's personal project in the tenant. It reads
// every project, so only a write that is about to make one, or the first
// call for a person, asks it.
func (t *tenant) personal(subject string) (Project, bool) {
	for _, p := range t.projects {
		if p.PersonalOwner == subject {
			return p, true
		}
	}
	return Project{}, false
}

// record reads one project's record by its exact name, without reading the
// tenant's tree: ErrNotFound when it has none.
func (s *Store) record(tenantName, name string) (Project, error) {
	it, err := s.kept.Lookup(tenantName, keyProject+name)
	switch {
	case errors.Is(err, state.ErrNotFound):
		return Project{}, fmt.Errorf("%w: %q", ErrNotFound, name)
	case err != nil:
		return Project{}, fmt.Errorf("projects: read %q: %w", tenantName, err)
	}
	p, err := decodeProject(keyProject+name, it.Value)
	if err != nil {
		return Project{}, fmt.Errorf("projects: read %q: %w", tenantName, err)
	}
	return p, nil
}

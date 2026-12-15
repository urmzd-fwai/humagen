package platform

import (
	"context"
	"errors"

	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen/pkg/threads"
)

// keyHolder is a session store that says which session a key names
// (sessionstate.Store.Holder), by the rule its Open follows.
type keyHolder interface {
	Holder(ctx context.Context, tenant string, k session.Key) (session.Record, bool, error)
}

// sessionAtKey is the session record key k names, or session.ErrNotFound.
// It asks the session store's own rule (sessionstate.Store.Holder), which
// its Open follows too: the session under k's ID, else one a release before
// 2026-12-04 opened under k's LegacyID. A store without that rule is read
// the way the SDK's stores open a key: under k's ID, else under its
// LegacyID when that session's key is k.
func (p *Platform) sessionAtKey(ctx context.Context, tenant string, k session.Key) (session.Record, error) {
	k = k.Normalize()
	if h, ok := p.Sessions.(keyHolder); ok {
		rec, found, err := h.Holder(ctx, tenant, k)
		if err != nil {
			return session.Record{}, err
		}
		if !found {
			return session.Record{}, session.ErrNotFound
		}
		return rec, nil
	}
	rec, err := p.Sessions.Get(ctx, tenant, k.ID())
	if !errors.Is(err, session.ErrNotFound) {
		return rec, err
	}
	rec, err = p.Sessions.Get(ctx, tenant, k.LegacyID())
	if err != nil {
		return session.Record{}, err
	}
	if rec.Key != k {
		return session.Record{}, session.ErrNotFound
	}
	return rec, nil
}

// threadAtKey is the conversation of the session key k names: the one
// under the session's ID, decided by sessionAtKey, so a lookup by key and
// an Open of the key name the same session. A key with no session record
// names the conversation under its ID. A conversation is read as it is,
// never copied under another ID.
func (p *Platform) threadAtKey(ctx context.Context, tenant string, k session.Key) (threads.Thread, error) {
	k = k.Normalize()
	id := k.ID()
	if rec, err := p.sessionAtKey(ctx, tenant, k); err == nil {
		id = rec.ID
	} else if !errors.Is(err, session.ErrNotFound) {
		return threads.Thread{}, err
	}
	return p.Threads.Get(tenant, id)
}

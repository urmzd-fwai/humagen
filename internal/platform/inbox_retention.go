package platform

import (
	"cmp"
	"context"
	"time"

	"github.com/urmzd/humagen/pkg/inbox"
)

// retainEvery is how often each workspace's inbox drops what was settled
// longer ago than its retention.
const retainEvery = time.Hour

// inboxRetention is how long a workspace's inbox keeps what was settled:
// what its Platform document sets (Config.InboxRetention), else
// inbox.DefaultRetention, and never less than inbox.MinRetention.
func (p *Platform) inboxRetention(tenant string) time.Duration {
	return max(cmp.Or(p.cfg.InboxRetention[tenant], inbox.DefaultRetention), inbox.MinRetention)
}

// nearlyFull reports an audit log past nine tenths of its cap after
// retention: what is left is younger than the workspace's retention, so the
// log refuses once it reaches the cap.
func nearlyFull(held, limit int) bool { return limit > 0 && held >= limit-limit/10 }

// retainInbox drops from every workspace's inbox what was settled for
// everyone, resolved, dismissed or withdrawn, longer ago than its
// retention (inbox.Store.Retain), and files what is open under its routes
// when an older release raised some of it (inbox.Store.Reroute). What a step could not write is tried
// again at the next pass. A pass stops between workspaces once ctx is done.
func (p *Platform) retainInbox(ctx context.Context) {
	now := p.now()
	if err := p.Notifications.EachTenant(func(tenant string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.Notifications.Retain(tenant, now.Add(-p.inboxRetention(tenant))); err != nil {
			p.log.Error("platform: notification retention failed", "error", err)
		}
		return nil
	}); err != nil && ctx.Err() == nil {
		p.log.Error("platform: notification retention could not list workspaces", "error", err)
	}
	if ctx.Err() != nil {
		return
	}
	if err := p.EmailNotifications.EachTenant(func(tenant string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.EmailNotifications.Retain(tenant, now.Add(-p.inboxRetention(tenant))); err != nil {
			p.log.Error("platform: email notification retention failed", "error", err)
		}
		return nil
	}); err != nil && ctx.Err() == nil {
		p.log.Error("platform: email notification retention could not list workspaces", "error", err)
	}
	if ctx.Err() != nil {
		return
	}
	err := p.Audit.EachTenant(func(tenant string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.Audit.Retain(tenant, now.Add(-p.inboxRetention(tenant))); err != nil {
			p.log.Error("platform: audit retention failed", "error", err)
		}
		if held, limit, err := p.Audit.Held(tenant); err == nil && nearlyFull(held, limit) {
			p.log.Warn("platform: the audit log is nearly full: at the cap, audited changes are refused; raise audit.max_records or shorten workspace.inbox_retention", "tenant", tenant, "records", held, "max_records", limit)
		}
		return nil
	})
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		p.log.Error("platform: audit tenants could not be read", "error", err)
	}
	err = p.ReadAudit.EachTenant(func(tenant string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.ReadAudit.Retain(tenant, now.Add(-p.inboxRetention(tenant))); err != nil {
			p.log.Error("platform: read audit retention failed", "error", err)
		}
		if held, limit, err := p.ReadAudit.Held(tenant); err == nil && nearlyFull(held, limit) {
			p.log.Warn("platform: the read audit is nearly full: at the cap, reads by exception are refused; raise audit.max_read_records or shorten workspace.inbox_retention", "tenant", tenant, "records", held, "max_read_records", limit)
		}
		return nil
	})
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		p.log.Error("platform: read audit tenants could not be read", "error", err)
	}
	tenants, err := p.Inbox.Tenants()
	if err != nil {
		p.log.Warn("platform: inbox retention could not list workspaces; the next pass tries again", "error", err)
	}
	for _, tenant := range tenants {
		if ctx.Err() != nil {
			return
		}
		n, err := p.Inbox.Retain(tenant, now.Add(-p.inboxRetention(tenant)))
		if n > 0 {
			p.log.Info("platform: inbox retention dropped what was settled", "tenant", tenant, "messages", n)
		}
		if err != nil {
			p.log.Warn("platform: inbox retention could not be written; the next pass tries again", "tenant", tenant, "error", err)
		}
		// What a release before routes, or one running beside this one
		// during an upgrade, raised is filed under its routes, so a page
		// reads a person's routes in place of every open message again.
		if routed, err := p.Inbox.Reroute(tenant); err != nil {
			p.log.Warn("platform: the inbox could not be filed by recipient; pages scan until the next pass", "tenant", tenant, "error", err)
		} else if !routed {
			p.log.Info("platform: the inbox is still being written by an older release; pages scan until the next pass", "tenant", tenant)
		}
	}
}

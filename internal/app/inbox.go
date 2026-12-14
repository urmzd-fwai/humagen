package app

import (
	"time"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/spec"
)

// inboxRetention is how long each workspace's inbox keeps what was settled,
// as its Platform document sets workspace.inbox_retention. A workspace that
// leaves it out keeps the default.
func inboxRetention(cfg spec.Config) map[string]time.Duration {
	out := map[string]time.Duration{}
	for _, p := range cfg.Platforms {
		if p.Spec.Workspace.InboxRetention != "" {
			out[p.Metadata.Name] = p.Spec.Workspace.Retention()
		}
	}
	return out
}

// workspaceLimits is the limits each workspace's Platform document sets in
// workspace.limits. A workspace that sets none has the defaults.
func workspaceLimits(cfg spec.Config) map[string]spec.Limits {
	out := map[string]spec.Limits{}
	for _, p := range cfg.Platforms {
		if l := p.Spec.Workspace.Limits; l != nil {
			out[p.Metadata.Name] = *l
		}
	}
	return out
}

// historyRetention is the retention each workspace's Platform document sets
// in workspace.retention. A workspace that sets none keeps everything.
func historyRetention(cfg spec.Config) map[string]spec.Retention {
	out := map[string]spec.Retention{}
	for _, p := range cfg.Platforms {
		if r := p.Spec.Workspace.RetentionPolicy; r != nil {
			out[p.Metadata.Name] = *r
		}
	}
	return out
}

// ledgerRetention is how long the run ledger keeps a run after it ended, as
// execution.ledger_retention sets it: 90 days when it is left out, and zero,
// which keeps every run, for "off".
func ledgerRetention(sys spec.System) time.Duration {
	d, on := sys.Spec.Execution.LedgerKeep()
	if !on {
		return 0
	}
	return d
}

// mentionKinds is the mention kinds each workspace's Platform document
// declares, as workspace.mention_kinds sets them. A workspace that declares
// none has the built-in ones only.
func mentionKinds(cfg spec.Config) map[string][]platform.MentionKind {
	out := map[string][]platform.MentionKind{}
	for _, p := range cfg.Platforms {
		for _, k := range p.Spec.Workspace.MentionKinds {
			out[p.Metadata.Name] = append(out[p.Metadata.Name], platform.MentionKind{Kind: k.Kind, Title: k.Title, Resolves: k.Resolves})
		}
	}
	return out
}

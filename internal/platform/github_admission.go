package platform

import (
	"slices"
	"strconv"
	"strings"

	"github.com/urmzd/humagen-sdk/orchestration/event"

	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/runs"
)

// Why a GitHub client took a run.
//
// Under primary sign-in a GitHub login acts for nobody (githubPerson), so
// a run a GitHub client raises has no person whose standing decides whether
// it may still reach a model. It is the client's work instead, for one of
// the reasons below, which stamp writes on the run's tag at admission. On
// every model attempt githubClientOwns reads the reason again against the
// client as it is then: a run whose reason no longer holds sends nothing.
const (
	// admittedAsker is a run a person who may ask started: a mention, a
	// review or a pull request that passed githubAsker.
	admittedAsker = "asker"
	// admittedAutomation is a run one of the client's automations started.
	admittedAutomation = "automation"
	// admittedAutoReview is an automatic review the client's or the
	// repository's settings started.
	admittedAutoReview = "auto_review"
)

// The tag keys the reason is kept under. Only stamp writes them.
const (
	metaGitHubAdmitted   = "_humagen.github_admitted"
	metaGitHubAdmittedBy = "_humagen.github_admitted_by"
	metaGitHubAdmittedID = "_humagen.github_admitted_id"
	metaWorkflowTrigger  = "_humagen.workflow_trigger_id"
	metaGitHubAuthorID   = "_humagen.github_author_id"
	metaGitHubAdmittedIn = "_humagen.github_admitted_in"
)

// githubAdmission is why a GitHub client took a run: the kind, the asker's
// login or the automation's name, and the repository. The zero value is no
// reason.
type githubAdmission struct {
	kind, by, repo string
	userID         int64
	triggerID      int64
	authorID       int64 // Only for access checks. Never authorizes a push.
}

// stampOn writes the reason on a tag, over whatever the tag said. Only a
// GitHub client's run carries one.
func (a githubAdmission) stampOn(tag *event.Envelope, surface clients.Surface) {
	for _, key := range []string{metaGitHubAdmitted, metaGitHubAdmittedBy, metaGitHubAdmittedID, metaGitHubAdmittedIn, metaGitHubAuthorID, metaWorkflowTrigger} {
		wire.DeleteMeta(tag, key)
	}
	if surface != clients.GitHub || a.kind == "" {
		return
	}
	wire.SetMeta(tag, metaGitHubAdmitted, a.kind)
	if a.by != "" {
		wire.SetMeta(tag, metaGitHubAdmittedBy, a.by)
	}
	if a.triggerID > 0 {
		wire.SetMeta(tag, metaWorkflowTrigger, strconv.FormatInt(a.triggerID, 10))
	}
	if a.authorID > 0 {
		wire.SetMeta(tag, metaGitHubAuthorID, strconv.FormatInt(a.authorID, 10))
	}
	if a.kind == admittedAsker && a.userID > 0 {
		wire.SetMeta(tag, metaGitHubAdmittedID, strconv.FormatInt(a.userID, 10))
	}
	if a.repo != "" {
		wire.SetMeta(tag, metaGitHubAdmittedIn, a.repo)
	}
}

// githubClientOwns reports whether a root run that a GitHub client raised
// for nobody is still that client's work, read now: the client is seated
// and enabled, it still files its conversations in the run's project, and
// the reason it took the run still holds. An asker must still be one the
// client's askers allow, an automation must still be there and running,
// and the repository must still be reviewed automatically.
func (p *Platform) githubClientOwns(owner runs.Run) bool {
	s := p.surfaces["github"]
	if s == nil || owner.Client == "" {
		return false
	}
	st := s.seat(owner.Tenant, owner.Client)
	if st == nil {
		return false
	}
	c, enabled := p.currentInstallation(st.client)
	if !enabled || c.Tenant != owner.Tenant || c.Surface != clients.GitHub || c.GitHub == nil || owner.Project == "" || c.HomeOf().Project != owner.Project {
		return false
	}
	meta := wire.Meta(owner.Tag())
	by, repo := meta[metaGitHubAdmittedBy], meta[metaGitHubAdmittedIn]
	switch meta[metaGitHubAdmitted] {
	case admittedAsker:
		id, _ := strconv.ParseInt(meta[metaGitHubAuthorID], 10, 64)
		if p.cfg.RequirePrimaryPerson && !p.primaryGitHubAsker(owner.Tenant, id) {
			return false
		}
		return by != "" && (len(c.GitHub.Askers) == 0 || slices.ContainsFunc(c.GitHub.Askers, func(a string) bool { return strings.EqualFold(a, by) }))
	case admittedAutomation:
		return by != "" && slices.ContainsFunc(c.GitHub.Automations, func(a clients.GitHubAutomation) bool {
			if a.Event == "workflow_run" && p.cfg.RequirePrimaryPerson {
				for _, key := range []string{metaGitHubAuthorID, metaWorkflowTrigger} {
					id, _ := strconv.ParseInt(meta[key], 10, 64)
					if !p.primaryGitHubAsker(owner.Tenant, id) {
						return false
					}
				}
			}
			return a.Name == by && !a.Paused && strings.EqualFold(a.Repository, repo) && c.Routes(a.Agent)
		})
	case admittedAutoReview:
		set, read := p.repoSettingsOf(c, repo)
		if repo == "" || !read {
			return false
		}
		set.Repository = repo
		_, review := inRepo(c, set)
		return review.On()
	}
	return false
}

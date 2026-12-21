// Package httpapi is the platform's HTTP edge: sign-in, the JSON API, the event
// stream, and the web console's files.
//
// Every /api route authenticates, then checks one permission, then confines
// what it reads and writes to the caller's tenant. The tenant always comes from
// the Principal and never from the request.
package httpapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/bus"
	"github.com/urmzd/humagen-sdk/orchestration/connectors/cron"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	orchsession "github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen/internal/branding"
	"github.com/urmzd/humagen/internal/legacy"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/ready"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/artifacts"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/callpolicy"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/connectionauth"
	"github.com/urmzd/humagen/pkg/corpora"
	"github.com/urmzd/humagen/pkg/credentials"
	"github.com/urmzd/humagen/pkg/drive"
	"github.com/urmzd/humagen/pkg/evals"
	"github.com/urmzd/humagen/pkg/graph"
	"github.com/urmzd/humagen/pkg/images"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/join"
	"github.com/urmzd/humagen/pkg/knowledge"
	"github.com/urmzd/humagen/pkg/library"
	"github.com/urmzd/humagen/pkg/marks"
	"github.com/urmzd/humagen/pkg/memory"
	"github.com/urmzd/humagen/pkg/metrics"
	"github.com/urmzd/humagen/pkg/notifications"
	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/personctx"
	"github.com/urmzd/humagen/pkg/policy"
	"github.com/urmzd/humagen/pkg/prefs"
	"github.com/urmzd/humagen/pkg/projectforks"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/reposettings"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/scratchpads"
	"github.com/urmzd/humagen/pkg/sessionlinks"
	"github.com/urmzd/humagen/pkg/sourcelinks"
	"github.com/urmzd/humagen/pkg/spec"
)

// maxBody bounds every request body. Nothing this API accepts is large.
const maxBody = 1 << 20

// heartbeat keeps an idle event stream from being closed by a proxy.
const heartbeat = 15 * time.Second

// Server serves the platform over HTTP.
type Server struct {
	P     *platform.Platform
	Authn *Authn
	Log   *slog.Logger
	// WebDir, when set, is a built web console to serve at /.
	WebDir string
	// Branding is the deployment's and each workspace's. Nil is Humagen's.
	Branding *branding.Set
	// Ready answers /readyz. Nil is ready whenever the server answers.
	Ready *ready.Gate
	// StateBackend names the configured storage engine, without credentials.
	StateBackend string
	// Metrics counts and times every request by its route, and tells each
	// caller how long the server took (Server-Timing). Nil counts nothing.
	Metrics *metrics.Set
	// A2A is a deployment-owned binding. Zero leaves discovery and RPC off.
	A2A          spec.A2A
	A2APublicURL string

	// legacy counts and logs calls to the deprecated /api routes.
	legacy  legacyUse
	streams computerStreams
}

// Handler returns the server's routes.
func (s *Server) Handler() http.Handler {
	public, _ := s.Handlers()
	return public
}

// Handlers is the handler for the listener people reach, and the machine
// listener's (Authn.machineServer) over the same routes, or nil when there is
// no sign-in to check machines with. The machine listener serves a route only
// when the pattern this mux picks for the request is one the Slack app calls.
func (s *Server) Handlers() (public, machine http.Handler) {
	// A browser's sign-in problem is shown on the console's own card when
	// there is a console to show it.
	if s.Authn != nil {
		s.Authn.console = s.WebDir != ""
	}
	mux := newRoutes(s)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /readyz", s.readyz)
	mux.HandleFunc("GET /.well-known/agent-card.json", s.a2aCard)
	mux.HandleFunc("POST /api/a2a", s.authed(auth.A2AUse, s.a2aRPC))
	// An agent's drawn picture, which Slack fetches without a credential: its
	// unguessable address is what authorizes it (agentMark).
	mux.HandleFunc("GET /agent-marks/{tenant}/{file}", s.agentMark)
	// A client's own secret authorizes these routes, not a browser role. The
	// request goes to the client whose secret verifies it, and takes its
	// tenant from that client.
	mux.Handle("POST /connectors/github", s.P.Webhook("github"))
	mux.Handle("POST /connectors/slack", s.P.Webhook("slack"))
	mux.Handle("POST /connectors/slack/commands", s.P.Webhook("slack"))

	// A link posted outside the console, such as the arrow under a GitHub
	// comment, names what it opens by an opaque token (session_links.go).
	mux.HandleFunc("GET /go/session/{token}", s.authed(auth.RunsRead, s.openLink(sessionlinks.Session)))
	mux.HandleFunc("GET /go/alert/{token}", s.authed(auth.AlertsRead, s.openLink(sessionlinks.Alert)))
	mux.HandleFunc("GET /auth/login", s.Authn.handleLogin)
	mux.HandleFunc("GET /auth/callback", s.Authn.handleCallback)
	mux.HandleFunc("POST /auth/logout", s.Authn.handleLogout)

	mux.HandleFunc("GET /api/v1/agent-roster", s.authed(auth.AgentsRead, s.agentRoster))
	mux.HandleFunc("GET /api/v1/agent-control", s.authed(auth.AgentsRead, s.getOperationControl))
	mux.HandleFunc("PUT /api/v1/agent-control", s.authed(auth.AgentsWrite, s.putOperationControl))
	mux.HandleFunc("GET /api/v1/agents/{name}/control", s.authed(auth.AgentsRead, agentNamed(s.seenAgent(s.getOperationControl))))
	mux.HandleFunc("PUT /api/v1/agents/{name}/control", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.putOperationControl))))
	mux.HandleFunc("GET /api/v1/action-policy", s.authed(auth.AgentsRead, s.getActionPolicy))
	mux.HandleFunc("PUT /api/v1/action-policy", s.authed(auth.AgentsWrite, s.putActionPolicy))
	mux.HandleFunc("GET /api/v1/agents/{name}/action-policy", s.authed(auth.AgentsRead, agentNamed(s.seenAgent(s.getActionPolicy))))
	mux.HandleFunc("PUT /api/v1/agents/{name}/action-policy", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.putActionPolicy))))
	mux.HandleFunc("GET /api/v1/projects/{name}/action-policy", s.authed(auth.ProjectsRead, s.seenProject(s.getActionPolicy)))
	mux.HandleFunc("PUT /api/v1/projects/{name}/action-policy", s.authed(auth.ProjectsWrite, s.seenProject(s.putActionPolicy)))
	mux.HandleFunc("GET /api/v1/me/background", s.authed(auth.RunsRead, s.listBackground))
	mux.HandleFunc("POST /api/v1/me/background/{id}/stop", s.authed(auth.RunsWrite, s.stopBackground))
	mux.HandleFunc("GET /api/v1/me/action-policy", s.authed("", s.getActionPolicy))
	mux.HandleFunc("PUT /api/v1/me/action-policy", s.authed("", s.putActionPolicy))
	mux.HandleFunc("GET /api/v1/pull-requests", s.authed(auth.RunsRead, s.listReviewedPulls))
	mux.HandleFunc("GET /api/v1/assignments", s.authed(auth.RunsRead, s.listAssignments))
	mux.HandleFunc("POST /api/v1/assignments", s.authed(auth.RunsWrite, s.putAssignment))
	mux.HandleFunc("GET /api/v1/assignments/{id}", s.authed(auth.RunsRead, s.getAssignment))
	mux.HandleFunc("PUT /api/v1/assignments/{id}", s.authed(auth.RunsWrite, s.putAssignment))
	mux.HandleFunc("POST /api/v1/assignments/{id}/run", s.authed(auth.RunsWrite, s.runAssignment))
	mux.HandleFunc("GET /api/v1/handoffs/{id}", s.authed(auth.RunsRead, s.getHandoff))
	mux.HandleFunc("PUT /api/v1/handoffs/{id}", s.authed(auth.RunsWrite, s.putHandoff))
	mux.HandleFunc("GET /api/v1/handoffs", s.authed(auth.RunsRead, s.listHandoffs))
	mux.HandleFunc("GET /api/v1/agent-network", s.authed(auth.AgentsRead, s.agentNetwork))
	mux.HandleFunc("GET /api/v1/me", s.authed("", s.me))
	// A person whose workspace cannot answer tells its admins, at most once
	// a day: reading runs is all it takes (readiness.go).
	mux.HandleFunc("POST /api/v1/me/tell-admin", s.authed(auth.RunsRead, s.tellAdmin))
	// The humagen MCP: the API's management operations as tools, each served
	// by its own route below as the caller (mcp.go).
	mux.HandleFunc("POST /api/mcp", s.authed("", s.mcpEndpoint))
	s.installDispatch(mux)
	// Any signed-in caller may ask, and only about themselves: it takes a
	// permission and no subject.
	mux.HandleFunc("GET /api/v1/me/access", s.authed("", s.explainAccess))
	// The caller's own credentials for the tools that act as them: reading
	// them needs what reading runs does, and changing them what starting one
	// does. They take no subject, so nobody can name someone else.
	mux.HandleFunc("GET /api/v1/me/credentials", s.authed(auth.RunsRead, s.listToolCredentials))
	mux.HandleFunc("PUT /api/v1/me/credentials/{provider}", s.authed(auth.RunsWrite, s.putToolCredential))
	mux.HandleFunc("DELETE /api/v1/me/credentials/{provider}", s.authed(auth.RunsWrite, s.deleteToolCredential))
	// What a program that calls as itself keeps to recover on another
	// server (app_state.go): its own records, read as reading runs is and
	// kept as starting one is.
	mux.HandleFunc("GET /api/v1/me/app-state", s.authed(auth.RunsRead, s.listAppState))
	mux.HandleFunc("PUT /api/v1/me/app-state", s.authed(auth.RunsWrite, s.putAppState))
	mux.HandleFunc("DELETE /api/v1/me/app-state", s.authed(auth.RunsWrite, s.deleteAppState))
	// What the caller brings to their own runs: reading it needs what
	// reading runs does, and changing it what starting one does.
	mux.HandleFunc("POST /api/v1/me/vault/rows", s.authed(auth.RunsWrite, s.vaultRoute(s.storeVaultRow)))
	mux.HandleFunc("POST /api/v1/me/vault/lookup", s.authed(auth.RunsRead, s.vaultRoute(s.lookupVaultRow)))
	mux.HandleFunc("GET /api/v1/me/context", s.authed(auth.RunsRead, s.getPersonContext))
	mux.HandleFunc("POST /api/v1/me/tool-servers/review", s.authed(auth.RunsWrite, s.reviewPersonTools))
	mux.HandleFunc("POST /api/v1/me/tool-servers/review/{credential_id}", s.authed(auth.RunsWrite, s.reviewPersonTools))
	mux.HandleFunc("PUT /api/v1/me/context", s.authed(auth.RunsWrite, s.putPersonContext))
	// Either permission reads hues on v1; each legacy route keeps its own.
	mux.HandleFunc("GET /api/v1/agent-hues", s.authedEither(auth.RunsRead, auth.ProjectsRead, s.agentHues))
	mux.Legacy("GET /api/agent-hues", s.authed(auth.RunsRead, s.agentHues))
	mux.Legacy("GET /api/project-agent-hues", s.authed(auth.ProjectsRead, s.agentHues))
	// The deployment's status page: each component, checked at most every 30s.
	mux.HandleFunc("GET /api/health", s.authed(auth.AlertsRead, func(w http.ResponseWriter, r *http.Request, who auth.Principal) {
		ok(w, http.StatusOK, s.P.HealthFor(r.Context(), who.Tenant))
	}))
	mux.HandleFunc("GET /api/discovery", s.authed("", s.discover))
	mux.HandleFunc("GET /api/v1/project-templates", s.authed(auth.ProjectsRead, s.listProjectTemplates))
	mux.HandleFunc("POST /api/v1/projects/{name}/fork", s.authed(auth.ProjectsWrite, s.seenProject(s.forkProject)))
	mux.HandleFunc("GET /api/v1/projects/{name}/fork", s.authed(auth.ProjectsRead, s.projectFork))
	mux.HandleFunc("GET /api/v1/model-providers", s.authed(auth.AgentsRead, s.modelProviders))
	// A workspace's own providers: an administrator sets each up with its key,
	// as a client is, and agents and routing run on them by name.
	mux.HandleFunc("PUT /api/v1/model-providers/{name}", s.authed(auth.ClientsWrite, s.putModelProvider))
	mux.HandleFunc("PATCH /api/v1/model-providers/{name}", s.authed(auth.ClientsWrite, s.patchModelProvider))
	mux.HandleFunc("DELETE /api/v1/model-providers/{name}", s.authed(auth.ClientsWrite, s.deleteModelProvider))
	mux.HandleFunc("POST /api/v1/model-providers/{name}/check", s.authed(auth.ClientsWrite, s.checkModelProvider))
	mux.HandleFunc("GET /api/v1/model-providers/{name}/native-tools", s.authed(auth.AgentsRead, s.modelNativeTools))
	mux.HandleFunc("GET /api/v1/model-providers/{name}/efforts", s.authed(auth.AgentsRead, s.modelEfforts))

	mux.HandleFunc("GET /api/v1/agents/{name}/health", s.authed(auth.AgentsRead, s.seenAgent(s.agentHealth)))
	mux.HandleFunc("GET /api/v1/agents/{name}/changes", s.authed(auth.AgentsRead, s.seenAgent(s.agentChanges)))
	mux.HandleFunc("GET /api/v1/agents", s.authed(auth.AgentsRead, s.listAgents))
	s.sessionRoutes(mux)
	s.computerRoutes(mux)
	s.messageRoutes(mux)
	mux.HandleFunc("GET /api/v1/catalog/connectors/bigquery/setup", s.authed(auth.KnowledgeWrite, s.getBigQuerySetup))
	mux.HandleFunc("POST /api/v1/catalog/connectors/bigquery", s.authed(auth.KnowledgeWrite, s.createBigQueryConnector))
	mux.HandleFunc("POST /api/v1/catalog/connectors/{name}/reconnect", s.authed(auth.KnowledgeWrite, s.reconnectBigQueryConnector))
	mux.HandleFunc("POST /api/v1/catalog/connectors/snowflake", s.authed(auth.KnowledgeWrite, s.createSnowflakeConnector))
	mux.HandleFunc("PUT /api/v1/catalog/connectors/{name}/login", s.authed(auth.KnowledgeRead, s.putCatalogLogin))
	mux.HandleFunc("DELETE /api/v1/catalog/connectors/{name}/login", s.authed(auth.KnowledgeRead, s.deleteCatalogLogin))
	mux.HandleFunc("GET /api/v1/connections/presets", s.authed(auth.RunsRead, s.listConnectionPresets))
	mux.HandleFunc("GET /api/v1/connections/{provider}", s.authed(auth.RunsRead, s.getConnection))
	mux.HandleFunc("POST /api/v1/connections/{provider}/check", s.authed(auth.RunsWrite, s.checkConnection))
	mux.HandleFunc("POST /api/v1/clients/{id}/check", s.authed(auth.ClientsWrite, s.checkClientConnection))
	mux.HandleFunc("POST /api/v1/connections/{provider}/authorize", s.authed(auth.RunsWrite, s.authorizeConnection))
	mux.HandleFunc("POST /api/connections/{provider}/callback", s.authed(auth.RunsWrite, s.completeConnection))
	mux.HandleFunc("POST /api/v1/connections/consents/end", s.authed(auth.RunsRead, s.endConsent))
	mux.HandleFunc("DELETE /api/v1/connections/{provider}", s.authed(auth.RunsWrite, s.disconnectConnection))
	mux.HandleFunc("DELETE /api/v1/connections/{provider}/credentials/{credential_id}", s.authed(auth.RunsWrite, s.disconnectConnection))
	s.agentSetupRoutes(mux)
	s.outcomeLearningRoutes(mux)
	s.runFailureRoutes(mux)
	mux.HandleFunc("POST /api/v1/agents", s.authed(auth.AgentsWrite, s.createAgent))
	mux.HandleFunc("POST /api/v1/agents/{name}/reset", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.resetAgent))))
	mux.HandleFunc("DELETE /api/v1/agents/{name}", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.retireAgent))))
	mux.HandleFunc("GET /api/v1/agent-templates", s.authed(auth.AgentsRead, s.listAgentTemplates))
	s.storeRoutes(mux)
	mux.HandleFunc("PUT /api/v1/agents/{name}", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.reviseAgent))))
	mux.HandleFunc("PUT /api/v1/agents/{name}/home", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.putAgentHome))))
	mux.HandleFunc("GET /api/v1/agents/{name}/look", s.authed(auth.AgentsRead, agentNamed(s.seenAgent(s.getAgentLook))))
	mux.HandleFunc("PUT /api/v1/agents/{name}/look", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.putAgentLook))))
	mux.HandleFunc("PUT /api/v1/agents/{name}/mark", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.putAgentMark))))
	mux.HandleFunc("GET /api/v1/agents/{name}/slack-app", s.authed(auth.AgentsRead, agentNamed(s.seenAgent(s.getAgentSlackApp))))
	mux.HandleFunc("POST /api/v1/agents/{name}/slack-app", s.authed(auth.ClientsWrite, agentNamed(s.seenAgent(s.linkAgentSlackApp))))
	mux.HandleFunc("GET /api/v1/agents/{name}/history", s.authed(auth.AgentsRead, agentNamed(s.seenAgent(s.agentHistory))))
	mux.HandleFunc("GET /api/v1/agents/{name}/skills", s.authed(auth.AgentsRead, agentNamed(s.seenAgent(s.getAgentSkillDefaults))))
	mux.HandleFunc("PUT /api/v1/agents/{name}/skills", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.putAgentSkillDefaults))))
	mux.HandleFunc("GET /api/v1/agents/{name}/call-policy", s.authed(auth.AgentsRead, agentNamed(s.seenAgent(s.getCallPolicy))))
	mux.HandleFunc("PUT /api/v1/agents/{name}/call-policy", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.putCallPolicy))))
	mux.HandleFunc("GET /api/v1/agents/{name}/reachable", s.authed(auth.AgentsRead, agentNamed(s.seenAgent(s.reachable))))
	mux.HandleFunc("GET /api/v1/agents/{name}/memory", s.authed(auth.AgentsRead, agentNamed(s.seenAgent(s.listMemory))))
	mux.HandleFunc("POST /api/v1/agents/{name}/memory", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.addMemory))))
	mux.HandleFunc("DELETE /api/v1/agents/{name}/memory/{id}", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.removeMemory))))
	mux.HandleFunc("DELETE /api/v1/agents/{name}/memory", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.forgetAgentMemory))))
	mux.HandleFunc("POST /api/v1/agents/{name}/memory/approve", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.approveMemory))))
	mux.HandleFunc("POST /api/v1/agents/{name}/memory/ask", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.askAgentMemory))))
	mux.HandleFunc("GET /api/v1/agents/{name}/memory/settings", s.authed(auth.AgentsRead, agentNamed(s.seenAgent(s.getAgentMemorySettings))))
	mux.HandleFunc("PUT /api/v1/agents/{name}/memory/settings", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.putAgentMemorySettings))))
	mux.HandleFunc("PUT /api/v1/me/memory/{id}", s.authed(auth.RunsWrite, s.editPersonalMemory))
	mux.HandleFunc("PUT /api/v1/agents/{name}/memory/{id}", s.authed(auth.AgentsWrite, agentNamed(s.seenAgent(s.editAgentMemory))))
	mux.HandleFunc("PUT /api/v1/projects/{name}/memory/{id}", s.authed(auth.ProjectsWrite, s.editProjectMemory))
	mux.HandleFunc("GET /api/v1/me/memory", s.authed(auth.RunsRead, s.listPersonalMemory))
	mux.HandleFunc("GET /api/v1/library/memory", s.authed("", s.listMemoryFolders))
	mux.HandleFunc("POST /api/v1/me/memory/approve", s.authed(auth.RunsWrite, s.approvePersonalMemory))
	mux.HandleFunc("POST /api/v1/me/memory", s.authed(auth.RunsWrite, s.addPersonalMemory))
	mux.HandleFunc("DELETE /api/v1/me/memory", s.authed(auth.RunsWrite, s.forgetAllPersonalMemory))
	mux.HandleFunc("POST /api/v1/me/memory/ask", s.authed(auth.RunsWrite, s.askPersonalMemory))
	mux.HandleFunc("DELETE /api/v1/me/memory/{id}", s.authed(auth.RunsWrite, s.forgetPersonalMemory))
	mux.HandleFunc("POST /api/v1/memory/promote", s.authed(auth.ProjectsWrite, s.promoteMemory))
	mux.HandleFunc("GET /api/v1/memory/pending", s.authed(auth.AgentsRead, s.pendingMemory))
	mux.HandleFunc("GET /api/v1/memory/files", s.authed(auth.RunsRead, s.listMemoryFiles))
	mux.HandleFunc("GET /api/v1/memory/files/content", s.authed(auth.RunsRead, s.readMemoryFile))
	mux.HandleFunc("GET /api/v1/memory/files/history", s.authed(auth.RunsRead, s.memoryHistory))
	mux.HandleFunc("PUT /api/v1/memory/files/content", s.authed(auth.RunsWrite, s.writeMemoryFile))
	mux.HandleFunc("DELETE /api/v1/memory/files/content", s.authed(auth.RunsWrite, s.deleteMemoryFile))
	mux.HandleFunc("POST /api/v1/memory/files/restore", s.authed(auth.RunsWrite, s.restoreMemory))
	mux.HandleFunc("POST /api/v1/memory/files/proposals/{id}", s.authed(auth.RunsWrite, s.decideMemoryProposal))
	mux.HandleFunc("GET /api/v1/memory/search", s.authed(auth.RunsRead, s.searchMemory))
	mux.HandleFunc("GET /api/v1/catalog", s.authed(auth.KnowledgeRead, s.getCatalog))
	mux.HandleFunc("POST /api/v1/catalog/connectors/{name}/publish", s.authed(auth.KnowledgeWrite, s.publishConnector))
	mux.HandleFunc("DELETE /api/v1/catalog/connectors/{name}/publish", s.authed(auth.KnowledgeWrite, s.withdrawConnector))
	mux.HandleFunc("POST /api/v1/catalog/connectors/{name}/crawl", s.authed(auth.KnowledgeWrite, s.crawlConnector))
	mux.HandleFunc("GET /api/v1/runs", s.authed(auth.RunsRead, s.listRuns))
	mux.HandleFunc("POST /api/v1/runs", s.authed(auth.RunsWrite, s.createRun))
	mux.HandleFunc("POST /api/v1/routing-previews", s.authed(auth.AgentsRead, s.previewJoin))
	mux.HandleFunc("GET /api/v1/me/notifications", s.authed(auth.RunsRead, s.listNativeNotifications))
	mux.HandleFunc("POST /api/v1/me/notifications/{id}/ack", s.authed(auth.RunsRead, s.acknowledgeNativeNotification))
	mux.HandleFunc("GET /api/v1/library/skills", s.authed(auth.ProjectsRead, s.listLibrarySkills))
	mux.HandleFunc("POST /api/v1/library/skills", s.authed(auth.ProjectsWrite, s.draftLibrarySkill))
	mux.HandleFunc("GET /api/v1/library/skills/{id}", s.authed(auth.ProjectsRead, s.getLibrarySkill))
	mux.HandleFunc("GET /api/v1/library/skills/{id}/versions/{version}/agents", s.authed(auth.ProjectsRead, s.listSkillAgents))
	mux.HandleFunc("POST /api/v1/library/skills/{id}/versions/{version}/test", s.authed(auth.RunsWrite, s.testLibrarySkill))
	mux.HandleFunc("POST /api/v1/library/skills/{id}/versions/{version}/publish", s.authed(auth.ProjectsWrite, s.publishLibrarySkill))
	mux.HandleFunc("POST /api/v1/library/skills/{id}/versions/{version}/promote", s.authed(auth.ProjectsWrite, s.promoteLibrarySkill))
	mux.HandleFunc("POST /api/v1/library/skills/{id}/versions/{version}/propose", s.authed(auth.ProjectsWrite, s.proposeLibrarySkill))
	mux.HandleFunc("GET /api/v1/library/proposals", s.authed(auth.ProjectsRead, s.listSkillProposals))
	mux.HandleFunc("GET /api/v1/library/proposals/{id}", s.authed(auth.ProjectsRead, s.getSkillProposal))
	mux.HandleFunc("POST /api/v1/library/proposals/{id}/approve", s.authed(auth.ProjectsWrite, s.approveSkillProposal))
	mux.HandleFunc("POST /api/v1/library/proposals/{id}/decline", s.authed(auth.ProjectsWrite, s.declineSkillProposal))
	mux.HandleFunc("GET /api/v1/audit", s.authed(auth.ProjectsGovern, s.listAudit))
	mux.HandleFunc("GET /api/v1/read-audit", s.authed(auth.ProjectsGovern, s.listReadAudit))
	mux.HandleFunc("GET /api/v1/settings", s.authed(auth.AgentsRead, s.getSettings))
	mux.HandleFunc("PUT /api/v1/settings", s.authed(auth.AgentsWrite, s.putSettings))
	mux.HandleFunc("PUT /api/v1/settings/router", s.authed(auth.ClientsWrite, s.putRouter))
	mux.HandleFunc("GET /api/v1/settings/events", s.authed(auth.AgentsRead, s.listSettingsEvents))
	mux.HandleFunc("GET /api/v1/housekeeping/events", s.authed(auth.RunsRead, s.listHousekeepingEvents))
	mux.HandleFunc("GET /api/v1/housekeeping/runs", s.authed(auth.RunsRead, s.listHousekeepingRuns))
	mux.HandleFunc("POST /api/v1/housekeeping/events/{id}/retry", s.authed(auth.AgentsWrite, s.retryDeadEvent))
	mux.HandleFunc("GET /api/v1/runs/{id}", s.authed(auth.RunsRead, s.getRun))
	mux.HandleFunc("GET /api/v1/github/source", s.authed(auth.RunsRead, s.getGitHubSource))
	mux.HandleFunc("GET /api/v1/github/pull", s.authed(auth.RunsRead, s.getGitHubPull))
	mux.HandleFunc("GET /api/v1/github/issue", s.authed(auth.RunsRead, s.getGitHubIssue))
	mux.HandleFunc("PUT /api/v1/runs/{id}/feedback", s.authed(auth.RunsRead, s.seenRun(s.putFeedback)))
	mux.HandleFunc("DELETE /api/v1/runs/{id}/feedback", s.authed(auth.RunsRead, s.seenRun(s.deleteFeedback)))
	mux.HandleFunc("GET /api/v1/runs/{id}/feedback", s.authed(auth.RunsRead, s.seenRun(s.listFeedback)))
	mux.HandleFunc("GET /api/v1/runs/{id}/tree", s.authed(auth.RunsRead, s.seenRun(s.runTree)))
	mux.HandleFunc("POST /api/v1/runs/{id}/calls", s.authed(auth.RunsWrite, s.seenRun(s.createCall)))
	mux.HandleFunc("POST /api/v1/runs/{id}/stop", s.authed(auth.RunsWrite, s.seenRun(s.stopRun)))
	mux.HandleFunc("POST /api/v1/runs/{id}/questions/{question}/answer", s.authed(auth.RunsWrite, s.answerQuestion))
	mux.HandleFunc("POST /api/v1/runs/{id}/answers", s.authed(auth.RunsWrite, s.answerQuestions))
	mux.HandleFunc("GET /api/v1/schedules", s.authed(auth.SchedulesRead, s.listSchedules))
	mux.HandleFunc("POST /api/v1/schedules", s.authed(auth.SchedulesWrite, s.createSchedule))
	mux.HandleFunc("PUT /api/v1/schedules/{name}", s.authed(auth.SchedulesWrite, s.updateSchedule))
	mux.HandleFunc("DELETE /api/v1/schedules/{name}", s.authed(auth.SchedulesWrite, s.deleteSchedule))
	mux.HandleFunc("POST /api/v1/schedules/{name}/pause", s.authed(auth.SchedulesWrite, s.pauseSchedule(true)))
	mux.HandleFunc("POST /api/v1/schedules/{name}/resume", s.authed(auth.SchedulesWrite, s.pauseSchedule(false)))
	mux.HandleFunc("POST /api/v1/schedules/{name}/run", s.authed(auth.SchedulesWrite, s.runSchedule))
	mux.HandleFunc("GET /api/v1/events", s.authed(auth.RunsRead, s.events))
	s.inboxRoutes(mux)
	s.artifactRoutes(mux)
	s.workspaceFileRoutes(mux)
	s.savedFileRoutes(mux)
	s.scratchpadRoutes(mux)
	s.observeRoutes(mux)
	s.corpusRoutes(mux)
	s.preferenceRoutes(mux)
	s.markRoutes(mux)
	s.vitalRoutes(mux)
	s.projectRoutes(mux)
	s.peopleRoutes(mux)
	s.voiceRoutes(mux)
	s.threadRoutes(mux)
	s.billingRoutes(mux)
	s.clientRoutes(mux)
	s.githubRepoRoutes(mux)
	s.brandingRoutes(mux)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		// A path a route serves by another method answers 405 with Allow, as
		// the mux answers outside /api, where this catch-all does not reach
		// (muxProblems). A method v1 changed is one such.
		if allow := mux.allowed(r); len(allow) > 0 {
			w.Header().Set("Allow", strings.Join(allow, ", "))
			fail(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		failCode(w, http.StatusNotFound, codeNoSuchRoute, "no such route")
	})
	mux.check()

	if s.WebDir != "" {
		mux.Handle("/", spa(s.WebDir, s.Branding))
	}

	// A cookie authenticates a browser without the page's consent, so a
	// state-changing request from another origin is refused before it reaches
	// a handler. Bearer callers are not browsers and are unaffected.
	csrf := http.NewCrossOriginProtection()
	csrf.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		failCode(w, http.StatusForbidden, "cross_origin_refused", "cross-origin request refused")
	}))
	public = s.Metrics.HTTP(s.Log, headers(csrf.Handler(muxProblems(mux.ServeMux)), s.P.VoiceEgressBlocked()))
	if s.Authn != nil {
		machine = s.Authn.machineServer(mux.ServeMux, public)
	}
	return public, machine
}

// headers sets the response headers every route should carry.
func headers(next http.Handler, blockVoice bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		if blockVoice {
			h.Set("Permissions-Policy", "microphone=(), on-device-speech-recognition=()")
		}
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data: blob: https:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/auth/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

type handler func(w http.ResponseWriter, r *http.Request, who auth.Principal)

// agentNamed answers 404 for a path that names an agent other than by its
// canonical name, in lower case with no spaces around it, as the registry and
// every store keep it. Every check on the agent, its home's owners and
// whether the platform provides it among them, then reads the name the
// change is made under, so another spelling of it is no way around one.
func agentNamed(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request, who auth.Principal) {
		if name := r.PathValue("name"); name != wire.NormalizeName(name) {
			fail(w, http.StatusNotFound, fmt.Sprintf("no agent called %q: agents are named in lower case", name))
			return
		}
		h(w, r, who)
	}
}

// authed authenticates, authorizes, bounds the body, and records every change.
// An empty permission means any signed-in caller.
func (s *Server) authed(perm auth.Permission, h handler) http.HandlerFunc {
	return s.authedBy(perm, "", h)
}

// authedEither is authed for a route that either of two permissions opens.
// A caller with neither is told it needs the first.
func (s *Server) authedEither(perm, or auth.Permission, h handler) http.HandlerFunc {
	return s.authedBy(perm, or, h)
}

func (s *Server) authedBy(perm, or auth.Permission, h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		who, err := s.callerOf(r)
		if err != nil {
			if page(r) {
				signIn(w, r)
				return
			}
			fail(w, http.StatusUnauthorized, "sign in to continue")
			return
		}
		if perm != "" && !who.Can(perm) && (or == "" || !who.Can(or)) {
			s.Log.Warn("httpapi: denied", "subject", who.Subject, "tenant", who.Tenant, "permission", perm, "path", r.URL.Path)
			failCode(w, http.StatusForbidden, codePermissionRequired, fmt.Sprintf("you need %s", perm))
			return
		}
		// Whoever signs in with something they may do is in the
		// workspace's directory. Nothing is written while nothing changed.
		if len(who.Granted()) > 0 {
			s.P.SeePerson(who)
		}
		bodyLimit := int64(maxBody)
		// A legacy route is bounded as its successor is.
		switch v1Of(r.Pattern) {
		case "POST /api/v1/messages", "POST /api/v1/messages/{id}/children", "POST /api/v1/sessions", "POST /api/v1/sessions/{id}/messages", "POST /api/v1/sessions/{id}/side":
			bodyLimit = 4*(platform.MaxUploadBytes/3+1) + maxBody
		case "POST /api/v1/library/skills":
			// A package's files travel as base64, beside its other fields.
			bodyLimit = 4*(library.MaxPackageBytes/3+1) + maxBody
		case "PUT /api/v1/sessions/{id}/files/content":
			// A UTF-8 file can expand to six JSON bytes per input byte.
			bodyLimit = 6*platform.MaxFileBytes + 4096
		case "PUT /api/v1/memory/files/content":
			bodyLimit = memoryWriteBody
		case "PUT /api/v1/files/raw":
			bodyLimit = drive.MaxStorageFileBytes
		case "POST /api/v1/sessions/{id}/scratchpads", "PUT /api/v1/sessions/{id}/scratchpads/{pad}":
			bodyLimit = 6*scratchpads.MaxContent + 4096
		case "POST /api/v1/voice/transcriptions", "POST /api/v1/sessions/{id}/voice/transcriptions":
			bodyLimit = platform.MaxRecordingBytes
		}
		r.Body = http.MaxBytesReader(w, r.Body, bodyLimit)
		// A route registered for GET also answers HEAD, and both are reads.
		read := strings.HasPrefix(r.Pattern, http.MethodGet+" ")
		// A browser's report of itself changes nothing a person keeps, and
		// one comes with every screen: it is counted, not logged.
		if !read && v1Of(r.Pattern) != vitalsPattern {
			s.Log.Info("httpapi: change", "subject", who.Subject, "kind", who.Kind, "tenant", who.Tenant,
				"method", r.Method, "path", r.URL.Path)
		}
		// A read is what a response shows: the records of what this one
		// shows by exception are written together before its first header,
		// and when they cannot be the answer is that nothing is there. That
		// holds for a HEAD as for a GET: its headers tell of what it read.
		who, commit := s.P.ResponseReader(who, r.Pattern)
		if !read {
			h(w, r.WithContext(auth.With(r.Context(), who)), who)
			return
		}
		// A refusal ends the request for its handler too, so a stream that
		// would go on waiting for events lets go of what it follows.
		ctx, end := context.WithCancel(r.Context())
		defer end()
		recorded := &recordedResponse{ResponseWriter: w, commit: commit, end: end, had: w.Header().Clone()}
		h(recorded, r.WithContext(auth.With(ctx, who)), who)
		// An answer with no body is still an answer.
		recorded.decide()
	}
}

// errResponseRefused is what a handler's writes come to once its response
// was refused: there is nobody to write to, as when a client has gone.
var errResponseRefused = errors.New("httpapi: the response was refused: its read records could not be written")

// recordedResponse holds a response back until the records of what it shows
// by exception are written (Platform.ResponseReader). The first header or
// byte the handler sends decides it: with the records written the response
// goes out as the handler wrote it, and without them the caller is told 404
// at once and nothing the handler wrote or set, a header included, leaves.
// After a refusal the handler's request is ended and its writes and flushes
// fail, so a stream's handler returns and lets go of what it follows; a
// handler that ignores both has written to nowhere.
type recordedResponse struct {
	http.ResponseWriter
	commit func() bool
	// end ends the handler's request.
	end func()
	// had is the headers set before the handler ran, which a refusal keeps.
	had     http.Header
	decided bool
	refused bool
}

// decide writes the records once and reports whether the response may go.
func (w *recordedResponse) decide() bool {
	if !w.decided {
		w.decided = true
		if !w.commit() {
			w.refused = true
			header := w.Header()
			clear(header)
			maps.Copy(header, w.had)
			notFound(w.ResponseWriter)
			// The refusal leaves now, not when a stream's handler returns.
			_ = http.NewResponseController(w.ResponseWriter).Flush()
			w.end()
		}
	}
	return !w.refused
}

func (w *recordedResponse) WriteHeader(code int) {
	if w.decide() {
		w.ResponseWriter.WriteHeader(code)
	}
}

func (w *recordedResponse) Write(b []byte) (int, error) {
	if !w.decide() {
		return 0, errResponseRefused
	}
	return w.ResponseWriter.Write(b)
}

// ReadFrom is how io.Copy and http.ServeContent send a file: the records are
// written before its first byte, and the writer below still sends it its
// own way.
func (w *recordedResponse) ReadFrom(src io.Reader) (int64, error) {
	if !w.decide() {
		return 0, errResponseRefused
	}
	if from, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		return from.ReadFrom(src)
	}
	return io.Copy(struct{ io.Writer }{w.ResponseWriter}, src)
}

// FlushError is what http.ResponseController flushes a stream through.
func (w *recordedResponse) FlushError() error {
	if !w.decide() {
		return errResponseRefused
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap gives http.ResponseController the writer's deadlines and duplex.
func (w *recordedResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Server) me(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	// first_admin says the caller is the one who should set the workspace
	// up: an admin, in a workspace nobody has set up yet.
	first := who.Can(auth.AgentsWrite) && s.P.Settings(who.Tenant).SetupAt.IsZero()
	// handle is how the platform names the caller elsewhere, as a thread's
	// created_by and participants name people: their handle, or their
	// subject when they have none and it holds no address.
	out := map[string]any{"principal": who, "permissions": who.Granted(), "first_admin": first, "handle": s.P.Names(who.Tenant).Key(who.Subject), "email_notifications_available": s.P.EmailAvailable(who)}
	// ready says whether the workspace's agents can answer, and why not,
	// before anyone sends a message. Someone signed in with no role waits
	// for an admin, who sees them under People.
	out["ready"] = s.P.Readiness(r.Context(), who.Tenant)
	s.askName(out, who)
	s.P.SeeWaiting(who)
	if who.Kind == auth.User && who.Subject != "" && who.Tenant != "" && len(who.Granted()) > 0 {
		personal, err := s.P.PersonalProject(who)
		if err != nil {
			s.problem(w, err)
			return
		}
		out["personal_project"] = personal.Name
		if who.Can(auth.ProjectsRead) {
			welcome, err := s.P.PostWelcome(who.Tenant)
			if err != nil {
				s.problem(w, err)
				return
			}
			out["welcome_announcement"] = welcome.ID
		}
	}
	ok(w, http.StatusOK, out)
}

// askName says whether Set up asks the caller for a name: a person with no
// display name of their own who signed in under development sign-in, whose
// name is the placeholder every request shares, or whose sign-in gave none.
// Under development sign-in it offers the server's `git config user.name`.
// A name from a real identity provider is theirs, and nothing is asked.
func (s *Server) askName(out map[string]any, who auth.Principal) {
	if who.Kind != auth.User || who.Subject == "" || who.Tenant == "" {
		return
	}
	dev := s.Authn != nil && s.Authn.Dev != nil && who.Subject == s.Authn.Dev.Subject
	if !dev && strings.TrimSpace(who.Name) != "" {
		return
	}
	if s.P.PreferencesOf(who.Tenant, who.Subject).DisplayName != "" {
		return
	}
	out["ask_name"] = true
	if dev && s.Authn.DevName != "" {
		out["suggested_name"] = s.Authn.DevName
	}
}

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	// Every page reads this list as it opens: the built-ins are checked at
	// most once a minute, and after any change to the agents.
	if err := s.P.EnsureBuiltinsOnRead(r.Context(), who.Tenant); err != nil {
		s.Log.Warn("httpapi: built-in agents", "error", err)
	}
	var all []wire.Revision
	page := wire.Page{Size: 100}
	for {
		revs, next, err := s.P.AgentDirectory(r.Context(), who.Tenant, page)
		if err != nil {
			s.problem(w, err)
			return
		}
		all = append(all, revs...)
		if next == "" {
			break
		}
		page.Token = next
	}
	// builtin names the agents the platform provides, which cannot be edited.
	// homes says where each agent that lives in a project lives, and
	// enabled_in which projects enable each agent, "~" for the workspace.
	names := make([]string, len(all))
	for i, rev := range all {
		names[i] = rev.Spec.Name
	}
	// An agent that lives in a project the caller cannot see is left out,
	// and so is every project they cannot see that enables an agent.
	seer := s.P.Seer(who)
	all = slices.DeleteFunc(all, func(rev wire.Revision) bool { return !seer.Agent(rev.Spec.Name) })
	names = slices.DeleteFunc(names, func(n string) bool { return !seer.Agent(n) })
	hues, err := s.P.AgentColors.Assign(who.Tenant, names)
	if err != nil {
		s.problem(w, err)
		return
	}
	looks, err := s.looksFor(who.Tenant, names)
	if err != nil {
		s.problem(w, err)
		return
	}
	homes, enabled := map[string]string{}, map[string][]string{}
	for name, place := range s.P.AgentPlaces(who.Tenant, names) {
		if place.Home != "" {
			homes[name] = place.Home
		}
		enabled[name] = slices.DeleteFunc(place.EnabledIn, func(p string) bool { return !seer.Project(projects.NameOf(p)) })
	}
	// protected names the listed agents the builder tools may not change,
	// which Agent > Evals offers no Draft a Fix.
	protected := []string{}
	for _, n := range names {
		if s.P.BuilderProtected(n) {
			protected = append(protected, n)
		}
	}
	// jobs marks each listed agent's job, so pickers leave the platform
	// roles out (platform.AgentJobs).
	jobs := s.P.AgentJobs(r.Context(), who.Tenant, all)
	// actsOn names the system events each listed agent handles, for the
	// "Acts on" line of its page.
	actsOn := map[string][]string{}
	for name, events := range s.P.EventsActedOn(who.Tenant) {
		if slices.Contains(names, name) {
			actsOn[name] = events
		}
	}
	ok(w, http.StatusOK, map[string]any{"agents": s.viewRevisions(s.P.Names(who.Tenant), seer.Revisions(all)), "builtin": platform.Builtins(), "homes": homes, "enabled_in": enabled, "hues": hues, "looks": looks, "protected": protected, "jobs": jobs, "acts_on": actsOn})
}

// revisionView is an agent's revision and what the person who saved it is
// called. The revision names them by subject; the console shows the name.
type revisionView struct {
	wire.Revision
	CreatedByName string `json:"created_by_name,omitempty"`
}

func (s *Server) viewRevisions(names platform.Names, revs []wire.Revision) []revisionView {
	out := make([]revisionView, len(revs))
	for i, rev := range revs {
		approvers := (ruleRecipients{rev.Spec.Approvers, int64(rev.Rev)}).shown(names)
		answerers := (ruleRecipients{rev.Spec.Answerers, int64(rev.Rev)}).shown(names)
		if !slices.Equal(approvers, rev.Spec.Approvers) || !slices.Equal(answerers, rev.Spec.Answerers) {
			rev.Spec.Approvers, rev.Spec.Answerers = approvers, answerers
			rev.Hash = rev.Spec.Hash()
		}
		out[i] = revisionView{Revision: s.P.PackageRevision(rev), CreatedByName: names.Of(rev.CreatedBy)}
	}
	return out
}

func (s *Server) createAgent(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var spec wire.AgentSpec
	if !decode(w, r, &spec) {
		return
	}
	// A tag names an agent or a person, so a new agent cannot take a name a
	// person goes by, or one the platform keeps.
	if err := s.P.CheckAgentName(who.Tenant, spec.Name); err != nil {
		s.problem(w, err)
		return
	}
	if err := s.P.CheckAgentModel(who.Tenant, spec); err != nil {
		s.problem(w, err)
		return
	}
	if !(ruleRecipients{}).resolve(s, w, who.Tenant, spec.Approvers) || !(ruleRecipients{}).resolve(s, w, who.Tenant, spec.Answerers) {
		return
	}
	// Every agent it may call is one the caller may read.
	spec, err := s.P.SpecWrittenBy(r.Context(), who, nil, spec)
	if err != nil {
		s.problem(w, err)
		return
	}
	rev, err := s.P.CreateAgentBy(r.Context(), who, spec)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, s.viewRevisions(s.P.Names(who.Tenant), []wire.Revision{s.P.Seer(who).Revision(rev)})[0])
}

func (s *Server) reviseAgent(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	// One that is not there is said so before the body is read, as one the
	// caller may not see is, so neither tells them apart.
	existing, err := s.P.Catalog().Get(r.Context(), who.Tenant, r.PathValue("name"), 0)
	if err != nil {
		s.problem(w, err)
		return
	}
	var body struct {
		Spec           wire.AgentSpec `json:"spec"`
		ExpectedRev    int            `json:"expected_rev"`
		RestoreFromRev int            `json:"restore_from_rev"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Spec.Name != r.PathValue("name") {
		fail(w, http.StatusBadRequest, "the spec's name must match the agent being revised")
		return
	}
	// An agent that lives in a project is that project's to change.
	if err := s.P.OwnsHome(who, body.Spec.Name); err != nil {
		s.problem(w, err)
		return
	}
	if err := s.P.CheckAgentModel(who.Tenant, body.Spec); err != nil {
		s.problem(w, err)
		return
	}
	// Restore resolves saved recipients against its selected, visible source.
	// The destination still has to be at the revision the editor opened.
	if body.RestoreFromRev < 0 || body.RestoreFromRev > existing.Rev {
		fail(w, http.StatusBadRequest, "Choose an existing revision to restore.")
		return
	}
	if body.ExpectedRev == 0 && (body.RestoreFromRev != 0 || hasSavedRecipient(body.Spec.Approvers) || hasSavedRecipient(body.Spec.Answerers)) {
		body.ExpectedRev = existing.Rev
	}
	if body.RestoreFromRev != 0 && body.RestoreFromRev != existing.Rev {
		if !who.Can(auth.AgentsRead) {
			fail(w, http.StatusForbidden, "Reading the source revision requires agents:read.")
			return
		}
		existing, err = s.P.Catalog().Get(r.Context(), who.Tenant, body.Spec.Name, body.RestoreFromRev)
		if err != nil {
			s.problem(w, err)
			return
		}
	}
	existing = s.P.Seer(who).Revision(existing)
	approvers := ruleRecipients{existing.Spec.Approvers, int64(existing.Rev)}
	answerers := ruleRecipients{existing.Spec.Answerers, int64(existing.Rev)}
	if !approvers.resolve(s, w, who.Tenant, body.Spec.Approvers) || !answerers.resolve(s, w, who.Tenant, body.Spec.Answerers) {
		return
	}
	// Every agent it may call is one the caller may read, and the ones it
	// may call that they were not shown stay.
	rev, err := s.P.ReviseBy(r.Context(), who, body.Spec, body.ExpectedRev)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, s.viewRevisions(s.P.Names(who.Tenant), []wire.Revision{s.P.Seer(who).Revision(rev)})[0])
}

// agentHistory returns every revision of an agent, newest first.
func (s *Server) agentHistory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	revs, err := s.P.Catalog().History(r.Context(), who.Tenant, r.PathValue("name"))
	if err != nil {
		s.problem(w, err)
		return
	}
	slices.SortFunc(revs, func(a, b wire.Revision) int { return b.Rev - a.Rev })
	ok(w, http.StatusOK, map[string]any{"revisions": s.viewRevisions(s.P.Names(who.Tenant), s.P.Seer(who).Revisions(revs))})
}

// agentOwner resolves the agent in the path to its memory owner, or answers
// 404. A name that is a project's owner is no agent's, whatever the agents
// are called, so a project's notes are reached only through the project's
// routes, where projects:govern is asked for the wide ones. With ?project=
// it is the agent's notes in that project, which the caller must see; with
// none, or the workspace's, its workspace-wide notes.
func (s *Server) agentOwner(w http.ResponseWriter, r *http.Request, who auth.Principal) (string, bool) {
	name := r.PathValue("name")
	if _, isProject := memory.OwnerProject(name); isProject || strings.ContainsAny(name, ":/") {
		s.problem(w, fmt.Errorf("%w: no agent called %q", wire.ErrNotFound, name))
		return "", false
	}
	if _, err := s.P.Catalog().Get(r.Context(), who.Tenant, name, 0); err != nil {
		s.problem(w, err)
		return "", false
	}
	project := projects.NameOf(r.URL.Query().Get("project"))
	if project != projects.Root && (!s.P.HasProject(who.Tenant, project) || !s.P.Seer(who).Project(project)) {
		s.problem(w, fmt.Errorf("%w: %q", projects.ErrNotFound, project))
		return "", false
	}
	return memory.AgentOwnerIn(project, name), true
}

// agentToChange is agentOwner for a change to what the agent remembers. An
// agent that lives in a project is that project's to change, as its spec is,
// and its notes in a project take, too, the right to change that project's
// notes.
func (s *Server) agentToChange(w http.ResponseWriter, r *http.Request, who auth.Principal) (string, bool) {
	owner, found := s.agentOwner(w, r, who)
	if !found {
		return "", false
	}
	project, agent, _ := memory.OwnerAgent(owner)
	if err := s.P.OwnsHome(who, agent); err != nil {
		s.problem(w, err)
		return "", false
	}
	if project != projects.Root {
		if err := s.P.MayChangeNotes(who, project); err != nil {
			s.problem(w, err)
			return "", false
		}
	}
	return owner, true
}

func (s *Server) listMemory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	owner, found := s.agentOwner(w, r, who)
	if !found {
		return
	}
	notes, err := s.P.Memory.List(who.Tenant, owner)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, map[string]any{"notes": s.viewNotesAs(who, notes)})
}

// noteView is a note and what the person who wrote it is called. The note
// names them by subject; the console shows the name.
type noteView struct {
	memory.Note
	ByName     string `json:"by_name,omitempty"`
	SourceURL  string `json:"source_url,omitempty"`
	SourceName string `json:"source_name,omitempty"`
}

func viewNote(names platform.Names, n memory.Note) noteView {
	return noteView{Note: n, ByName: names.Of(n.By)}
}

func (s *Server) addMemory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		Text string `json:"text"`
		memory.Details
	}
	if !decode(w, r, &body) {
		return
	}
	owner, found := s.agentToChange(w, r, who)
	if !found {
		return
	}
	// A person writing a note is the approval.
	attempt, err := s.P.BeginAudit(who, auditedOwner(audit.Change{Action: "memory.remember", Resource: "memory", ID: owner, Route: "POST /api/agents/{name}/memory", Rule: string(auth.AgentsWrite)}, owner))
	if err != nil {
		s.problem(w, err)
		return
	}
	note, err := s.P.Memory.AddDetailed(who.Tenant, owner, body.Text, memory.Person, memory.Approved, who.Subject, time.Now(), body.Details)
	if auditErr := attempt.Finish(err); auditErr != nil {
		s.P.LogAuditCompletionFailure(auditErr)
	}
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, s.viewNoteAs(who, note))
}

// approveMemory keeps the proposals a person selected. The rest stay pending
// until they are approved or discarded.
func (s *Server) approveMemory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if !decode(w, r, &body) {
		return
	}
	owner, found := s.agentToChange(w, r, who)
	if !found {
		return
	}
	n, err := s.P.ApproveMemory(who.Tenant, owner, body.IDs)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, map[string]int{"approved": n})
}

// pendingMemory lists every proposal waiting in the tenant. A proposal is for
// an agent or for a project, and says which.
func (s *Server) pendingMemory(w http.ResponseWriter, _ *http.Request, who auth.Principal) {
	type proposal struct {
		Agent string `json:"agent,omitempty"`
		// AgentProject is the project an agent keeps the note in, for its
		// notes there.
		AgentProject string   `json:"agent_project,omitempty"`
		Project      string   `json:"project,omitempty"`
		Note         noteView `json:"note"`
	}
	out := []proposal{}
	seer := s.P.Seer(who)
	pending, err := s.P.Memory.Pending(who.Tenant)
	if err != nil {
		s.problem(w, err)
		return
	}
	for _, p := range pending {
		if !seer.MemoryOwner(p.Agent) {
			continue
		}
		if project, isProject := memory.OwnerProject(p.Agent); isProject {
			// The workspace's own notes are the root's, named as a path
			// names it.
			if project == projects.Root {
				project = projects.RootAddress
			}
			out = append(out, proposal{Project: project, Note: s.viewNoteAs(who, p.Note)})
		} else if project, agent, ok := memory.OwnerAgent(p.Agent); ok && project != projects.Root {
			out = append(out, proposal{Agent: agent, AgentProject: project, Note: s.viewNoteAs(who, p.Note)})
		} else {
			out = append(out, proposal{Agent: p.Agent, Note: s.viewNoteAs(who, p.Note)})
		}
	}
	ok(w, http.StatusOK, map[string]any{"proposals": out})
}

func (s *Server) removeMemory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	owner, found := s.agentToChange(w, r, who)
	if !found {
		return
	}
	s.forgetOwnedMemory(w, r, who, owner, "DELETE /api/agents/{name}/memory/{id}", string(auth.AgentsWrite))
}

// namedIDs reads the ids a list request names by repeating id, for a
// console reading again only the records an event named. Absent, it is nil
// and the request lists as it would without it. It answers 400 itself for
// more than platform.MaxByID, a blank one, or one too long to be an id.
func namedIDs(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	q := r.URL.Query()
	if !q.Has("id") {
		return nil, true
	}
	ids := q["id"]
	if len(ids) > platform.MaxByID {
		fail(w, http.StatusBadRequest, fmt.Sprintf("id is named at most %d times", platform.MaxByID))
		return nil, false
	}
	for _, id := range ids {
		if id == "" || len(id) > maxNamedID {
			fail(w, http.StatusBadRequest, fmt.Sprintf("id is an id, at most %d bytes", maxNamedID))
			return nil, false
		}
	}
	return ids, true
}

// maxNamedID bounds one id a list request names.
const maxNamedID = 200

// maxRunList is how many runs GET /api/v1/runs lists, and runListScan how
// many of the newest it reads at most to find them.
const (
	maxRunList  = 200
	runListScan = 5000
)

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	ids, named := namedIDs(w, r)
	if !named {
		return
	}
	// One snapshot answers for every run: the tree and each run's thread
	// are read once, not once a run.
	seer := s.P.Seer(who).Snapshot()
	var list []runs.Run
	if ids == nil {
		// The 200 newest the reader may see, read a page at a time from the
		// newest, so another person's work does not push the reader's own
		// out of the list, among at most runListScan. A page's threads are
		// read together.
		var err error
		list, err = s.P.Runs.Newest(who.Tenant, maxRunList, maxRunList, runListScan, func(page []runs.Run) []runs.Run {
			threads := make([]string, len(page))
			for i, r := range page {
				threads[i] = r.Thread
			}
			seer.Read(threads...)
			return slices.DeleteFunc(page, func(r runs.Run) bool { return !seer.Run(r) || platform.IsEvaluation(r) })
		})
		if err != nil {
			s.problem(w, err)
			return
		}
	} else {
		found, err := s.P.Runs.Many(who.Tenant, ids)
		if err != nil {
			s.problem(w, err)
			return
		}
		list = slices.SortedFunc(maps.Values(found), func(a, b runs.Run) int {
			return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), strings.Compare(a.ID, b.ID))
		})
	}
	threads := make([]string, len(list))
	for i, r := range list {
		threads[i] = r.Thread
	}
	seer.Read(threads...)
	ok(w, http.StatusOK, map[string]any{"runs": orEmpty(seer.ShownRuns(slices.DeleteFunc(list, func(r runs.Run) bool { return !seer.Run(r) || platform.IsEvaluation(r) })))})
}

func (s *Server) createRun(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		// Agent is who should answer. "*" asks every agent available where
		// the conversation is filed whether to take it ("auto", as written
		// before, reads as it); for a person a client's credential acts
		// for, only the agents the client may route to are asked. Empty is the default the conversation's place
		// inherits: its thread's, the client's, its channel's, then its
		// project chain's; with none, 409.
		Agent string `json:"agent"`
		Text  string `json:"text"`
		// After is the turn this message follows. Empty starts a conversation.
		After string `json:"after"`
		// Project files a new conversation under a project.
		Project string `json:"project"`
		// ActAs is the person a surface asks for: a Slack user its client
		// maps. The run is theirs, so they do not approve its calls.
		ActAs *platform.ActAs `json:"act_as"`
		// AskedBy is the person a surface's credential starts a run for
		// nobody at the asking of: a Slack user its client maps, asking
		// about someone else's message or asking again a turn that acted
		// for nobody. The run acts for nobody; a Slack app's credential
		// starts none without act_as or asked_by.
		AskedBy *platform.ActAs `json:"asked_by"`
	}
	if !decode(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		fail(w, http.StatusBadRequest, "a run needs a request")
		return
	}
	if body.ActAs != nil && body.AskedBy != nil {
		fail(w, http.StatusBadRequest, "a run acts for a person (act_as) or for nobody at a person's asking (asked_by), not both")
		return
	}
	// A Slack app answers anyone who can message it, so its credential
	// starts a run only for a person its client maps: as them, or for
	// nobody at their asking. Without either it is refused here, whatever
	// the app that called says, so an old or forged app starts nothing.
	requested := ""
	if body.ActAs == nil {
		if body.AskedBy != nil {
			person, err := s.P.AskedBy(who, *body.AskedBy)
			if err != nil {
				s.problem(w, err)
				return
			}
			requested = person.Subject
		} else if err := s.P.MayAskForNobody(who); err != nil {
			s.problem(w, err)
			return
		}
	}
	// The run acts for the caller, or for the person a surface asks for:
	// their credentials are the ones its person-scoped tools use, and their
	// own permission and role on the project are the ones that count, never
	// the credential's, as for posting and answering for them.
	actor := platform.ActorOf(who)
	client := ""
	asks := who
	if body.ActAs != nil {
		person, err := s.P.Acting(who, *body.ActAs)
		if err != nil {
			s.problem(w, err)
			return
		}
		if !person.Can(auth.RunsWrite) {
			s.problem(w, fmt.Errorf("%w: %s may not start runs (asking needs %s)", platform.ErrForbidden, s.P.NameOf(who.Tenant, person.Subject), auth.RunsWrite))
			return
		}
		asks, actor, client = person, platform.PersonActor(person.Subject), body.ActAs.Client
	}
	// Starting work in a project, or adding a turn to work there, takes
	// being a member of it. A project the person may not see answers as
	// one that is not there. A follow-up is filed where its conversation
	// is: a turn after a run the caller may not read answers as one after
	// a run that is not there, and adding one takes what posting where it
	// lives takes, a member, and in a private thread a participant. A turn
	// that follows nothing, or names no project there is, is Converse's to
	// refuse.
	if body.After == "" && body.Project != "" && s.P.HasProject(who.Tenant, projects.NameOf(body.Project)) && !s.P.Seer(asks).Project(projects.NameOf(body.Project)) {
		s.problem(w, platform.NoProjectCalled(body.Project))
		return
	}
	project := body.Project
	if body.After != "" {
		prev, err := s.P.Runs.Get(who.Tenant, body.After)
		if err != nil || !s.P.Seer(who).Run(prev) {
			notFound(w)
			return
		}
		if err := s.P.MayFollow(asks, prev); err != nil {
			s.problem(w, err)
			return
		}
		project = prev.Project
	}
	if !s.P.HasProject(who.Tenant, projects.NameOf(project)) {
		project = ""
	}
	if err := s.P.MayFileIn(asks, project); err != nil {
		s.problem(w, err)
		return
	}
	// A caller that retries sends the same key and joins the run it started.
	id := "api-r-" + token()[:22]
	if key := r.Header.Get("Idempotency-Key"); key != "" {
		id = APITagID(who.Subject, key)
	}
	// What the memory agent learns from the turn is kept unasked, when the
	// workspace chose that, only if the person could keep it themselves.
	keeps := project != "" && s.P.MayChangeNotes(asks, project) == nil
	run, err := s.P.Converse(r.Context(), who.Tenant, platform.Turn{
		ID: id, Agent: body.Agent, Text: body.Text, After: body.After, Project: body.Project, Actor: actor, Client: client, KeepsNotes: keeps,
		RequestedBy: requested,
		// An agent the person may not read is one that is not there.
		Sees: s.P.Seer(asks).Agent,
		// The text is the person's own, so a skill it names is used.
		NamesSkills: true,
	})
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusAccepted, s.P.ShownRunAs(who, run))
}

// listThreads pages a tenant's conversations, newest activity first.
//
// limit, before, origin, agent, standing, project and within are all optional.
// project keeps the conversations filed in one project, "~" for the
// workspace's own, and within those filed in a project or below it. The answer
// carries next, the cursor for the page after this one, or null at the end.
func (s *Server) listThreads(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	q := r.URL.Query()
	ids, named := namedIDs(w, r)
	if !named {
		return
	}
	if ids != nil {
		// The conversations named, as a page shows them: the rest of the
		// query does not apply, and there is no next page.
		for _, k := range []string{"limit", "before", "origin", "agent", "standing", "project", "within", "channel"} {
			if q.Has(k) {
				fail(w, http.StatusBadRequest, "id takes no other filter or cursor")
				return
			}
		}
		page, err := s.P.ThreadSummariesAs(who, ids)
		if err != nil {
			s.problem(w, err)
			return
		}
		ok(w, http.StatusOK, map[string]any{"threads": s.P.ShowSummaries(who.Tenant, page), "next": nil})
		return
	}
	query := runs.ThreadQuery{
		Origin: q.Get("origin"), Agent: q.Get("agent"), Before: q.Get("before"),
		Standing: runs.Standing(q.Get("standing")), Channel: q.Get("channel"),
	}
	if query.Channel != "" && !projects.ValidChannel(query.Channel) {
		fail(w, http.StatusBadRequest, "channel is a channel's name")
		return
	}
	var found bool
	if query.Projects, found = s.projectsWithin(w, who, q.Get("project"), q.Get("within")); !found {
		return
	}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			fail(w, http.StatusBadRequest, "limit is a number above zero")
			return
		}
		query.Limit = n
	}
	switch query.Standing {
	case "", runs.StandingRunning, runs.StandingFailed:
	default:
		fail(w, http.StatusBadRequest, "standing is running or failed")
		return
	}
	page, next, err := s.P.ThreadPageAs(who, query)
	if errors.Is(err, runs.ErrCursor) {
		fail(w, http.StatusBadRequest, "before is not a cursor this server issued")
		return
	}
	if err != nil {
		s.problem(w, err)
		return
	}
	var cursor *string
	if next != "" {
		cursor = &next
	}
	ok(w, http.StatusOK, map[string]any{"threads": s.P.ShowSummaries(who.Tenant, page), "next": cursor})
}

// routingPreview is the message a routing preview asks about, and where it
// would be posted.
type routingPreview struct {
	Q       string `json:"q"`
	Project string `json:"project,omitempty"`
}

// maxRoutingPreview bounds the message a routing preview reads on v1.
const maxRoutingPreview = 16 << 10

// previewJoin asks each agent available in a project, "~" or nothing for
// the workspace, whether it would take a message, without starting
// anything. Agents the caller may not read are left out.
func (s *Server) previewJoin(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	in := routingPreview{Q: r.URL.Query().Get("q"), Project: r.URL.Query().Get("project")}
	// v1 takes the message in its body, so its words stay out of URLs and
	// logs; the legacy GET /api/join, and the HEAD the mux serves with it,
	// read the query.
	if r.Method == http.MethodPost {
		in = routingPreview{}
		if !decode(w, r, &in) {
			return
		}
		if len(in.Q) > maxRoutingPreview {
			fail(w, http.StatusBadRequest, fmt.Sprintf("q is at most %d bytes", maxRoutingPreview))
			return
		}
	}
	seer := s.P.Seer(who)
	if !seer.Project(projects.NameOf(in.Project)) {
		notFound(w)
		return
	}
	// Asking the router spends; a caller who may not start runs is told
	// what search found, and nothing is asked.
	route := s.P.SearchRoute
	if who.Can(auth.RunsWrite) {
		route = s.P.Route
	}
	ds, err := route(r.Context(), who.Tenant, in.Project, in.Q)
	if err != nil {
		s.problem(w, err)
		return
	}
	ds = slices.DeleteFunc(ds, func(d join.Decision) bool { return !seer.Agent(d.Agent) })
	if ds == nil {
		ds = []join.Decision{}
	}
	ok(w, http.StatusOK, map[string]any{"decisions": ds})
}

// getSettings reads the workspace's settings. A title or memory agent that
// lives in a project the caller may not read is left out.
func (s *Server) getSettings(w http.ResponseWriter, _ *http.Request, who auth.Principal) {
	ok(w, http.StatusOK, s.P.Seer(who).Settings(s.P.Settings(who.Tenant)))
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		platform.Settings
		// Baseline is gone: the workspace's default agent replaces it. It
		// is read only to say so.
		Baseline *string `json:"baseline"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Baseline != nil {
		fail(w, http.StatusBadRequest, "baseline is now the workspace default: set it with PUT /api/v1/projects/~/agents")
		return
	}
	// The router in a settings write is ignored: it changes through
	// PUT /api/settings/router, which takes clients:write.
	next := body.Settings
	before := s.P.Settings(who.Tenant)
	if err := s.P.SetSettingsBy(r.Context(), who, next); err != nil {
		s.problem(w, err)
		return
	}
	// The first admin to save settings is on record as having set the
	// workspace up.
	saved, err := s.P.MarkSetup(who.Tenant, who.Subject)
	if err != nil {
		s.problem(w, err)
		return
	}
	s.Log.Info("httpapi: settings changed", "subject", who.Subject, "tenant", who.Tenant,
		"workspace_before", before.WorkspaceName, "workspace_after", saved.WorkspaceName, "first_setup", before.SetupAt.IsZero())
	ok(w, http.StatusOK, s.P.Seer(who).Settings(saved))
}

// putRouter replaces the workspace's router setting. It takes clients:write,
// as managing model providers does: the router spends on their keys.
func (s *Server) putRouter(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body platform.Router
	if !decode(w, r, &body) {
		return
	}
	saved, err := s.P.SetRouter(who.Tenant, body)
	if err != nil {
		s.problem(w, err)
		return
	}
	s.Log.Info("httpapi: router changed", "subject", who.Subject, "tenant", who.Tenant, "enabled", saved.Enabled, "provider", saved.Provider, "model", saved.Model)
	ok(w, http.StatusOK, saved)
}

func (s *Server) getRun(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	run, err := s.P.Runs.Get(who.Tenant, r.PathValue("id"))
	if err != nil {
		notFound(w)
		return
	}
	delivery := s.P.MayDeliverSlackDM(who, run)
	if !delivery && !s.P.Seer(who).Run(run) {
		notFound(w)
		return
	}
	person, allowed := s.actingFor(w, r, who, auth.RunsRead, "a run")
	if !allowed {
		return
	}
	if (!delivery || person.Kind != auth.Machine) && !s.P.Seer(person).Run(run) {
		notFound(w)
		return
	}
	ok(w, http.StatusOK, s.P.ShownRunAs(person, run))
}

func (s *Server) runTree(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	tree, err := s.P.Runs.Tree(who.Tenant, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, map[string]any{"runs": s.P.ShownRunsAs(who, tree)})
}

func (s *Server) createCall(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		Key      string         `json:"key"`
		Agent    string         `json:"agent"`
		Text     string         `json:"text"`
		Mode     call.Mode      `json:"mode"`
		Lease    int64          `json:"lease"`
		Input    *call.Input    `json:"input,omitempty"`
		Contract *call.Contract `json:"contract,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	// A call names no person, so a Slack app's credential makes none.
	if err := s.P.MayAskForNobody(who); err != nil {
		s.problem(w, err)
		return
	}
	// A call is a turn of the run's conversation, filed where it lives, so
	// it takes what adding one there takes: a member, and in a private
	// thread a participant. A viewer starts nothing.
	if parent, err := s.P.Runs.Get(who.Tenant, r.PathValue("id")); err == nil {
		if err := s.P.MayFollow(who, parent); err != nil {
			s.problem(w, err)
			return
		}
	}
	run, err := s.P.CallAs(r.Context(), who, r.PathValue("id"), call.Request{Contract: body.Contract, Key: body.Key, Agent: body.Agent, Text: body.Text, Input: body.Input, Mode: body.Mode, Lease: body.Lease})
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusAccepted, s.P.ShownRunAs(who, run))
}

// stopRun asks a run and everything attached to it to stop. Runs it delegated
// keep going. It takes the person who asked for the run, or a member where it
// lives (Platform.MayStop). It does not wait: a run that has not ended yet is
// answered 202 with stopping set, and its stream says how it ended. A run that
// has ended is answered 200 as it is, so asking twice is safe.
func (s *Server) stopRun(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	run, err := s.P.StopRun(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	if run.Stopping && !run.Status.Terminal() {
		ok(w, http.StatusAccepted, s.P.ShownRunAs(who, run))
		return
	}
	ok(w, http.StatusOK, s.P.ShownRunAs(who, run))
}

// events streams the caller's tenant's events as server-sent events.
//
// channel, type and run narrow it, and from resumes after a sequence number.
// The tenant is the caller's. topic is the filter from before the event
// union, read through legacy.Topic.
func (s *Server) events(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	sel, ok := eventFilter(r)
	if !ok {
		fail(w, http.StatusBadRequest, "use channel, type and run, or topic alone: a type is a run type prefix, such as run.delta")
		return
	}
	// inbox=true is notices alone: no run event is subscribed to, so it takes
	// no run filter.
	inboxOnly, err := inboxFlag(r)
	if err != nil || (inboxOnly && (r.URL.Query().Has("channel") || r.URL.Query().Has("type") || r.URL.Query().Has("run") || r.URL.Query().Has("topic") || r.URL.Query().Has("from"))) {
		fail(w, http.StatusBadRequest, "inbox is true or false, and inbox=true takes no channel, type, run, topic or from")
		return
	}
	// thread is one conversation's room (rooms.go), which takes a type
	// filter and nothing else.
	if r.URL.Query().Has("thread") {
		q := r.URL.Query()
		if q.Has("channel") || q.Has("run") || q.Has("topic") || q.Has("from") || q.Has("inbox") || q.Get("thread") == "" {
			fail(w, http.StatusBadRequest, "thread names one conversation, and takes type alone: no channel, run, topic, from or inbox")
			return
		}
		s.roomEvents(w, r, who, q.Get("thread"), sel.Types)
		return
	}
	var from uint64
	if raw := r.URL.Query().Get("from"); raw != "" {
		if _, err := fmt.Sscan(raw, &from); err != nil {
			fail(w, http.StatusBadRequest, "from is not a sequence number")
			return
		}
	}
	sel.From = from
	var stream *platform.Stream
	if !inboxOnly {
		stream, err = s.P.Subscribe(r.Context(), who.Tenant, sel)
		if err != nil {
			s.problem(w, err)
			return
		}
		defer func() { _ = stream.Close() }()
	}
	// Inbox changes ride the same stream as a named event, so a reader that
	// only listens for run events never sees them. A notice names a message
	// and nothing more: the reader fetches it and is shown what they may see.
	// The watches start before the stream is answered, as the run events'
	// subscription does, so a reader that acts once it is connected cannot
	// miss the notice its action raises: the inbox's, and the threads', whose
	// notices name a thread and the message posted or settled.
	notices, unwatch := s.P.Inbox.Watch(who.Tenant)
	defer unwatch()
	posts, unwatchThreads := s.P.WatchThreads(who.Tenant)
	defer unwatchThreads()

	rc := http.NewResponseController(w)
	// A stream outlives the server's write timeout by design.
	_ = rc.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_ = rc.Flush()

	// An inbox-only stream leaves out nil, so it never delivers.
	var out chan event.Envelope
	if stream != nil {
		out = make(chan event.Envelope)
	}
	go func() {
		if stream == nil {
			return
		}
		defer close(out)
		for {
			e, err := stream.Recv(r.Context())
			if err != nil {
				if !errors.Is(err, bus.ErrClosed) && r.Context().Err() == nil {
					s.Log.Warn("httpapi: event stream ended", "subject", who.Subject, "error", err)
				}
				return
			}
			select {
			case out <- e:
			case <-r.Context().Done():
				return
			}
		}
	}()

	// What the reader may read is decided once a run, from a snapshot of the
	// tree taken again every refresh, so a role taken away stops the next
	// run's events within one.
	gate := newRunGate(r.Context(), s.P, who)
	gate.slackDM = sel.Run
	tick := time.NewTicker(heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case n := <-notices:
			// A notice reaches only a reader the message is for, so an id
			// from a project they cannot see, or an announcement for
			// others, never reaches their stream.
			sent := []any{n}
			if !s.P.InboxNoticeFor(who, n) {
				// A client's machine hears of a message addressed to
				// people it maps, once for each of them, to tell them
				// in Slack: a background result asked in its own
				// Slack thread, as a reply there.
				sent = sent[:0]
				for _, one := range s.P.SurfaceNoticesFor(r.Context(), who, n) {
					sent = append(sent, inboxNotice{Notice: n, For: &one.For, ReplyIn: one.Reply})
				}
			}
			for _, one := range sent {
				b, err := json.Marshal(one)
				if err != nil {
					continue
				}
				if _, err := fmt.Fprintf(w, "event: inbox\ndata: %s\n\n", b); err != nil {
					return
				}
			}
		case n := <-posts:
			if !s.P.SeesThread(who, n.ID) {
				continue
			}
			b, err := json.Marshal(n)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: thread\ndata: %s\n\n", b); err != nil {
				return
			}
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
		case e, open := <-out:
			if !open {
				// The client reconnects and resumes. A consumer that fell
				// behind is ended here rather than fed a gap.
				return
			}
			if err := s.sendRunEvent(w, who, gate, e); err != nil {
				return
			}
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}

// sendRunEvent writes one run event to a reader's stream, when the reader
// may read it, as they are shown it. An error is the connection's.
func (s *Server) sendRunEvent(w io.Writer, who auth.Principal, gate *runGate, e event.Envelope) error {
	if !gate.seen(e.Run) || !s.P.CitationEventVisible(who, e) {
		return nil
	}
	v, shown := s.P.ShownAPI(who, e)
	if !shown {
		return nil
	}
	// Who answered a question is called by name (shownEvent).
	v = shownEvent(s.P.Names(who.Tenant), v)
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	_, err = fmt.Fprintf(w, "data: %s\n\n", b)
	return err
}

// inboxFlag reads inbox, which is absent, true or false.
func inboxFlag(r *http.Request) (bool, error) {
	raw := r.URL.Query().Get("inbox")
	if raw == "" {
		return false, nil
	}
	return strconv.ParseBool(raw)
}

// eventFilter reads the stream's filter from a request: channel, type and
// run, or the old topic alone, which names an agent and a run. A type is a
// run type prefix; a trailing dot is dropped, so "run." is "run". ok is false
// for a filter that cannot be read.
func eventFilter(r *http.Request) (platform.EventFilter, bool) {
	q := r.URL.Query()
	var f platform.EventFilter
	if q.Has("topic") {
		if q.Has("channel") || q.Has("type") || q.Has("run") {
			return f, false
		}
		agent, run, err := legacy.Topic(q.Get("topic"))
		if err != nil {
			return f, false
		}
		f.Agent, f.Run = agent, run
		return f, true
	}
	f.Channel, f.Run = q.Get("channel"), q.Get("run")
	if event.IsControl(f.Channel) {
		return f, false
	}
	for _, t := range q["type"] {
		t = strings.TrimSuffix(t, ".")
		if !event.HasPrefix(t, "run") {
			return f, false
		}
		f.Types = append(f.Types, t)
	}
	return f, true
}

// problem maps a domain error to a response. Anything unrecognized is logged
// and reported without detail, so an internal error never leaks through.
func (s *Server) problem(w http.ResponseWriter, err error) {
	if errors.Is(err, prefs.ErrVersion) || errors.Is(err, personctx.ErrVersion) || errors.Is(err, alerts.ErrRuleChanged) || errors.Is(err, callpolicy.ErrChanged) {
		failCode(w, http.StatusConflict, codeVersionConflict, err.Error())
		return
	}
	var tooBig *http.MaxBytesError
	if denied(w, err) || threadProblem(w, err) {
		return
	}
	switch {
	case errors.Is(err, platform.ErrContract):
		// An agent that does not meet an event's contract: the message
		// says which and why.
		failCode(w, http.StatusBadRequest, "contract_unmet", err.Error())
	case errors.Is(err, accounts.ErrNotFound):
		fail(w, http.StatusNotFound, "not found")
	case errors.Is(err, accounts.ErrClaimed):
		failCode(w, http.StatusConflict, "account_claimed", detail(err, accounts.ErrClaimed))
	case errors.Is(err, platform.ErrAccountRefused):
		failCode(w, http.StatusConflict, "account_refused", detail(err, platform.ErrAccountRefused))
	case errors.Is(err, connectionauth.ErrUnavailable):
		failCode(w, 503, "connection_auth_unavailable", "connection authentication is unavailable")
	case errors.Is(err, connectionauth.ErrInvalid):
		failCode(w, 400, "connection_auth_invalid", "invalid connection authentication request")
	case errors.Is(err, connectionauth.ErrReconnect):
		failCode(w, 409, "reconnect_required", "reconnect this connection")
	case errors.Is(err, connectionauth.ErrBusy):
		failCode(w, 409, "connection_auth_busy", "connection authentication is already in progress")
	case errors.Is(err, orchsession.ErrNotFound):
		notFound(w)
	case errors.Is(err, orchsession.ErrInvalid):
		failCode(w, 400, "session_call_invalid", err.Error())
	case errors.Is(err, orchsession.ErrDenied):
		failCode(w, 403, "session_call_denied", "session call denied")
	case errors.Is(err, notifications.ErrNotFound):
		notFound(w)
	case errors.Is(err, notifications.ErrCapacity):
		failCode(w, http.StatusTooManyRequests, "notification_capacity", "native notification retention capacity reached")
	case errors.Is(err, notifications.ErrInvalid):
		failCode(w, http.StatusBadRequest, "notification_invalid", "invalid native notification request")

	case errors.Is(err, images.ErrNotFound):
		notFound(w)
	case errors.Is(err, images.ErrInvalid):
		failCode(w, http.StatusBadRequest, "image_invalid", detail(err, images.ErrInvalid))
	case errors.Is(err, images.ErrNameTaken):
		failCode(w, http.StatusConflict, "image_name_taken", detail(err, images.ErrNameTaken))
	case errors.Is(err, platform.ErrImages):
		failCode(w, http.StatusConflict, "default_image_only", detail(err, platform.ErrImages))
	case errors.Is(err, library.ErrNotFound):
		notFound(w)
	case errors.Is(err, library.ErrLimit):
		failCode(w, http.StatusTooManyRequests, "library_limit", detail(err, library.ErrLimit))
	case errors.Is(err, library.ErrInvalid):
		failCode(w, http.StatusBadRequest, "library_invalid", detail(err, library.ErrInvalid))
	case errors.Is(err, library.ErrConflict):
		failCode(w, http.StatusConflict, codeVersionConflict, detail(err, library.ErrConflict))
	case errors.Is(err, auth.ErrForbidden):
		failCode(w, http.StatusForbidden, "forbidden", detail(err, auth.ErrForbidden))
	case errors.Is(err, corpora.ErrNotFound), errors.Is(err, graph.ErrNotFound):
		notFound(w)
	case errors.Is(err, graph.ErrInvalid):
		failCode(w, http.StatusBadRequest, "graph_invalid", detail(err, graph.ErrInvalid))
	case errors.Is(err, graph.ErrLimit):
		failCode(w, http.StatusTooManyRequests, "graph_limit", detail(err, graph.ErrLimit))
	case errors.Is(err, corpora.ErrInvalid):
		failCode(w, http.StatusBadRequest, "corpus_invalid", detail(err, corpora.ErrInvalid))
	case errors.Is(err, corpora.ErrExists):
		failCode(w, http.StatusConflict, "already_exists", "a corpus of that name already exists")
	case errors.Is(err, corpora.ErrConflict):
		failCode(w, http.StatusConflict, codeVersionConflict, "the corpus was changed by someone else; reload and try again")
	case errors.Is(err, corpora.ErrLimit):
		failCode(w, http.StatusTooManyRequests, "corpus_limit", detail(err, corpora.ErrLimit))
	case errors.Is(err, sourcelinks.ErrInvalid):
		failCode(w, http.StatusBadRequest, "source_link_invalid", "invalid source link rule")
	case errors.Is(err, sourcelinks.ErrNotFound):
		fail(w, http.StatusNotFound, "not found")
	case errors.Is(err, sourcelinks.ErrConflict):
		failCode(w, http.StatusConflict, codeVersionConflict, "source link rule changed; reload")
	case errors.Is(err, sourcelinks.ErrLimit):
		failCode(w, http.StatusTooManyRequests, "source_link_limit", "source link rule limit reached")
	case errors.Is(err, operations.ErrInvalid):
		failCode(w, http.StatusBadRequest, "operation_invalid", err.Error())
	case errors.Is(err, operations.ErrNotFound):
		fail(w, http.StatusNotFound, "not found")
	case errors.Is(err, operations.ErrConflict):
		failCode(w, http.StatusConflict, codeVersionConflict, err.Error())
	case errors.Is(err, operations.ErrPaused):
		failCode(w, http.StatusConflict, "agent_paused", err.Error())
	case errors.Is(err, operations.ErrEscalation):
		failCode(w, http.StatusConflict, "handoff_needs_person", err.Error())
	case errors.Is(err, operations.ErrDenied):
		failCode(w, http.StatusForbidden, "operation_denied", err.Error())
	case errors.Is(err, projectforks.ErrNotFound), errors.Is(err, runs.ErrNotFound), errors.Is(err, wire.ErrNotFound), errors.Is(err, platform.ErrScheduleNotFound),
		errors.Is(err, platform.ErrProjectNotFound), errors.Is(err, errNotSeen),
		errors.Is(err, alerts.ErrNotFound), errors.Is(err, knowledge.ErrNotFound), errors.Is(err, evals.ErrNotFound),
		errors.Is(err, memory.ErrNotFound), errors.Is(err, policy.ErrNotFound), errors.Is(err, inbox.ErrNotFound),
		errors.Is(err, artifacts.ErrNotFound), errors.Is(err, clients.ErrNotFound),
		errors.Is(err, platform.ErrProviderNotFound), errors.Is(err, credentials.ErrNotFound), errors.Is(err, platform.ErrNoMentionKind):
		fail(w, http.StatusNotFound, "not found")
	case errors.Is(err, platform.ErrNotPersonScoped):
		failCode(w, http.StatusBadRequest, "not_person_scoped", detail(err, platform.ErrNotPersonScoped))
	case errors.Is(err, credentials.ErrInvalid):
		failCode(w, http.StatusBadRequest, "credential_invalid", detail(err, credentials.ErrInvalid))
	case errors.Is(err, credentials.ErrLimit):
		failCode(w, http.StatusTooManyRequests, "credential_limit", detail(err, credentials.ErrLimit))
	case errors.Is(err, wire.ErrExists), errors.Is(err, platform.ErrScheduleExists), errors.Is(err, platform.ErrProjectExists),
		errors.Is(err, alerts.ErrExists), errors.Is(err, knowledge.ErrExists), errors.Is(err, evals.ErrExists):
		failCode(w, http.StatusConflict, "already_exists", "already exists")
	case errors.Is(err, knowledge.ErrChanged):
		failCode(w, http.StatusConflict, codeVersionConflict, "the document changed since it was read; read it again")
	case errors.Is(err, knowledge.ErrStructureKept):
		failCode(w, http.StatusConflict, "structure_kept", "a structure is already kept for this revision of the document; it changes only with the session's text")
	case errors.Is(err, clients.ErrExists):
		// The message names only a client of the caller's own workspace.
		failCode(w, http.StatusConflict, "already_exists", err.Error())
	case errors.Is(err, clients.ErrLimit):
		failCode(w, http.StatusTooManyRequests, "client_limit", err.Error())
	case errors.Is(err, clients.ErrManaged):
		failCode(w, http.StatusConflict, "client_managed", "that client is configured by the server and cannot be changed here")
	case errors.Is(err, platform.ErrScheduleManaged):
		failCode(w, http.StatusConflict, "schedule_managed", detail(err, platform.ErrScheduleManaged))
	case errors.Is(err, clients.ErrInvalid):
		failCode(w, http.StatusBadRequest, "client_invalid", err.Error())
	case errors.Is(err, callpolicy.ErrInvalid):
		failCode(w, http.StatusBadRequest, "call_policy_invalid", err.Error())
	case errors.Is(err, reposettings.ErrInvalid):
		failCode(w, http.StatusBadRequest, "repo_settings_invalid", detail(err, reposettings.ErrInvalid))
	case errors.Is(err, reposettings.ErrNotFound):
		fail(w, http.StatusNotFound, "not found")
	case errors.Is(err, reposettings.ErrVersion):
		failCode(w, http.StatusConflict, codeVersionConflict, "these settings changed since they were read; reload and try again")
	case errors.Is(err, reposettings.ErrLimit):
		failCode(w, http.StatusTooManyRequests, "repo_settings_limit", detail(err, reposettings.ErrLimit))
	case errors.Is(err, projectforks.ErrInvalid), errors.Is(err, projects.ErrInvalid):
		failCode(w, http.StatusBadRequest, "project_invalid", detail(err, projects.ErrInvalid))
	case errors.Is(err, projectforks.ErrLimit), errors.Is(err, projects.ErrLimit):
		failCode(w, http.StatusTooManyRequests, "project_limit", detail(err, projects.ErrLimit))
	case errors.Is(err, projects.ErrManaged):
		failCode(w, http.StatusConflict, "project_managed", detail(err, projects.ErrManaged))
	case errors.Is(err, projects.ErrInUse):
		failCode(w, http.StatusConflict, "project_in_use", detail(err, projects.ErrInUse))
	case errors.Is(err, platform.ErrProjectDeleted):
		failCode(w, http.StatusConflict, "project_deleted", detail(err, platform.ErrProjectDeleted))
	case errors.Is(err, projects.ErrVersion):
		failCode(w, http.StatusConflict, codeVersionConflict, detail(err, projects.ErrVersion)+"; reload and try again")
	case errors.Is(err, projects.ErrForbidden):
		failCode(w, http.StatusForbidden, "project_forbidden", detail(err, projects.ErrForbidden))
	case errors.Is(err, projects.ErrConfinement):
		// "members-only projects need read confinement, not built: Globex
		// needs an entry for everyone (*) of at least viewer".
		failCode(w, http.StatusConflict, "project_confinement", strings.TrimPrefix(err.Error(), "projects: "))
	case errors.Is(err, policy.ErrAdmin):
		failCode(w, http.StatusConflict, "policy_set_by_admin", detail(err, policy.ErrAdmin))
	case errors.Is(err, inbox.ErrLimit):
		failCode(w, http.StatusTooManyRequests, "inbox_limit", err.Error())
	case errors.Is(err, callpolicy.ErrLimit):
		failCode(w, http.StatusTooManyRequests, "call_policy_limit", err.Error())
	case errors.Is(err, platform.ErrNoTakers):
		failCode(w, http.StatusConflict, "no_takers", detail(err, platform.ErrNoTakers))
	case errors.Is(err, platform.ErrNoDefault):
		failCode(w, http.StatusConflict, "no_default_agent", detail(err, platform.ErrNoDefault))
	case errors.Is(err, platform.ErrNotAvailable):
		failCode(w, http.StatusForbidden, "not_available", detail(err, platform.ErrNotAvailable))
	case errors.Is(err, platform.ErrNameTaken):
		failCode(w, http.StatusConflict, "name_taken", detail(err, platform.ErrNameTaken))
	case errors.Is(err, people.ErrNotFound):
		fail(w, http.StatusNotFound, "not found")
	case errors.Is(err, people.ErrInvalid):
		failCode(w, http.StatusBadRequest, "person_invalid", detail(err, people.ErrInvalid))
	case errors.Is(err, platform.ErrSettings):
		failCode(w, http.StatusBadRequest, "settings_invalid", err.Error())
	case errors.Is(err, platform.ErrModelPolicy):
		failCode(w, http.StatusBadRequest, "model_policy_invalid", err.Error())
	case errors.Is(err, platform.ErrModelProvider):
		failCode(w, http.StatusBadRequest, "model_provider_invalid", err.Error())
	case errors.Is(err, platform.ErrModelPolicyInUse):
		failCode(w, http.StatusConflict, "model_policy_in_use", err.Error())
	case errors.Is(err, platform.ErrModelProviderInUse):
		failCode(w, http.StatusConflict, "model_provider_in_use", err.Error())
	case errors.Is(err, platform.ErrSourceInUse):
		failCode(w, http.StatusConflict, "source_in_use", detail(err, platform.ErrSourceInUse))
	case errors.Is(err, platform.ErrNoBaseline):
		failCode(w, http.StatusBadRequest, "no_such_agent", "that setting names an agent that does not exist")
	case errors.Is(err, evals.ErrRegression):
		failCode(w, http.StatusConflict, "eval_regression", "The change did not pass its evaluation checks. Review its scores before trying again.")
	case errors.Is(err, evals.ErrBusy):
		failCode(w, http.StatusConflict, "eval_busy", "that suite is already running")
	case errors.Is(err, platform.ErrAgentProtected):
		failCode(w, http.StatusConflict, "agent_protected", detail(err, platform.ErrAgentProtected))
	case errors.Is(err, platform.ErrAgentRetired):
		failCode(w, http.StatusConflict, "agent_retired", detail(err, platform.ErrAgentRetired))
	case errors.Is(err, wire.ErrRetired):
		failCode(w, http.StatusConflict, "agent_retired", detail(err, wire.ErrRetired))
	case errors.Is(err, platform.ErrStoreConflict):
		failCode(w, http.StatusConflict, "store_conflict", detail(err, platform.ErrStoreConflict))
	case errors.Is(err, wire.ErrConflict):
		failCode(w, http.StatusConflict, codeVersionConflict, "the agent was revised by someone else, reload and try again")
	case errors.Is(err, platform.ErrForbidden), errors.Is(err, auth.ErrForbidden):
		failCode(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, call.ErrDepth):
		failCode(w, http.StatusForbidden, "call_depth_limit", err.Error())
	case errors.Is(err, call.ErrFanOut):
		failCode(w, http.StatusForbidden, "call_fan_out_limit", err.Error())
	case errors.Is(err, call.ErrBudget):
		failCode(w, http.StatusForbidden, "call_budget_exceeded", err.Error())
	case errors.Is(err, platform.ErrBusy):
		failCode(w, http.StatusForbidden, "runs_waiting_limit", err.Error())
	case errors.Is(err, call.ErrInvalid), errors.Is(err, wire.ErrInvalidPage), errors.Is(err, wire.ErrInvalidAgent),
		errors.Is(err, event.ErrInvalid), errors.Is(err, cron.ErrSchedule),
		errors.Is(err, alerts.ErrInvalid), errors.Is(err, knowledge.ErrInvalid), errors.Is(err, evals.ErrInvalid),
		errors.Is(err, prefs.ErrInvalid), errors.Is(err, marks.ErrInvalid), errors.Is(err, memory.ErrInvalid), errors.Is(err, policy.ErrInvalid), errors.Is(err, personctx.ErrInvalid),
		errors.Is(err, inbox.ErrInvalid), errors.Is(err, platform.ErrAction):
		fail(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, platform.ErrWorkspaceBusy):
		failCode(w, http.StatusConflict, "workspace_busy", err.Error())
	case errors.Is(err, platform.ErrWorkspaceConflict):
		failCode(w, http.StatusConflict, "workspace_conflict", err.Error())
	case errors.Is(err, platform.ErrUnisolated):
		failCode(w, http.StatusConflict, "sandbox_not_isolated", "this deployment has no isolated sandbox to run a command in")
	case errors.Is(err, platform.ErrImageGone):
		failCode(w, http.StatusConflict, "image_gone", "this session's image was removed or is no longer allowed here; start a new session")
	case errors.Is(err, platform.ErrSandboxUnavailable):
		w.Header().Set("Retry-After", "5")
		failCode(w, http.StatusServiceUnavailable, "sandbox_unavailable", "the sandbox could not run the command; try again")
	case errors.Is(err, platform.ErrNotText):
		failCode(w, http.StatusBadRequest, codeFileNotText, err.Error())
	case errors.Is(err, platform.ErrSandbox):
		failCode(w, http.StatusBadRequest, "sandbox_refused", err.Error())
	case errors.Is(err, artifacts.ErrInvalid):
		failCode(w, http.StatusBadRequest, "artifact_invalid", err.Error())
	case errors.Is(err, platform.ErrMemoryAsk):
		failCode(w, http.StatusConflict, "memory_ask_unavailable", detail(err, platform.ErrMemoryAsk))
	case errors.Is(err, memory.ErrSensitive):
		failCode(w, http.StatusBadRequest, "memory_sensitive", "that note carries personal data, such as an email address or a card number, so it was not stored")
	case errors.Is(err, platform.ErrDraining):
		// Another replica takes the turn: the load balancer stops sending
		// here once the readiness probe fails.
		w.Header().Set("Retry-After", "1")
		failCode(w, http.StatusServiceUnavailable, "draining", err.Error())
	case errors.Is(err, platform.ErrStopUnavailable):
		// The run was marked as asked, so it starts nothing more, but the
		// work in flight was not interrupted.
		failCode(w, http.StatusServiceUnavailable, "stop_unavailable", "this server cannot interrupt a run; it will start nothing more and ends when its current work does")
	case errors.As(err, &tooBig):
		fail(w, http.StatusRequestEntityTooLarge, "request is too large")
	case errors.Is(err, context.Canceled):
		// The caller went away, as a browser does when a page moves on, and
		// what it asked stopped with it. Nothing went wrong here.
		s.Log.Debug("httpapi: request cancelled", "error", err)
		fail(w, statusClientClosed, "the request was cancelled")
	default:
		s.Log.Error("httpapi: internal error", "error", err)
		fail(w, http.StatusInternalServerError, "something went wrong on our side")
	}
}

// statusClientClosed answers a request its caller cancelled. Nobody reads
// it; it keeps the request out of the server's own errors (5xx).
const statusClientClosed = 499

// detail is what an error says after the error it wraps, for an answer: the
// project store's "projects: in use: "Launch" is still used by the schedule
// nightly" is answered as "Launch" is still used by the schedule nightly. It
// names only what is in the caller's own workspace.
func detail(err, sentinel error) string {
	msg, prefix := err.Error(), sentinel.Error()+": "
	if i := strings.Index(msg, prefix); i >= 0 {
		return msg[i+len(prefix):]
	}
	return sentinel.Error()
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			fail(w, http.StatusRequestEntityTooLarge, "request is too large")
		} else {
			failCode(w, http.StatusBadRequest, codeInvalidJSON, "request body is not the expected JSON")
		}
		return false
	}
	return true
}

// readyz is the readiness probe: 200 when this process should be sent
// traffic, 503 while it starts, drains or cannot reach what it needs.
func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Humagen-Server", "1")
	if s.StateBackend != "" {
		w.Header().Set("Humagen-Storage", s.StateBackend)
	}
	if s.P != nil && s.P.HostWorkdirsEnabled() {
		w.Header().Set("Humagen-Host-Workdirs", "1")
	}
	if s.Ready == nil {
		ok(w, http.StatusOK, ready.Report{Status: ready.Ready, Checks: []ready.Result{}})
		return
	}
	report, isReady := s.Ready.Check(r.Context())
	if report.Checks == nil {
		report.Checks = []ready.Result{}
	}
	w.Header().Set("Cache-Control", "no-store")
	if !isReady {
		ok(w, http.StatusServiceUnavailable, report)
		return
	}
	ok(w, http.StatusOK, report)
}

func ok(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// spa serves a built single-page app, falling back to index.html for routes the
// app handles itself.
func spa(dir string, brand *branding.Set) http.Handler {
	// The web app manifest has its own type, which not every system's table knows.
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			fail(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		clean := filepath.Clean("/" + r.URL.Path)
		p := filepath.Join(dir, filepath.FromSlash(clean))
		// The page and the installed app's service worker are checked on every
		// load, so a deploy shows at once and the worker never keeps an old
		// page; the assets they name carry a hash of their content instead.
		if clean == "/sw.js" || clean == "/manifest.webmanifest" {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if info, err := os.Stat(p); err != nil || info.IsDir() || clean == "/index.html" {
			w.Header().Set("Cache-Control", "no-cache")
			// A dark favicon is branding's alone: the console has none.
			if clean != "/index.html" && brandedFile(w, r, dir, filepath.ToSlash(clean), brand) {
				return
			}
			if !brandedFile(w, r, dir, "/index.html", brand) {
				http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			}
			return
		}
		if brandedFile(w, r, dir, filepath.ToSlash(clean), brand) {
			return
		}
		files.ServeHTTP(w, r)
	})
}

// APITagID is the trigger id of a run a caller started with an idempotency
// key: api-<length of subject>-<subject>-<key>. The subject's length in bytes
// makes it unambiguous within a tenant, so subject "a" with key "b-c" and
// subject "a-b" with key "c" name different runs. A run started without a key
// is api-r-<random>, which no keyed id can be. The run's id is the runtime's,
// derived from this and the tenant.
func APITagID(subject, key string) string {
	return "api-" + strconv.Itoa(len(subject)) + "-" + subject + "-" + key
}

// modelProviders lists what agents may run on. Someone who may manage the
// workspace's providers also reads how each of its own is set up, with no
// key: a reference by its name, a stored value only as kept.
func (s *Server) modelProviders(w http.ResponseWriter, _ *http.Request, who auth.Principal) {
	out := map[string]any{"providers": s.P.ModelProviderChoices(who.Tenant), "kinds": platform.ModelProviderKinds()}
	if who.Can(auth.ClientsWrite) {
		out["workspace"] = s.P.ModelProviders(who.Tenant)
		// The model keys the server lets this workspace name, such as the
		// ones humagenctl start found in its environment.
		out["key_refs"] = s.P.ModelKeyRefs(who.Tenant)
	}
	ok(w, http.StatusOK, out)
}

func (s *Server) putModelProvider(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.ModelProviderInput
	if !decode(w, r, &in) {
		return
	}
	m, err := s.P.SetModelProvider(r.Context(), who, r.PathValue("name"), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, m)
}

func (s *Server) patchModelProvider(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Enabled == nil {
		fail(w, http.StatusBadRequest, "enabled is required")
		return
	}
	m, err := s.P.SetModelProviderEnabled(r.Context(), who, r.PathValue("name"), *in.Enabled)
	if errors.Is(err, platform.ErrModelProviderInUse) {
		fail(w, http.StatusConflict, detail(err, platform.ErrModelProviderInUse))
		return
	}
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, m)
}

func (s *Server) deleteModelProvider(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if err := s.P.DeleteModelProvider(r.Context(), who, r.PathValue("name")); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// modelNativeTools reports the native tools one model behind one provider
// has, allows and would run.
func (s *Server) modelNativeTools(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	out, err := s.P.ModelNativeTools(who.Tenant, r.PathValue("name"), r.URL.Query().Get("model"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}

// modelEfforts reports the reasoning efforts one model behind one provider takes.
func (s *Server) modelEfforts(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	out, err := s.P.ModelEfforts(who.Tenant, r.PathValue("name"), r.URL.Query().Get("model"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, out)
}

func (s *Server) checkModelProvider(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	c, err := s.P.CheckModelProvider(r.Context(), who, r.PathValue("name"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, c)
}

func (s *Server) resetAgent(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if _, err := s.P.Catalog().Get(r.Context(), who.Tenant, r.PathValue("name"), 0); err != nil {
		s.problem(w, err)
		return
	}
	var body struct {
		ExpectedRev int `json:"expected_rev"`
	}
	if !decode(w, r, &body) {
		return
	}
	rev, err := s.P.ResetAgent(r.Context(), who, r.PathValue("name"), body.ExpectedRev)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, s.viewRevisions(s.P.Names(who.Tenant), []wire.Revision{s.P.Seer(who).Revision(rev)})[0])
}

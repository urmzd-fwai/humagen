package httpapi

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/connectors/cron"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	orchsession "github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/artifacts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/callpolicy"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/connectionauth"
	"github.com/urmzd/humagen/pkg/corpora"
	"github.com/urmzd/humagen/pkg/credentials"
	"github.com/urmzd/humagen/pkg/evals"
	"github.com/urmzd/humagen/pkg/graph"
	"github.com/urmzd/humagen/pkg/images"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/knowledge"
	"github.com/urmzd/humagen/pkg/library"
	"github.com/urmzd/humagen/pkg/memory"
	"github.com/urmzd/humagen/pkg/notifications"
	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/personctx"
	"github.com/urmzd/humagen/pkg/policy"
	"github.com/urmzd/humagen/pkg/prefs"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/reposettings"
	"github.com/urmzd/humagen/pkg/rooms"
	"github.com/urmzd/humagen/pkg/sourcelinks"
	"github.com/urmzd/humagen/pkg/threads"
)

// answered is one error answer as a client reads it.
type answered struct {
	status int
	media  string
	body   map[string]any
}

func answer(t *testing.T, write func(http.ResponseWriter)) answered {
	t.Helper()
	rec := httptest.NewRecorder()
	write(rec)
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("the body is not JSON: %q", rec.Body.String())
	}
	return answered{status: rec.Code, media: rec.Header().Get("Content-Type"), body: body}
}

// isProblem fails unless a is RFC 9457 problem details with status and code,
// whose type ends with the code, whose title is the status's, and whose
// legacy error repeats detail.
func isProblem(t *testing.T, name string, a answered, status int, code string) {
	t.Helper()
	if a.status != status {
		t.Errorf("%s: status = %d, want %d", name, a.status, status)
	}
	if a.media != problemMediaType {
		t.Errorf("%s: Content-Type = %q, want %s", name, a.media, problemMediaType)
	}
	if got := a.body["code"]; got != code {
		t.Errorf("%s: code = %v, want %s", name, got, code)
	}
	if got := a.body["type"]; got != problemType+code {
		t.Errorf("%s: type = %v, want %s", name, got, problemType+code)
	}
	if got := a.body["title"]; got != problemTitle(status) {
		t.Errorf("%s: title = %v, want %s", name, got, problemTitle(status))
	}
	if got, _ := a.body["status"].(float64); int(got) != status {
		t.Errorf("%s: status member = %v, want %d", name, a.body["status"], status)
	}
	detail, isText := a.body["detail"].(string)
	if !isText || detail == "" {
		t.Errorf("%s: detail = %v, want words", name, a.body["detail"])
	}
	if a.body["error"] != detail {
		t.Errorf("%s: error = %v, want it equal to detail %q", name, a.body["error"], detail)
	}
}

// codeStatus remembers the status of every code seen, so a code that two
// statuses answer fails: a client reads a code as one kind of failure.
type codeStatus map[string]int

func (c codeStatus) see(t *testing.T, name, code string, status int) {
	t.Helper()
	if was, seen := c[code]; seen && was != status {
		t.Errorf("%s: code %s answers %d here and %d elsewhere", name, code, status, was)
	}
	c[code] = status
}

func TestProblemAnswersEveryKnownError(t *testing.T) {
	s := &Server{Log: slog.New(slog.DiscardHandler)}
	wrap := func(err error) error { return fmt.Errorf("%w: Launch", err) }
	tooBig := &http.MaxBytesError{Limit: 1 << 20}
	for _, tt := range []struct {
		err    error
		status int
		code   string
	}{
		{prefs.ErrVersion, 409, codeVersionConflict},
		{personctx.ErrVersion, 409, codeVersionConflict},
		{alerts.ErrRuleChanged, 409, codeVersionConflict},
		{callpolicy.ErrChanged, 409, codeVersionConflict},
		{threads.ErrNotFound, 404, "not_found"},
		{platform.ErrSurfaceThreadBeforeSessions, 409, codeThreadBeforeSessions},
		{threads.ErrExists, 409, "already_exists"},
		{threads.ErrFull, 409, "thread_full"},
		{threads.ErrVersion, 409, codeVersionConflict},
		{wrap(threads.ErrInvalid), 400, "thread_invalid"},
		{threads.ErrCursor, 400, "cursor_invalid"},
		{platform.ErrTurnCursor, 400, "cursor_invalid"},
		{platform.ErrThreadAuthor, 403, "posted_by_person"},
		{platform.ErrAnswered, 409, "already_answered"},
		{platform.ErrStaysInProject, 409, "conversation_stays"},
		{platform.ErrStaysInChannel, 409, "conversation_stays"},
		{platform.ErrNotListening, 409, "not_listening"},
		{platform.ErrAnnouncementGone, 410, "announcement_gone"},
		{wrap(threads.ErrLimit), 429, "thread_limit"},
		{platform.ErrPostRate, 429, "post_rate_limit"},
		{platform.ErrContract, 400, "contract_unmet"},
		{accounts.ErrNotFound, 404, "not_found"},
		{accounts.ErrClaimed, 409, "account_claimed"},
		{platform.ErrAccountRefused, 409, "account_refused"},
		{connectionauth.ErrUnavailable, 503, "connection_auth_unavailable"},
		{connectionauth.ErrInvalid, 400, "connection_auth_invalid"},
		{connectionauth.ErrReconnect, 409, "reconnect_required"},
		{connectionauth.ErrBusy, 409, "connection_auth_busy"},
		{orchsession.ErrNotFound, 404, "not_found"},
		{orchsession.ErrInvalid, 400, "session_call_invalid"},
		{orchsession.ErrDenied, 403, "session_call_denied"},
		{notifications.ErrNotFound, 404, "not_found"},
		{notifications.ErrCapacity, 429, "notification_capacity"},
		{notifications.ErrInvalid, 400, "notification_invalid"},
		{images.ErrNotFound, 404, "not_found"},
		{wrap(images.ErrInvalid), 400, "image_invalid"},
		{wrap(images.ErrNameTaken), 409, "image_name_taken"},
		{platform.ErrImages, 409, "default_image_only"},
		{library.ErrNotFound, 404, "not_found"},
		{wrap(library.ErrLimit), 429, "library_limit"},
		{wrap(library.ErrInvalid), 400, "library_invalid"},
		{library.ErrConflict, 409, codeVersionConflict},
		{wrap(auth.ErrForbidden), 403, "forbidden"},
		{corpora.ErrNotFound, 404, "not_found"},
		{graph.ErrNotFound, 404, "not_found"},
		{wrap(graph.ErrInvalid), 400, "graph_invalid"},
		{wrap(graph.ErrLimit), 429, "graph_limit"},
		{wrap(corpora.ErrInvalid), 400, "corpus_invalid"},
		{corpora.ErrExists, 409, "already_exists"},
		{corpora.ErrConflict, 409, codeVersionConflict},
		{wrap(corpora.ErrLimit), 429, "corpus_limit"},
		{sourcelinks.ErrInvalid, 400, "source_link_invalid"},
		{sourcelinks.ErrNotFound, 404, "not_found"},
		{sourcelinks.ErrConflict, 409, codeVersionConflict},
		{sourcelinks.ErrLimit, 429, "source_link_limit"},
		{operations.ErrInvalid, 400, "operation_invalid"},
		{operations.ErrNotFound, 404, "not_found"},
		{operations.ErrConflict, 409, codeVersionConflict},
		{operations.ErrPaused, 409, "agent_paused"},
		{operations.ErrEscalation, 409, "handoff_needs_person"},
		{operations.ErrDenied, 403, "operation_denied"},
		{wire.ErrNotFound, 404, "not_found"},
		{errNotSeen, 404, "not_found"},
		{platform.ErrNoMentionKind, 404, "not_found"},
		{platform.ErrNotPersonScoped, 400, "not_person_scoped"},
		{wrap(credentials.ErrInvalid), 400, "credential_invalid"},
		{wrap(credentials.ErrLimit), 429, "credential_limit"},
		{wire.ErrExists, 409, "already_exists"},
		{evals.ErrExists, 409, "already_exists"},
		{knowledge.ErrChanged, 409, codeVersionConflict},
		{knowledge.ErrStructureKept, 409, "structure_kept"},
		{clients.ErrExists, 409, "already_exists"},
		{clients.ErrLimit, 429, "client_limit"},
		{clients.ErrManaged, 409, "client_managed"},
		{platform.ErrScheduleManaged, 409, "schedule_managed"},
		{clients.ErrInvalid, 400, "client_invalid"},
		{callpolicy.ErrInvalid, 400, "call_policy_invalid"},
		{wrap(reposettings.ErrInvalid), 400, "repo_settings_invalid"},
		{reposettings.ErrNotFound, 404, "not_found"},
		{reposettings.ErrVersion, 409, codeVersionConflict},
		{wrap(reposettings.ErrLimit), 429, "repo_settings_limit"},
		{wrap(projects.ErrInvalid), 400, "project_invalid"},
		{wrap(projects.ErrLimit), 429, "project_limit"},
		{wrap(projects.ErrManaged), 409, "project_managed"},
		{wrap(projects.ErrInUse), 409, "project_in_use"},
		{platform.ErrProjectDeleted, 409, "project_deleted"},
		{projects.ErrVersion, 409, codeVersionConflict},
		{wrap(projects.ErrForbidden), 403, "project_forbidden"},
		{projects.ErrConfinement, 409, "project_confinement"},
		{policy.ErrAdmin, 409, "policy_set_by_admin"},
		{inbox.ErrLimit, 429, "inbox_limit"},
		{callpolicy.ErrLimit, 429, "call_policy_limit"},
		{platform.ErrNoTakers, 409, "no_takers"},
		{platform.ErrNoDefault, 409, "no_default_agent"},
		{platform.ErrNotAvailable, 403, "not_available"},
		{platform.ErrNameTaken, 409, "name_taken"},
		{people.ErrNotFound, 404, "not_found"},
		{wrap(people.ErrInvalid), 400, "person_invalid"},
		{platform.ErrSettings, 400, "settings_invalid"},
		{platform.ErrModelPolicy, 400, "model_policy_invalid"},
		{platform.ErrModelProvider, 400, "model_provider_invalid"},
		{platform.ErrModelPolicyInUse, 409, "model_policy_in_use"},
		{platform.ErrModelProviderInUse, 409, "model_provider_in_use"},
		{platform.ErrSourceInUse, 409, "source_in_use"},
		{platform.ErrNoBaseline, 400, "no_such_agent"},
		{evals.ErrRegression, 409, "eval_regression"},
		{evals.ErrBusy, 409, "eval_busy"},
		{platform.ErrAgentProtected, 409, "agent_protected"},
		{platform.ErrAgentRetired, 409, "agent_retired"},
		{wire.ErrRetired, 409, "agent_retired"},
		{platform.ErrStoreConflict, 409, "store_conflict"},
		{wire.ErrConflict, 409, codeVersionConflict},
		{platform.ErrForbidden, 403, "forbidden"},
		{call.ErrDepth, 403, "call_depth_limit"},
		{call.ErrFanOut, 403, "call_fan_out_limit"},
		{call.ErrBudget, 403, "call_budget_exceeded"},
		{platform.ErrBusy, 403, "runs_waiting_limit"},
		{call.ErrInvalid, 400, "invalid_request"},
		{event.ErrInvalid, 400, "invalid_request"},
		{cron.ErrSchedule, 400, "invalid_request"},
		{memory.ErrInvalid, 400, "invalid_request"},
		{platform.ErrAction, 400, "invalid_request"},
		{platform.ErrWorkspaceConflict, 409, "workspace_conflict"},
		{fmt.Errorf("%w: a command is already running in this conversation", platform.ErrWorkspaceBusy), 409, "workspace_busy"},
		{platform.ErrUnisolated, 409, "sandbox_not_isolated"},
		{platform.ErrImageGone, 409, "image_gone"},
		{platform.ErrSandboxUnavailable, 503, "sandbox_unavailable"},
		{platform.ErrNotText, 400, codeFileNotText},
		{platform.ErrSandbox, 400, "sandbox_refused"},
		{artifacts.ErrInvalid, 400, "artifact_invalid"},
		{platform.ErrMemoryAsk, 409, "memory_ask_unavailable"},
		{memory.ErrSensitive, 400, "memory_sensitive"},
		{platform.ErrDraining, 503, "draining"},
		{platform.ErrStopUnavailable, 503, "stop_unavailable"},
		{tooBig, 413, "request_too_large"},
		{context.Canceled, statusClientClosed, "request_cancelled"},
		{fmt.Errorf("the database fell over"), 500, "internal_error"},
		{&rooms.Refused{Limit: rooms.LimitRoomRate, Max: 600, RetryAfter: time.Second}, 429, codeRoomLimit},
		{&platform.Denied{Decision: policy.Decision{Reason: "the project has used its 1 runs for the day", Limit: policy.LimitRuns}}, 429, codePolicyLimit},
		{&platform.Denied{Decision: policy.Decision{Reason: "the project has spent its limit", Limit: policy.LimitSpend}}, 402, codeSpendLimit},
	} {
		name := tt.err.Error()
		isProblem(t, name, answer(t, func(w http.ResponseWriter) { s.problem(w, tt.err) }), tt.status, tt.code)
	}
}

func TestProblemCodesNameOneStatus(t *testing.T) {
	s := &Server{Log: slog.New(slog.DiscardHandler)}
	seen := codeStatus{}
	for _, err := range []error{
		prefs.ErrVersion, threads.ErrVersion, library.ErrConflict, corpora.ErrConflict, sourcelinks.ErrConflict,
		operations.ErrConflict, knowledge.ErrChanged, reposettings.ErrVersion, projects.ErrVersion, wire.ErrConflict,
		threads.ErrExists, corpora.ErrExists, wire.ErrExists, clients.ErrExists,
		threads.ErrNotFound, accounts.ErrNotFound, wire.ErrNotFound, people.ErrNotFound,
		platform.ErrAgentRetired, wire.ErrRetired, platform.ErrForbidden, auth.ErrForbidden,
		call.ErrInvalid, platform.ErrAction,
	} {
		a := answer(t, func(w http.ResponseWriter) { s.problem(w, err) })
		code, _ := a.body["code"].(string)
		seen.see(t, err.Error(), code, a.status)
	}
	for status, code := range statusCodes {
		seen.see(t, code, code, status)
	}
}

func TestFailAnswersTheCodeOfItsStatus(t *testing.T) {
	for status, code := range statusCodes {
		isProblem(t, code, answer(t, func(w http.ResponseWriter) { fail(w, status, "words for a person") }), status, code)
	}
	// A status with no code of its own is named by its number.
	isProblem(t, "418", answer(t, func(w http.ResponseWriter) { fail(w, http.StatusTeapot, "short and stout") }), http.StatusTeapot, "http_418")
	isProblem(t, "failCode", answer(t, func(w http.ResponseWriter) { failCode(w, 409, codeThreadBeforeSessions, "post it as a conversation") }), 409, codeThreadBeforeSessions)
}

func TestRefusalKeepsItsMembers(t *testing.T) {
	s := &Server{Log: slog.New(slog.DiscardHandler)}
	p := &policy.Policy{Scope: policy.Scope{Kind: policy.Project, Name: "Launch"}, Period: policy.Day}
	a := answer(t, func(w http.ResponseWriter) {
		s.problem(w, &platform.Denied{Decision: policy.Decision{Reason: "the project has used its 1 runs for the day", Limit: policy.LimitRuns, Policy: p}})
	})
	isProblem(t, "refusal", a, 429, codePolicyLimit)
	if a.body["limit"] != "runs" || a.body["remaining"] != float64(0) || a.body["resets_at"] == nil {
		t.Errorf("the refusal lost a member: %v", a.body)
	}
	if scope, _ := a.body["policy"].(map[string]any)["scope"].(map[string]any); scope["name"] != "Launch" {
		t.Errorf("the refusal's policy = %v", a.body["policy"])
	}
}

func TestDecodeAndRoutesAnswerProblems(t *testing.T) {
	a := answer(t, func(w http.ResponseWriter) {
		var v struct{ Name string }
		decode(w, httptest.NewRequest("POST", "/api/agents", strings.NewReader(`{"nope":1}`)), &v)
	})
	isProblem(t, "decode", a, 400, codeInvalidJSON)
	if a.body["detail"] != "request body is not the expected JSON" {
		t.Errorf("decode detail = %v", a.body["detail"])
	}
}

func TestSignInRoutesAnswerProblemsOrText(t *testing.T) {
	ask := func(accept string) *http.Request {
		r := httptest.NewRequest("GET", "/auth/callback", nil)
		if accept != "" {
			r.Header.Set("Accept", accept)
		}
		return r
	}
	a := answer(t, func(w http.ResponseWriter) {
		(&Authn{}).signInProblem(w, ask("application/json"), "expired", "sign-in expired, start again", http.StatusBadRequest)
	})
	isProblem(t, "a script", a, 400, "sign_in_expired")

	// A browser that asked for a page shows a person the words.
	rec := httptest.NewRecorder()
	(&Authn{}).signInProblem(rec, ask("text/html"), "expired", "sign-in expired, start again", http.StatusBadRequest)
	body, _ := io.ReadAll(rec.Body)
	if rec.Code != 400 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") || strings.TrimSpace(string(body)) != "sign-in expired, start again" {
		t.Errorf("a browser got %d %q %q", rec.Code, rec.Header().Get("Content-Type"), body)
	}
}

var updateProblems = flag.Bool("update-problems", false, "write docs/api/problems.md again from problemKinds")

// problemsPage is the problem types page, which every type URI points into.
const problemsPage = "../../docs/api/problems.md"

// problemsMarkdown is the problem types page as problemKinds writes it.
func problemsMarkdown() string {
	var b strings.Builder
	b.WriteString(`# Problem types

<!-- Written from problemKinds in internal/httpapi/problems.go by
go test ./internal/httpapi -run TestProblemCodesAreDocumented -update-problems.
Do not edit it by hand. -->

Every API error is [problem details](index.md#errors). Its ` + "`type`" + ` is
this page with the code as the anchor, for example
` + "`" + problemType + "not_found`" + `. Act on ` + "`code`" + `: a code always comes
with the same status, and it does not change.

| Code | Status | Means |
|------|--------|-------|
`)
	for _, k := range problemKinds {
		fmt.Fprintf(&b, "| <a id=\"%s\"></a>`%s` | `%d` | %s |\n", k.code, k.code, k.status, k.means)
	}
	return b.String()
}

// TestProblemCodesAreDocumented reads, with types, every place this package
// answers a problem, and fails on a code that is not in problemKinds or comes
// with another status there, on a kind that nothing answers, and on a
// problem types page that problemKinds would not write.
func TestProblemCodesAreDocumented(t *testing.T) {
	kinds := map[string]problemKind{}
	pattern := regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	for i, k := range problemKinds {
		if !pattern.MatchString(k.code) || k.status < 400 || k.status > 599 || k.means == "" {
			t.Errorf("problem kind %+v is not a snake_case code, an error status and its meaning", k)
		}
		if i > 0 && problemKinds[i-1].code >= k.code {
			t.Errorf("problemKinds is not in order of code at %s", k.code)
		}
		kinds[k.code] = k
	}

	fset, files, info, pkg := checkedPackage(t)
	answered := map[string]bool{}
	answers := func(where ast.Node, code string, status int) {
		t.Helper()
		answered[code] = true
		k, listed := kinds[code]
		switch {
		case !listed:
			t.Errorf("%s: code %s is not in problemKinds", fset.Position(where.Pos()), code)
		case status != 0 && k.status != status:
			t.Errorf("%s: code %s answers %d, problemKinds says %d", fset.Position(where.Pos()), code, status, k.status)
		}
	}
	text := func(e ast.Expr) (string, bool) {
		if v := info.Types[e].Value; v != nil && v.Kind() == constant.String {
			return constant.StringVal(v), true
		}
		return "", false
	}
	number := func(e ast.Expr) int {
		if v := info.Types[e].Value; v != nil && v.Kind() == constant.Int {
			n, _ := constant.Int64Val(v)
			return int(n)
		}
		return 0
	}
	// These pass on a code or a status they were given, or choose among
	// constants; what they choose from is checked below and by the table.
	forwards := []string{"fail", "failCode", "writeProblem", "pageProblem", "signInProblem", "denied", "proxyLogin"}
	for _, f := range files {
		for _, decl := range f.Decls {
			fn, isFunc := decl.(*ast.FuncDecl)
			if !isFunc || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if set, isSet := n.(*ast.AssignStmt); isSet {
					// A sign-in proxy's reason is the code of its 401.
					for i, lhs := range set.Lhs {
						if sel, isSel := lhs.(*ast.SelectorExpr); isSel && sel.Sel.Name == "reason" && i < len(set.Rhs) {
							if reason, ok := text(set.Rhs[i]); ok {
								answers(set, "sign_in_"+reason, http.StatusUnauthorized)
							}
						}
					}
				}
				call, isCall := n.(*ast.CallExpr)
				if !isCall {
					return true
				}
				var name *ast.Ident
				switch fun := call.Fun.(type) {
				case *ast.Ident:
					name = fun
				case *ast.SelectorExpr:
					name = fun.Sel
				}
				if name == nil {
					return true
				}
				called, isOurs := info.Uses[name].(*types.Func)
				if !isOurs || called.Pkg() != pkg {
					return true
				}
				var code string
				var known bool
				status := 0
				switch called.Name() {
				case "fail":
					status = number(call.Args[1])
					code, known = statusCodes[status]
				case "failCode", "writeProblem":
					status = number(call.Args[1])
					code, known = text(call.Args[2])
				case "pageProblem":
					status = number(call.Args[2])
					code, known = text(call.Args[3])
				case "signInProblem":
					status = number(call.Args[4])
					code, known = text(call.Args[2])
					code = "sign_in_" + code
				default:
					return true
				}
				switch {
				case known && status != 0:
					answers(call, code, status)
				case !slices.Contains(forwards, fn.Name.Name):
					t.Errorf("%s: %s is called with a code or status that is not a constant", fset.Position(call.Pos()), called.Name())
				}
				return true
			})
		}
	}
	// The codes this package names as constants, such as a refusal's.
	for _, name := range pkg.Scope().Names() {
		if c, isConst := pkg.Scope().Lookup(name).(*types.Const); isConst && strings.HasPrefix(name, "code") && c.Val().Kind() == constant.String {
			answered[constant.StringVal(c.Val())] = true
			if _, listed := kinds[constant.StringVal(c.Val())]; !listed {
				t.Errorf("constant %s = %s is not in problemKinds", name, c.Val())
			}
		}
	}
	for _, k := range problemKinds {
		if !answered[k.code] {
			t.Errorf("problemKinds lists %s, which nothing answers", k.code)
		}
	}

	want := problemsMarkdown()
	if *updateProblems {
		if err := os.WriteFile(problemsPage, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(problemsPage)
	if err != nil || string(got) != want {
		t.Errorf("%s is not what problemKinds writes; run go test ./internal/httpapi -run TestProblemCodesAreDocumented -update-problems", problemsPage)
	}
}

func TestMuxRefusalsAreProblems(t *testing.T) {
	f := newFixture(t)
	for _, tt := range []struct {
		method, path string
		status       int
		code, allow  string
	}{
		{"POST", "/healthz", 405, "method_not_allowed", "GET, HEAD"},
		{"GET", "/auth/logout", 405, "method_not_allowed", "POST"},
		{"GET", "/no-such-page", 404, "not_found", ""},
	} {
		req, _ := http.NewRequest(tt.method, f.srv.URL+tt.path, nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		_ = json.NewDecoder(res.Body).Decode(&body)
		_ = res.Body.Close()
		isProblem(t, tt.method+" "+tt.path, answered{status: res.StatusCode, media: res.Header.Get("Content-Type"), body: body}, tt.status, tt.code)
		if res.Header.Get("Allow") != tt.allow {
			t.Errorf("%s %s: Allow = %q, want %q", tt.method, tt.path, res.Header.Get("Allow"), tt.allow)
		}
	}
	// The console's files take only GET and HEAD.
	rec := httptest.NewRecorder()
	spa(t.TempDir(), nil).ServeHTTP(rec, httptest.NewRequest("POST", "/", nil))
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	isProblem(t, "console POST", answered{status: rec.Code, media: rec.Header().Get("Content-Type"), body: body}, 405, "method_not_allowed")
	if rec.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("console POST: Allow = %q", rec.Header().Get("Allow"))
	}
}

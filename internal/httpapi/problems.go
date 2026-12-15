package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// problemType is where the type URI of every problem starts: its code ends
// it. The URI is the entry for the code on the problem types page,
// docs/api/problems.md, which is written from problemKinds.
const problemType = "https://docs.withhumagen.com/api/problems/#"

// problemMediaType is the media type of every error the API answers.
const problemMediaType = "application/problem+json"

// The codes a program acts on. A code names one kind of failure, always with
// the same status, and does not change once published; the words of detail
// are for a person and may.
const (
	// codeVersionConflict is a change refused because what it changes was
	// changed since it was read: read it again and retry.
	codeVersionConflict = "version_conflict"
	// codeThreadBeforeSessions is the conflict POST /api/sessions answers
	// for a surface thread that started as a conversation: the chat service
	// posts the message to POST /api/threads instead.
	codeThreadBeforeSessions = "thread_before_sessions"
	// codeFileNotText is the refusal to read or save as text a working file
	// whose bytes are not text. The console draws such a file as a document,
	// and must not take another refusal for it: the words quote the file's
	// path.
	codeFileNotText = "file_not_text"
	// codeInvalidJSON is a request body that is not the JSON the route takes.
	codeInvalidJSON = "invalid_json"
	// codePermissionRequired is a caller without the route's permission.
	codePermissionRequired = "permission_required"
	// codeNoSuchRoute is a path under /api that no route serves.
	codeNoSuchRoute = "no_such_route"
	// codePolicyLimit is a run a policy's count limit refused (429): runs or
	// tokens in the period, or runs in flight.
	codePolicyLimit = "policy_limit"
	// codeSpendLimit is a run a money limit refused (402): spend in the
	// period, or a call's lease.
	codeSpendLimit = "spend_limit"
	// codeRoomLimit is a run the deployment's own limits refused (429): a
	// conversation's rate or a person's runs in flight.
	codeRoomLimit = "room_limit"
)

// statusCodes is the code of a failure that names no kind of its own: the
// one its status says.
var statusCodes = map[int]string{
	http.StatusBadRequest:            "invalid_request",
	http.StatusUnauthorized:          "unauthorized",
	http.StatusPaymentRequired:       "payment_required",
	http.StatusForbidden:             "forbidden",
	http.StatusNotFound:              "not_found",
	http.StatusMethodNotAllowed:      "method_not_allowed",
	http.StatusConflict:              "conflict",
	http.StatusRequestEntityTooLarge: "request_too_large",
	http.StatusUnsupportedMediaType:  "unsupported_media_type",
	http.StatusUnprocessableEntity:   "unprocessable",
	http.StatusTooManyRequests:       "too_many_requests",
	statusClientClosed:               "request_cancelled",
	http.StatusInternalServerError:   "internal_error",
	http.StatusBadGateway:            "bad_gateway",
	http.StatusServiceUnavailable:    "unavailable",
}

// statusCode is the code a status says, for a failure with none of its own.
func statusCode(status int) string {
	if code, known := statusCodes[status]; known {
		return code
	}
	return "http_" + strconv.Itoa(status)
}

// problemTitle is the short summary of a problem: the status's own words.
func problemTitle(status int) string {
	if status == statusClientClosed {
		return "Client Closed Request"
	}
	if text := http.StatusText(status); text != "" {
		return text
	}
	return "Error"
}

// writeProblem answers a failure as RFC 9457 problem details: type, title,
// status, detail and code, and error, equal to detail, for the clients that
// read it before problem details. ext adds members, such as a refusal's
// limit; it never replaces one of those six.
func writeProblem(w http.ResponseWriter, status int, code, detail string, ext map[string]any) {
	body := make(map[string]any, len(ext)+6)
	for k, v := range ext {
		body[k] = v
	}
	body["type"] = problemType + code
	body["title"] = problemTitle(status)
	body["status"] = status
	body["detail"] = detail
	body["code"] = code
	body["error"] = detail
	w.Header().Set("Content-Type", problemMediaType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// fail answers a failure the status alone tells, with words for a person.
func fail(w http.ResponseWriter, status int, msg string) {
	writeProblem(w, status, statusCode(status), msg, nil)
}

// failCode is fail with a code that names which failure it is.
func failCode(w http.ResponseWriter, status int, code, msg string) {
	writeProblem(w, status, code, msg, nil)
}

// problemKind is one kind of failure: its code, the one status it comes
// with, and what it means, for the problem types page.
type problemKind struct {
	code   string
	status int
	means  string
}

// problemKinds is every code the API answers, by code. Each is an entry on
// docs/api/problems.md, written from this list by
// go test ./internal/httpapi -run TestProblemCodesAreDocumented -update-problems.
// The test fails on a code the server answers that is not listed, on one
// listed that nothing answers, and on a page that differs from this list.
var problemKinds = []problemKind{
	{"account_claimed", 409, "The account is linked to another person in this workspace. They must disconnect it first."},
	{"account_refused", 409, "The account cannot be linked. `detail` says why."},
	{"agent_paused", 409, "The agent is paused."},
	{"agent_protected", 409, "The platform keeps this agent. It cannot be changed or removed here."},
	{"agent_retired", 409, "The agent was retired."},
	{"already_answered", 409, "Nobody is waiting for this answer any more."},
	{"already_exists", 409, "An object with that name exists."},
	{"announcement_gone", 410, "A reply to this announcement starts nothing."},
	{"artifact_invalid", 400, "The artifact is not valid. `detail` says why."},
	{"bad_gateway", 502, "A service the server called failed or refused. `detail` says which."},
	{"call_budget_exceeded", 403, "The call would spend more than the run's budget."},
	{"call_depth_limit", 403, "Calls are nested as deep as they may go."},
	{"call_fan_out_limit", 403, "The run has made as many calls as it may."},
	{"call_policy_invalid", 400, "The call policy is not valid. `detail` says why."},
	{"call_policy_limit", 429, "The call policy is at its limit."},
	{"client_invalid", 400, "The client is not valid. `detail` says why."},
	{"client_limit", 429, "The workspace has as many clients as it may."},
	{"client_managed", 409, "The server's configuration manages this client. It cannot be changed here."},
	{"conflict", 409, "The request conflicts with the current state. `detail` says how."},
	{"connection_auth_busy", 409, "A sign-in to this connection is already in progress."},
	{"connection_auth_invalid", 400, "The request to sign in to a connection is not valid."},
	{"connection_auth_unavailable", 503, "Signing in to connections is not set up, or not available now."},
	{"contract_unmet", 400, "The agent does not meet the event's contract. `detail` says which part."},
	{"conversation_stays", 409, "A conversation that has runs stays in its project and its channel."},
	{"corpus_invalid", 400, "The corpus is not valid. `detail` says why."},
	{"corpus_limit", 429, "The corpus is at a limit. `detail` names it."},
	{"credential_consent_expired", 403, "The consent to add the credential expired. Start again."},
	{"credential_invalid", 400, "The credential is not valid. `detail` says why."},
	{"credential_limit", 429, "As many credentials are kept as may be."},
	{"credential_sign_in_unavailable", 403, "Sign-in could not be recorded while a credential was added. Try again."},
	{"cross_origin_refused", 403, "A browser sent a request that changes something from another origin. Bearer callers are not affected."},
	{"cursor_invalid", 400, "The cursor is not one this server issued."},
	{"default_image_only", 409, "This deployment runs only its default image."},
	{"draining", 503, "The server is stopping and starts no new turns. Try again: another server takes it. `Retry-After` says when."},
	{"eval_busy", 409, "The suite is already running."},
	{"eval_regression", 409, "The change did not pass its evaluation checks. Review its scores before trying again."},
	{"file_not_text", 400, "The file's bytes are not text. Read them from the file's raw route."},
	{"forbidden", 403, "A rule refuses the action. `detail` says which."},
	{"graph_invalid", 400, "The knowledge graph change is not valid. `detail` says why."},
	{"graph_limit", 429, "The knowledge graph is at a limit. `detail` names it."},
	{"handoff_needs_person", 409, "The handoff needs a person: it makes a cycle, or goes more than three hops."},
	{"image_gone", 409, "The session's image was removed or is no longer allowed. Start a new session."},
	{"image_invalid", 400, "The image is not valid. `detail` says why."},
	{"image_name_taken", 409, "Another image has that name."},
	{"inbox_limit", 429, "The inbox is at a limit. `detail` names it."},
	{"internal_error", 500, "A failure on the server. It is logged, and the answer says no more."},
	{"invalid_json", 400, "The body is not JSON, or it has a field the route does not know."},
	{"invalid_request", 400, "The request is not valid. `detail` says why."},
	{"library_invalid", 400, "The library change is not valid. `detail` says why."},
	{"library_limit", 429, "The library is at a limit. `detail` names it."},
	{"memory_ask_unavailable", 409, "Memory cannot be asked now. `detail` says why."},
	{"memory_sensitive", 400, "The note carries personal data, such as an email address or a card number, so it was not stored."},
	{"method_not_allowed", 405, "The path does not take that method. `Allow` lists the ones it takes."},
	{"model_policy_in_use", 409, "A model policy is still in use. `detail` says where."},
	{"model_policy_invalid", 400, "The model policy is not valid. `detail` says why."},
	{"model_provider_in_use", 409, "A model provider is still in use. `detail` says where."},
	{"model_provider_invalid", 400, "The model provider is not valid. `detail` says why."},
	{"name_taken", 409, "The name is taken."},
	{"no_callback", 400, "Under proxy sign-in there is no sign-in callback."},
	{"no_default_agent", 409, "No agent takes a message that names none. Tag an agent."},
	{"no_such_agent", 400, "A setting names an agent that does not exist."},
	{"no_such_route", 404, "No route serves this path."},
	{"no_takers", 409, "No agent took the message."},
	{"not_available", 403, "It is not available to this caller."},
	{"not_found", 404, "No such object, or one the caller may not see. Another workspace's object answers the same."},
	{"not_listening", 409, "Nobody listens in this thread. Mention the app to ask it."},
	{"not_person_scoped", 400, "The provider does not take a person's own credential."},
	{"notification_capacity", 429, "As many native notifications are kept as may be."},
	{"notification_invalid", 400, "The native notification request is not valid."},
	{"operation_denied", 403, "The operation was denied. `detail` says why."},
	{"operation_invalid", 400, "The operation is not valid. `detail` says why."},
	{"original_session_required", 403, "Adding a credential needs the browser session that started it."},
	{"payment_required", 402, "A money limit refused it. `detail` says which."},
	{"permission_required", 403, "The caller lacks the route's permission. `detail` names it."},
	{"person_invalid", 400, "The person's details are not valid. `detail` says why."},
	{"policy_limit", 429, "A policy's count limit refused the run: runs or tokens in the period, or runs in flight. The body is a `Refusal`."},
	{"policy_set_by_admin", 409, "An admin set this policy."},
	{"post_rate_limit", 429, "Too many messages. A person posts at most 30 a minute, and a project takes at most 120, unless the deployment sets `rooms.max_messages_per_person` and `max_messages_per_project`."},
	{"posted_by_person", 403, "A message is posted by a person."},
	{"project_confinement", 409, "A members-only project needs read confinement, which is not built. `detail` says what is missing."},
	{"project_deleted", 409, "The project was deleted."},
	{"project_forbidden", 403, "The project does not allow it. `detail` says why."},
	{"project_in_use", 409, "The project is still in use. `detail` says where."},
	{"project_invalid", 400, "The project is not valid. `detail` says why."},
	{"project_limit", 429, "The workspace has as many projects or project forks as it may."},
	{"project_managed", 409, "The platform file manages this project."},
	{"reconnect_required", 409, "Reconnect this connection to continue."},
	{"repo_settings_invalid", 400, "The repository settings are not valid. `detail` says why."},
	{"repo_settings_limit", 429, "The repository settings are at a limit. `detail` names it."},
	{"request_cancelled", 499, "The caller went away before the answer. Nothing went wrong on the server."},
	{"request_too_large", 413, "The request body is larger than the route accepts: 1 MiB for most routes, more for uploads. `detail` says which limit."},
	{"room_limit", 429, "The deployment's own limits refused the run: a conversation's rate, or a person's runs in flight. The body is a `Refusal`."},
	{"runs_waiting_limit", 403, "Too many runs are waiting on other runs."},
	{"same_account_required", 403, "Add a credential with the account that is signed in."},
	{"sandbox_not_isolated", 409, "This deployment has no isolated sandbox to run a command in."},
	{"sandbox_refused", 400, "The sandbox refused the request. `detail` says why."},
	{"sandbox_unavailable", 503, "The sandbox could not run the command. Try again: `Retry-After` says when."},
	{"schedule_managed", 409, "The platform file manages this schedule."},
	{"session_call_denied", 403, "The session call was denied."},
	{"session_call_invalid", 400, "The session call is not valid. `detail` says why."},
	{"session_not_removed", 503, "The browser is signed out, but its session could not be removed. The session ends at its time."},
	{"settings_invalid", 400, "The settings are not valid. `detail` says why."},
	{"sign_in_elsewhere", 400, "The sign-in was not started from this browser."},
	{"sign_in_expired", 400, "The sign-in expired. Start again."},
	{"sign_in_iap", 401, "Under Identity-Aware Proxy sign-in, the proxy did not vouch for the caller."},
	{"sign_in_refused", 403, "The identity provider refused the sign-in."},
	{"sign_in_tailnet", 401, "Under Tailscale sign-in, the tailnet did not vouch for the caller."},
	{"sign_in_unavailable", 503, "Sign-in is not available now. Try again."},
	{"sign_in_unverified", 403, "The sign-in could not be verified."},
	{"source_in_use", 409, "The knowledge source is still in use. `detail` says where."},
	{"source_link_invalid", 400, "The source link rule is not valid."},
	{"source_link_limit", 429, "The workspace has as many source link rules as it may."},
	{"spend_limit", 402, "A money limit refused the run: spend in the period, or a call's lease. The body is a `Refusal`."},
	{"stop_unavailable", 503, "This server cannot interrupt a run. The run starts nothing more and ends when its current work does."},
	{"store_conflict", 409, "The store refused a change that conflicts with another. Try again."},
	{"structure_kept", 409, "A structure is already kept for this revision of the document. It changes only with the session's text."},
	{"thread_before_sessions", 409, "The surface thread started as a conversation. Post to it with `POST /api/v1/sessions?view=thread`, or start a new thread."},
	{"thread_full", 409, "The thread is full. Start a new thread."},
	{"thread_invalid", 400, "The thread request is not valid. `detail` says why."},
	{"thread_limit", 429, "The thread is at a limit. `detail` names it."},
	{"too_many_requests", 429, "A cap on how many may exist, or on how fast, was reached."},
	{"unauthorized", 401, "No credential, or one that does not verify."},
	{"unavailable", 503, "The server cannot do it now. Try again."},
	{"unprocessable", 422, "The request is well formed but cannot be done. `detail` says why."},
	{"unsupported_media_type", 415, "The request body is not a type the route reads."},
	{"version_conflict", 409, "It changed since it was read. Read it again and retry."},
	{"workspace_busy", 409, "A command is already running in this conversation, run work owns its files, or the workspace runs as many commands as it may. Try again when it ends."},
	{"workspace_conflict", 409, "A file changed since it was read, so the change was not made. Refresh and retry."},
}

// muxProblems answers the mux's own refusals as problem details: a path no
// pattern serves (404) and a method the path does not take (405, with the
// mux's Allow). A request a pattern serves goes straight through; only an
// unmatched one is held, and its answer is a few bytes.
func muxProblems(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		held := &heldAnswer{header: http.Header{}}
		mux.ServeHTTP(held, r)
		switch held.status {
		case http.StatusNotFound:
			fail(w, http.StatusNotFound, "not found")
		case http.StatusMethodNotAllowed:
			w.Header().Set("Allow", held.header.Get("Allow"))
			fail(w, http.StatusMethodNotAllowed, "method not allowed")
		default:
			// The mux's redirect to the path with or without its slash.
			held.status = max(held.status, http.StatusOK)
			held.replay(w)
		}
	})
}

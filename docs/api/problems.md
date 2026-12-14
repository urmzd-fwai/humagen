# Problem types

<!-- Written from problemKinds in internal/httpapi/problems.go by
go test ./internal/httpapi -run TestProblemCodesAreDocumented -update-problems.
Do not edit it by hand. -->

Every API error is [problem details](index.md#errors). Its `type` is
this page with the code as the anchor, for example
`https://docs.withhumagen.com/api/problems/#not_found`. Act on `code`: a code always comes
with the same status, and it does not change.

| Code | Status | Means |
|------|--------|-------|
| <a id="account_claimed"></a>`account_claimed` | `409` | The account is linked to another person in this workspace. They must disconnect it first. |
| <a id="account_refused"></a>`account_refused` | `409` | The account cannot be linked. `detail` says why. |
| <a id="agent_paused"></a>`agent_paused` | `409` | The agent is paused. |
| <a id="agent_protected"></a>`agent_protected` | `409` | The platform keeps this agent. It cannot be changed or removed here. |
| <a id="agent_retired"></a>`agent_retired` | `409` | The agent was retired. |
| <a id="already_answered"></a>`already_answered` | `409` | Nobody is waiting for this answer any more. |
| <a id="already_exists"></a>`already_exists` | `409` | An object with that name exists. |
| <a id="announcement_gone"></a>`announcement_gone` | `410` | A reply to this announcement starts nothing. |
| <a id="artifact_invalid"></a>`artifact_invalid` | `400` | The artifact is not valid. `detail` says why. |
| <a id="bad_gateway"></a>`bad_gateway` | `502` | A service the server called failed or refused. `detail` says which. |
| <a id="call_budget_exceeded"></a>`call_budget_exceeded` | `403` | The call would spend more than the run's budget. |
| <a id="call_depth_limit"></a>`call_depth_limit` | `403` | Calls are nested as deep as they may go. |
| <a id="call_fan_out_limit"></a>`call_fan_out_limit` | `403` | The run has made as many calls as it may. |
| <a id="call_policy_invalid"></a>`call_policy_invalid` | `400` | The call policy is not valid. `detail` says why. |
| <a id="call_policy_limit"></a>`call_policy_limit` | `429` | The call policy is at its limit. |
| <a id="client_invalid"></a>`client_invalid` | `400` | The client is not valid. `detail` says why. |
| <a id="client_limit"></a>`client_limit` | `429` | The workspace has as many clients as it may. |
| <a id="client_managed"></a>`client_managed` | `409` | The server's configuration manages this client. It cannot be changed here. |
| <a id="conflict"></a>`conflict` | `409` | The request conflicts with the current state. `detail` says how. |
| <a id="connection_auth_busy"></a>`connection_auth_busy` | `409` | A sign-in to this connection is already in progress. |
| <a id="connection_auth_invalid"></a>`connection_auth_invalid` | `400` | The request to sign in to a connection is not valid. |
| <a id="connection_auth_unavailable"></a>`connection_auth_unavailable` | `503` | Signing in to connections is not set up, or not available now. |
| <a id="contract_unmet"></a>`contract_unmet` | `400` | The agent does not meet the event's contract. `detail` says which part. |
| <a id="conversation_stays"></a>`conversation_stays` | `409` | A conversation that has runs stays in its project and its channel. |
| <a id="corpus_invalid"></a>`corpus_invalid` | `400` | The corpus is not valid. `detail` says why. |
| <a id="corpus_limit"></a>`corpus_limit` | `429` | The corpus is at a limit. `detail` names it. |
| <a id="credential_consent_expired"></a>`credential_consent_expired` | `403` | The consent to add the credential expired. Start again. |
| <a id="credential_invalid"></a>`credential_invalid` | `400` | The credential is not valid. `detail` says why. |
| <a id="credential_limit"></a>`credential_limit` | `429` | As many credentials are kept as may be. |
| <a id="credential_sign_in_unavailable"></a>`credential_sign_in_unavailable` | `403` | Sign-in could not be recorded while a credential was added. Try again. |
| <a id="cross_origin_refused"></a>`cross_origin_refused` | `403` | A browser sent a request that changes something from another origin. Bearer callers are not affected. |
| <a id="cursor_invalid"></a>`cursor_invalid` | `400` | The cursor is not one this server issued. |
| <a id="default_image_only"></a>`default_image_only` | `409` | This deployment runs only its default image. |
| <a id="draining"></a>`draining` | `503` | The server is stopping and starts no new turns. Try again: another server takes it. `Retry-After` says when. |
| <a id="eval_busy"></a>`eval_busy` | `409` | The suite is already running. |
| <a id="eval_regression"></a>`eval_regression` | `409` | The change did not pass its evaluation checks. Review its scores before trying again. |
| <a id="file_not_text"></a>`file_not_text` | `400` | The file's bytes are not text. Read them from the file's raw route. |
| <a id="forbidden"></a>`forbidden` | `403` | A rule refuses the action. `detail` says which. |
| <a id="graph_invalid"></a>`graph_invalid` | `400` | The knowledge graph change is not valid. `detail` says why. |
| <a id="graph_limit"></a>`graph_limit` | `429` | The knowledge graph is at a limit. `detail` names it. |
| <a id="handoff_needs_person"></a>`handoff_needs_person` | `409` | The handoff needs a person: it makes a cycle, or goes more than three hops. |
| <a id="image_gone"></a>`image_gone` | `409` | The session's image was removed or is no longer allowed. Start a new session. |
| <a id="image_invalid"></a>`image_invalid` | `400` | The image is not valid. `detail` says why. |
| <a id="image_name_taken"></a>`image_name_taken` | `409` | Another image has that name. |
| <a id="inbox_limit"></a>`inbox_limit` | `429` | The inbox is at a limit. `detail` names it. |
| <a id="internal_error"></a>`internal_error` | `500` | A failure on the server. It is logged, and the answer says no more. |
| <a id="invalid_json"></a>`invalid_json` | `400` | The body is not JSON, or it has a field the route does not know. |
| <a id="invalid_request"></a>`invalid_request` | `400` | The request is not valid. `detail` says why. |
| <a id="library_invalid"></a>`library_invalid` | `400` | The library change is not valid. `detail` says why. |
| <a id="library_limit"></a>`library_limit` | `429` | The library is at a limit. `detail` names it. |
| <a id="memory_ask_unavailable"></a>`memory_ask_unavailable` | `409` | Memory cannot be asked now. `detail` says why. |
| <a id="memory_sensitive"></a>`memory_sensitive` | `400` | The note carries personal data, such as an email address or a card number, so it was not stored. |
| <a id="method_not_allowed"></a>`method_not_allowed` | `405` | The path does not take that method. `Allow` lists the ones it takes. |
| <a id="model_policy_in_use"></a>`model_policy_in_use` | `409` | A model policy is still in use. `detail` says where. |
| <a id="model_policy_invalid"></a>`model_policy_invalid` | `400` | The model policy is not valid. `detail` says why. |
| <a id="model_provider_in_use"></a>`model_provider_in_use` | `409` | A model provider is still in use. `detail` says where. |
| <a id="model_provider_invalid"></a>`model_provider_invalid` | `400` | The model provider is not valid. `detail` says why. |
| <a id="name_taken"></a>`name_taken` | `409` | The name is taken. |
| <a id="no_callback"></a>`no_callback` | `400` | Under proxy sign-in there is no sign-in callback. |
| <a id="no_default_agent"></a>`no_default_agent` | `409` | No agent takes a message that names none. Tag an agent. |
| <a id="no_such_agent"></a>`no_such_agent` | `400` | A setting names an agent that does not exist. |
| <a id="no_such_route"></a>`no_such_route` | `404` | No route serves this path. |
| <a id="no_takers"></a>`no_takers` | `409` | No agent took the message. |
| <a id="not_available"></a>`not_available` | `403` | It is not available to this caller. |
| <a id="not_found"></a>`not_found` | `404` | No such object, or one the caller may not see. Another workspace's object answers the same. |
| <a id="not_listening"></a>`not_listening` | `409` | Nobody listens in this thread. Mention the app to ask it. |
| <a id="not_person_scoped"></a>`not_person_scoped` | `400` | The provider does not take a person's own credential. |
| <a id="notification_capacity"></a>`notification_capacity` | `429` | As many native notifications are kept as may be. |
| <a id="notification_invalid"></a>`notification_invalid` | `400` | The native notification request is not valid. |
| <a id="operation_denied"></a>`operation_denied` | `403` | The operation was denied. `detail` says why. |
| <a id="operation_invalid"></a>`operation_invalid` | `400` | The operation is not valid. `detail` says why. |
| <a id="original_session_required"></a>`original_session_required` | `403` | Adding a credential needs the browser session that started it. |
| <a id="payment_required"></a>`payment_required` | `402` | A money limit refused it. `detail` says which. |
| <a id="permission_required"></a>`permission_required` | `403` | The caller lacks the route's permission. `detail` names it. |
| <a id="person_invalid"></a>`person_invalid` | `400` | The person's details are not valid. `detail` says why. |
| <a id="policy_limit"></a>`policy_limit` | `429` | A policy's count limit refused the run: runs or tokens in the period, or runs in flight. The body is a `Refusal`. |
| <a id="policy_set_by_admin"></a>`policy_set_by_admin` | `409` | An admin set this policy. |
| <a id="post_rate_limit"></a>`post_rate_limit` | `429` | Too many messages. A person posts at most 30 a minute, and a project takes at most 120, unless the deployment sets `rooms.max_messages_per_person` and `max_messages_per_project`. |
| <a id="posted_by_person"></a>`posted_by_person` | `403` | A message is posted by a person. |
| <a id="project_confinement"></a>`project_confinement` | `409` | A members-only project needs read confinement, which is not built. `detail` says what is missing. |
| <a id="project_deleted"></a>`project_deleted` | `409` | The project was deleted. |
| <a id="project_forbidden"></a>`project_forbidden` | `403` | The project does not allow it. `detail` says why. |
| <a id="project_in_use"></a>`project_in_use` | `409` | The project is still in use. `detail` says where. |
| <a id="project_invalid"></a>`project_invalid` | `400` | The project is not valid. `detail` says why. |
| <a id="project_limit"></a>`project_limit` | `429` | The workspace has as many projects or project forks as it may. |
| <a id="project_managed"></a>`project_managed` | `409` | The platform file manages this project. |
| <a id="reconnect_required"></a>`reconnect_required` | `409` | Reconnect this connection to continue. |
| <a id="repo_settings_invalid"></a>`repo_settings_invalid` | `400` | The repository settings are not valid. `detail` says why. |
| <a id="repo_settings_limit"></a>`repo_settings_limit` | `429` | The repository settings are at a limit. `detail` names it. |
| <a id="request_cancelled"></a>`request_cancelled` | `499` | The caller went away before the answer. Nothing went wrong on the server. |
| <a id="request_too_large"></a>`request_too_large` | `413` | The request body is larger than the route accepts: 1 MiB for most routes, more for uploads. `detail` says which limit. |
| <a id="room_limit"></a>`room_limit` | `429` | The deployment's own limits refused the run: a conversation's rate, or a person's runs in flight. The body is a `Refusal`. |
| <a id="runs_waiting_limit"></a>`runs_waiting_limit` | `403` | Too many runs are waiting on other runs. |
| <a id="same_account_required"></a>`same_account_required` | `403` | Add a credential with the account that is signed in. |
| <a id="sandbox_not_isolated"></a>`sandbox_not_isolated` | `409` | This deployment has no isolated sandbox to run a command in. |
| <a id="sandbox_refused"></a>`sandbox_refused` | `400` | The sandbox refused the request. `detail` says why. |
| <a id="sandbox_unavailable"></a>`sandbox_unavailable` | `503` | The sandbox could not run the command. Try again: `Retry-After` says when. |
| <a id="schedule_managed"></a>`schedule_managed` | `409` | The platform file manages this schedule. |
| <a id="session_call_denied"></a>`session_call_denied` | `403` | The session call was denied. |
| <a id="session_call_invalid"></a>`session_call_invalid` | `400` | The session call is not valid. `detail` says why. |
| <a id="session_not_removed"></a>`session_not_removed` | `503` | The browser is signed out, but its session could not be removed. The session ends at its time. |
| <a id="settings_invalid"></a>`settings_invalid` | `400` | The settings are not valid. `detail` says why. |
| <a id="sign_in_elsewhere"></a>`sign_in_elsewhere` | `400` | The sign-in was not started from this browser. |
| <a id="sign_in_expired"></a>`sign_in_expired` | `400` | The sign-in expired. Start again. |
| <a id="sign_in_iap"></a>`sign_in_iap` | `401` | Under Identity-Aware Proxy sign-in, the proxy did not vouch for the caller. |
| <a id="sign_in_refused"></a>`sign_in_refused` | `403` | The identity provider refused the sign-in. |
| <a id="sign_in_tailnet"></a>`sign_in_tailnet` | `401` | Under Tailscale sign-in, the tailnet did not vouch for the caller. |
| <a id="sign_in_unavailable"></a>`sign_in_unavailable` | `503` | Sign-in is not available now. Try again. |
| <a id="sign_in_unverified"></a>`sign_in_unverified` | `403` | The sign-in could not be verified. |
| <a id="source_in_use"></a>`source_in_use` | `409` | The knowledge source is still in use. `detail` says where. |
| <a id="source_link_invalid"></a>`source_link_invalid` | `400` | The source link rule is not valid. |
| <a id="source_link_limit"></a>`source_link_limit` | `429` | The workspace has as many source link rules as it may. |
| <a id="spend_limit"></a>`spend_limit` | `402` | A money limit refused the run: spend in the period, or a call's lease. The body is a `Refusal`. |
| <a id="stop_unavailable"></a>`stop_unavailable` | `503` | This server cannot interrupt a run. The run starts nothing more and ends when its current work does. |
| <a id="store_conflict"></a>`store_conflict` | `409` | The store refused a change that conflicts with another. Try again. |
| <a id="structure_kept"></a>`structure_kept` | `409` | A structure is already kept for this revision of the document. It changes only with the session's text. |
| <a id="thread_before_sessions"></a>`thread_before_sessions` | `409` | The surface thread started as a conversation. Post to it with `POST /api/v1/sessions?view=thread`, or start a new thread. |
| <a id="thread_full"></a>`thread_full` | `409` | The thread is full. Start a new thread. |
| <a id="thread_invalid"></a>`thread_invalid` | `400` | The thread request is not valid. `detail` says why. |
| <a id="thread_limit"></a>`thread_limit` | `429` | The thread is at a limit. `detail` names it. |
| <a id="too_many_requests"></a>`too_many_requests` | `429` | A cap on how many may exist, or on how fast, was reached. |
| <a id="unauthorized"></a>`unauthorized` | `401` | No credential, or one that does not verify. |
| <a id="unavailable"></a>`unavailable` | `503` | The server cannot do it now. Try again. |
| <a id="unprocessable"></a>`unprocessable` | `422` | The request is well formed but cannot be done. `detail` says why. |
| <a id="unsupported_media_type"></a>`unsupported_media_type` | `415` | The request body is not a type the route reads. |
| <a id="version_conflict"></a>`version_conflict` | `409` | It changed since it was read. Read it again and retry. |
| <a id="workspace_busy"></a>`workspace_busy` | `409` | A command is already running in this conversation, run work owns its files, or the workspace runs as many commands as it may. Try again when it ends. |
| <a id="workspace_conflict"></a>`workspace_conflict` | `409` | A file changed since it was read, so the change was not made. Refresh and retry. |

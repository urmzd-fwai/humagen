# Model data guard

The API and workers send each embedding batch to an isolated CPU detector over mutual TLS. The guard checks the deployment's destination allow-list and blocks the full batch when it detects private text. A missing decision stops the provider call. Knowledge and catalog search can still use their lexical indexes.

The guard uses OpenAI Privacy Filter Q4 and pattern checks. It verifies the model files and runs the synthetic recall cases before accepting traffic. The model runs entirely inside the pod. Each audit record contains the configured destination and category counts. Counts include token labels and pattern matches. They do not measure unique people or entities.

## Prepare the deployment

1. Use the `repository@sha256:…` reference from the **Publish tested guard** job in the Humagen release. This production image targets Linux AMD64.
2. The release image includes the three pinned model files below. The guard verifies their SHA-256 hashes before serving. Set `modelClaim` only when supplying the same files through a read-only volume.
3. Issue the server certificate for the guard Service DNS name. Create separate server and client TLS Secrets. Each Secret contains `tls.crt`, `tls.key`, and `ca.crt`. The server trusts only the workload client CA. The workloads trust only the guard server CA. Restart pods after rotating identities.
4. Configure the chart values below. Set the image to the published SHA-256 digest. Use separate client and server TLS Secrets. Use exact provider destinations. The OpenAI-compatible embedder uses its full embeddings URL. Vertex uses its configured API base URL. The local hashing embedder uses `local:hashing`.
5. Enforce Kubernetes NetworkPolicy in the cluster. The chart permits ingress from this release's API and workers. The guard has no outbound network access or mounted service account token.

| Model artifact | Pinned source |
| --- | --- |
| Tokenizer | [tokenizer.json](https://huggingface.co/openai/privacy-filter/resolve/7ffa9a043d54d1be65afb281eddf0ffbe629385b/tokenizer.json) |
| CPU graph | [model_q4.onnx](https://huggingface.co/openai/privacy-filter/resolve/7ffa9a043d54d1be65afb281eddf0ffbe629385b/onnx/model_q4.onnx) |
| Weights | [model_q4.onnx_data](https://huggingface.co/openai/privacy-filter/resolve/7ffa9a043d54d1be65afb281eddf0ffbe629385b/onnx/model_q4.onnx_data) |

```yaml
dataGuard:
  enabled: true
  image: "<registry>/humagen-data-guard@sha256:<digest>"
  policySecret: model-egress-policy
  serverTLSSecret: guard-server
  clientTLSSecret: guard-client
  destinations:
    - https://api.openai.com/v1/embeddings
```

The chart passes `-require-embedding-guard` and `-require-chat-guard` to the API and workers. Both workloads need binaries that accept these flags.

### Capacity

One guard pod answers `workers` times `threads` requests at once, and the guard answers that many times its pods. Raise these chart values as the API and workers grow. Defaults are one pod, one worker and one thread.

| Chart value | Default | What it sets |
| --- | --- | --- |
| `dataGuard.replicas` | 1 | Guard pods. Ignored when `dataGuard.autoscaling.enabled` is on. |
| `dataGuard.autoscaling` | off | A HorizontalPodAutoscaler on CPU, from `minReplicas` to `maxReplicas`. |
| `dataGuard.workers` | 1 | Gunicorn worker processes per pod (`GUARD_WORKERS`). Each loads its own copy of the model. |
| `dataGuard.threads` | 1 | Threads per worker (`GUARD_THREADS`). They share the worker's model. |
| `dataGuard.cpuRequest`, `cpuLimit` | 500m, 2 | The detector runs one inference thread per whole CPU of the limit, shared among the workers. |
| `dataGuard.memoryRequest`, `memoryLimit` | 2Gi, 4Gi | Raise them with `workers`. |

Each API and worker process holds at most `system.spec.data_guard.max_conns` connections to the guard, 4 by default, for chat and for embeddings each. A request past the limit waits for a free connection. Raise it so that the processes together can use the guard's capacity.

## Chat requests

Create the Secret named by `dataGuard.policySecret` with a `policy.json` key. Mount it only in the guard.
Use the stored tenant and project names. The guard checks the mounted file on every request.
A missing project, unreadable file, or invalid policy stops delivery.

| Input | Permitted destination |
| --- | --- |
| Public text | An endpoint in the project's `public` list |
| Text matching project categories | An endpoint permitted by every matching category |
| Detected personal data or secrets in chat text | Redacted copy at an approved endpoint, after the copy passes every check |
| Tenant names or findings that cannot be removed safely | None |
| Embedding input without a project | Local hashing when enabled for that tenant and free of detected private data |

The example uses synthetic names. The phrase exception applies only to the tenant dictionary.
The detector and secret patterns still inspect the complete text. Retries and fallbacks repeat all checks.

```json
{
  "version": 2,
  "tenants": {
    "example": {
      "names": {"moonbeam": ["moonbeam bridge"]},
      "workspace": [],
      "projects": {
        "Research": {
          "public": [
            "https://models.example/v1/chat/completions",
            "https://research.example/v1/chat/completions"
          ],
          "categories": {
            "research": {
              "terms": ["cirrus layer"],
              "destinations": ["https://research.example/v1/chat/completions"]
            },
            "embargo": {"terms": ["early snow"], "destinations": []}
          }
        }
      }
    }
  }
}
```

Version 2 supports up to 32 project categories and 128 terms per project.
Each category may use a subset of the project's public destinations.
An empty destination list blocks every request that matches that category.
Mixed-category requests stop when the matching categories share no endpoint.
The audit records project matches under `project_term` to keep category names and terms private.
Existing version 1 policies continue to use their `restricted` list for all project terms.

A version 2 project may set `"inspect"`: `"model"` (the default) or `"secrets"`.
With `"secrets"`, the project's chat requests skip the privacy model, parsing and redaction.
The guard runs only the secret patterns (credential formats and private key headers) over the raw request, every string in it, decoded, including JSON held in a string, across decoded field and value concatenations (including repeated text fields), and what each long base64 run decodes to, so a base64 private key in a Kubernetes Secret is found.
A match refuses the whole request. The project's tenant names and terms still apply, on the decoded text, and so does the 64 KiB document limit.
Base64 is decoded up to three levels deep, also from a run's next three characters so a diff's `+` cannot shift it, and a headerless DER private key (PKCS #1, PKCS #8 or SEC 1) found that way counts as a secret. A certificate or a public key does not.
Anything the guard cannot read completely is refused: invalid JSON, nesting deeper than 32 levels, duplicate object keys, and media (image, document, audio and file blocks, data URLs, and base64 that decodes to an image or a PDF). A reasoning token (a thinking signature, redacted thinking or encrypted reasoning) must pass the same ciphertext check as on the model path.
Known gaps in this mode: base64 split across fields, text encoded as UTF-16 or compressed before base64, a key right after a literal `\n` in text that is not JSON, and credential formats the secret patterns do not name.
The audit line for such a request carries `"inspect": "secrets"` in place of a review.
Embedding requests for the project still use the model.
Use it only where the model costs more than it protects, such as reviews of public code: names, emails and card numbers are no longer caught there.

Include every project endpoint in the deployment allow-list. Restrict Secret access to people authorized to maintain the dictionary.
Apply the matching guard and workload versions together. An older version cannot authorize a new client's request.

Add each permitted chat endpoint to `dataGuard.destinations`. Use the final HTTPS URL, including its path. For example, an OpenAI Chat Completions deployment uses `https://api.openai.com/v1/chat/completions`. Each SDK attempt requires a fresh decision for its destination. The service checks the serialized request, including system instructions, conversation history, and tool definitions. Provider credentials stay in the SDK transport. Network providers inherited from environment variables require an explicit model declaration in guarded deployments.

Anthropic and OpenAI workload identity exchanges send only the declared identity and its freshly obtained assertion to the provider's fixed token endpoint. The exchange cannot carry model data. Every model request still requires a guard decision on its complete payload.

The supported text formats are Chat Completions, Responses with storage disabled, Anthropic Messages, and Google streaming generation. The guard rejects unknown formats, media blocks, encoded payloads, hosted tools, and requests above its limits. A long run of letters, digits and `/` counts as encoded unless it reads as a file or URL path. A series of short slash-delimited fragments or fragments whose combined characters read as encoded bytes is refused, even if the individual segments look harmless. This heuristic is not a general decoder for arbitrary encodings. Text that starts with `[` or `{` but is not JSON is inspected as text. It accepts typed Anthropic adaptive thinking settings and checks long text requests in overlapping token windows. A later turn carries the model's own reasoning back: Anthropic thinking and redacted thinking blocks, and Responses reasoning items. The guard inspects the reasoning text but never rewrites it, because the provider's signature covers it. A finding in it stops delivery. The signature, redacted thinking and encrypted reasoning go back unchanged. The detector does not read them, because only the provider can. Each must read as encoded bytes and decode as base64 to at least 32 bytes that are not UTF-8 text, and the card, ID and secret pattern checks still apply to it. This rejects a token that is only words. Text appended to a real token, or compressed or re-encoded before base64, cannot be told apart from ciphertext. It inspects the complete input, including text split across fields. The exact identifiers `claude-sonnet-4-6` and `claude-sonnet-5-5` have an exception in the top-level Anthropic model field. The detector checks those same strings if they occur in user content.

The guard refuses a chat request over 64 KiB. With the guard on, `web_fetch` returns at most 8,000 characters of a page, and the pages of one turn add at most about 20,000 bytes to its requests, counted as they appear there. After that a read answers that the turn has no room for another page. The web tools themselves go out from the server, not through the guard: a query or an address an agent writes is not checked. Leave `web_search` and `web_fetch` out of `run.ceilings.tools` where that matters.

### Long runs and media

With the guard on, Humagen fits each model request to the guard before it sends it. The guard still inspects every request whole, and its limit does not change.

1. Humagen replaces each image, audio clip, video, document and file with a short note, for example `[image omitted: the data guard cannot inspect images]`. This covers a tool's result, such as a browser screenshot, a person's attachment and a model's own output. A data URL in text gets a note too. The model reads the note, so it knows the media was there.
2. In a project it inspects with its model, the guard reads at most 1,024 separate text fields in one request: each key, string and number. A simple tool step takes about 20. The guard refuses such a request without a reason. Humagen counts the request's fields by the guard's own rules, and only when that count is over 1,024 does it take the refusal for one about fields. It then folds the oldest completed tool steps, eight at a time, into a pair of notes, and sends the request again. Humagen counts the conversation's messages apart from the rest of the request: the instructions and tool definitions stay the same however the conversation is folded. So it folds the messages by the share of its estimate the guard counted for them, and each format, with its own number of fields a step and a tool, fits in one fold. For the rest of the turn it folds each request before it is sent. A project that inspects secrets alone reads any number of fields, so its requests are never folded. The first note names the calls the steps made, and the second says their results are left out. Each call stays paired with its result, and the messages keep their order. Humagen never folds the person's messages, the newest tool results, or a step whose reasoning carries a provider's signature.
3. An agent's tool definitions go with every request, and many tools can take most of the 1,024 fields. The entry agent's tools took nearly all of them, so the guard refused its second request. A guarded run whose tool definitions would take more than half either limit (512 fields or an estimated 32 KiB) sends only a few tools and `tool_search`. Humagen counts the definitions as the heaviest format writes them, OpenAI Chat Completions, whichever provider the run uses. `tool_search` names the tools the run holds back, and tells the model to search for a tool by name before it decides the tool is unavailable. It names only plain tool names (letters, digits, `_` and `-`, at most 64 characters) and counts the others, which the model finds by searching. A search returns at most 3 tool names; their full definitions appear only in the next model request, not also in the search result. The whole visible window is bounded by both budgets, including the pinned tools and search itself. A successful later search replaces the previous step’s discoveries; parallel searches in one step share the window. Unloaded tools can be found again. A tool too large for the remaining window is skipped. Required core tools stay pinned; if their definitions or the irreducible conversation exceed the guard limits, the request still fails closed.
   - The run always sends these tools when the agent has them: `get_context`, `agent`, `web_search`, `web_fetch`, `search_conversations`, `start_review`, `submit_review` and `ask_person`.
   - The run also always sends the person's own plugin tools when they fit within the 512 fields beside those. Otherwise the model finds them with the search.
   - `tool_search` searches only the tools the agent has in this run, never those of another agent or another person. A tool it finds still waits for approval where the agent's approvals say so.
   - A guarded eval and both revisions of the eval gate use the same field threshold and disclosure policy, with fresh discovery state for every case. The replay reads the current production definitions of the explicitly granted registry tools (even ones absent from the recording), including their descriptions, required arguments and parameter schemas. For legacy cases a gate holds one such catalog per revision across its cases. It gives the SDK only these definitions, not live tool handlers: calls still consume matching recorded outcomes, and a missing outcome fails the evaluation.
   - A guarded replay with an unresolved schema fails before calling the model; it does not assume an empty or inferred schema is cheap. Tool groups still require explicit recorded names. No live MCP session, credential, approval or source run identity is used to build the replay catalog. Unguarded replay keeps its original inferred signatures.
   - New guarded cases captured by the builder retain the schema-only catalog for the source run's pinned definition as it exists **at case capture**, including unused tools, the definition digest, a schema format version, a guarded-policy version and a content digest. This is not proof of precisely what the original run sent: an older run's schema may have changed before capture, and run-specific availability, dynamic descriptions and provider-native tools are not captured. After capture both gate revisions use the same retained catalog and their own explicit grants; a removed grant is not restored, and a newly granted tool absent from the catalog fails before the model. A changed or unsupported snapshot or guarded-policy version fails closed. The server retains the bytes on suite edits without exposing them in suite views. Existing traces without a catalog continue to use the current-catalog fallback; recapture to freeze their definitions. Bump the guarded replay policy version when field counting, selection, schema interpretation or discovery semantics change.
   - A run without the guard, and a guarded run with fewer tools, sends every tool.
4. When a request would be over 64 KiB, Humagen cuts it before it goes out. Tool output goes first and a person's words go last, each oldest first:
   1. Older tool results are removed, with a note that says how large each was.
   2. The model's own text and the arguments of its tool calls, nested ones included, are shortened.
   3. The newest tool results are shortened, and keep their start.
   4. The person's other messages are shortened.

   The system prompt, the tools, the person's first and newest messages and the model's reasoning are never cut. The person's messages are known by who wrote them, not by their role: a message Humagen or the Humagen SDK adds, such as the prompt at the step limit, is not the person's.
5. Humagen measures the request before the provider encodes it, with an allowance for each block's markup, and the transport measures its exact bytes and fields. If it is still over a limit, Humagen cuts or folds it further and sends it again, at most three times in all. It never sends the same bytes twice.
6. A request that is still over a limit fails. Humagen does not try a fallback model, because that model meets the same limit.

The run shows a step, **Shortened the conversation for the data guard** or **Left out media for the data guard**, the first time in a turn that either happens. The step gives counts and sizes only, never the content that was cut.

The run's own history is not changed: each request is cut again from the full conversation. A long PR review or coding run keeps working, with its oldest steps folded and its oldest tool output removed first. A run whose steps carry signed reasoning, such as a model that thinks before each call, can still reach the field limit, because those steps are never folded. Start a new conversation then.

### When the guard holds a request back

A run that the guard holds back fails with the reason. The error starts with `data guard: request withheld by policy` when the guard refused, or `data guard: no verified decision` when it made no decision. The rest says why. It never quotes the request.

| Reason in the error | What it means | What to do |
| --- | --- | --- |
| `... the agent's instructions and tool definitions alone take N of them, too many for a project the guard inspects with its model` | The agent's instructions and tools leave the conversation too little room: they alone are over the limit, or the conversation, folded as far as it goes, would fit without them. When the conversation alone is over the limit, the refusal does not name the tools. A run sends only a few tools when it has many, so this means the tools it always sends, or those it found, take too many fields. | Give the agent fewer tools, or send a new message: each message starts again from the tools the run always sends. |
| `chat request has N separate text fields, more than the 1024 the guard reads at once` | The request has more fields than the guard reads even after Humagen folded it, for example because its steps carry signed reasoning. | Start a new conversation, or ask for less at once. |
| `chat request exceeds 65536 bytes` | The request is over 64 KiB even after Humagen cut it. The system prompt, the tools and the newest message alone are too large. | Start a new conversation, or ask for less at once. |
| `the guard's policy refused the request to <host>` | The project's policy does not list this model, or the request holds a secret, a tenant name, a restricted term or personal data the guard could not redact. The guard does not say which. | Ask an admin to check the project's entry in `policy.json`. A fallback model at another address is still tried. |
| `the guard could not read the request` | The request holds something the guard cannot inspect: encoded data such as long base64 text, more than 1024 separate text fields, or a format it does not know. | Start a new conversation without that content. |
| `the run has no project for the guard to check its request against` | The guard decides only within a project. | Start the conversation in a project. |
| `the run's project changed while the guard was deciding` | The conversation moved to another project during the check. | Try again. |
| `the guard did not answer within 1m30s` | Inspection took longer than the workload waits. A large request takes longer. | Try again, or ask for less at once. Raise the guard's capacity if it keeps happening. |
| `the guard could not be reached`, `the guard failed while inspecting the request` | The guard is down, failed, or gave an answer the workload could not verify. | Try again shortly. Check the guard's pods and logs. |

The console, Slack and GitHub say the same reason in plain words. GitHub uses fixed text and never quotes the error.

Chat redaction replaces detected spans in decoded text and tool data with `…` inside the guard. If a finding persists in prose, the guard can remove the affected line. A tool definition with a flagged protocol field can be omitted without changing the tool's name or calling convention. The guard rewrites a request at most twice. Each pass inspects the exact copy again from the start, and the guard releases a copy only when that inspection finds nothing. The original request must still meet tenant and project destination rules.

A code review carries identifiers that the detector reads as private data. A detector label inside one of these structural identifiers is not a finding:

| Identifier | Shape |
| --- | --- |
| Commit hash or digest | Lowercase hex of 7 to 12, 40 or 64 characters, with a digit and a letter |
| Diff index line | `index <hex>..<hex> <mode>` |
| Link to a repository object | `https://github.com/<owner>/<repo>/` then `pull`, `issues`, `commit`, `compare` or `actions/runs` with numbers, commits and review anchors; the `api.github.com/repos/…` forms; `github://<owner>/<repo>/pull/<n>`; the reference `<owner>/<repo>#<n>` |
| Link to a file at a commit | `https://github.com/<owner>/<repo>/blob/<commit>` and the `#L<line>` anchor; the file path is still inspected |
| GitHub tool data | Field names of the GitHub connector, and numeric IDs, pages and lines in the arguments and results of `github_*` tools |
| Humagen's fence | The `<github-data id="…">` lines, the sentence before them, and the connector's untrusted data notice |

The pattern checks for card, bank and ID numbers, secret formats and private keys apply everywhere, these identifiers included. Everything else, such as names, emails, phones and addresses in a description, a comment, a path or code, is inspected and redacted as before.

The guard never rewrites the fence or the sentence before it. A copy whose fence lines differ from the original is refused. A finding that no rewrite can remove, such as one in a JSON number, an object key or the fence, stops delivery after the first pass. The guard estimates the next inspection's cost from the one that just finished. When only one further inspection fits within its 80-second budget, it removes flagged lines in the first rewrite to give verification time. It refuses if even one further inspection is predicted to exceed that budget. Each inference batch checks the deadline before starting, and a completed inspection that ran out of time also withholds the document. The workload waits 90 seconds. The guard checks the exact replacement JSON before the SDK forwards it. The audit records the destination, category counts and, for chat redaction, the outcome (`redacted`, `remaining_text`, `remaining_structure`, `fence`, `thinking` or `time_limit`), number of passes and number of omitted tools. Embedding requests still withhold the full batch on a finding.

IAP, OIDC, and Okta require a chat guard. Without a configured guard, these deployments can start, but external chat factories refuse to build. The protected registry accepts model descriptions and constructs the SDK providers. It rejects custom provider factories, routers and turn runtimes.

The client requires a guard for every configured embedder under IAP, OIDC, or Okta. Other sign-in modes can enable it with the same two variables the chart sets, `HUMAGEN_DATA_GUARD_URL` and `HUMAGEN_DATA_GUARD_TLS`. The protected embedding slot accepts a guard wrapper for the built-in hashing, OpenAI-compatible or Vertex embedder.
Custom embedding transports require a deployment that permits unguarded access. A separate model identifier forces guarded indexes to be rebuilt.

### Shared Slack conversations

With primary sign-in, add a project named `slack-app-<team ID in lowercase>` to the tenant policy.
Allow the chat endpoints used by the entry agent and use `"inspect": "model"`.
The embedded app creates the project on the first authorized question. A missing policy blocks the model call.
Personal DMs use the person's own project.

### GitHub conversations

Under primary sign-in, a GitHub user acts for no person. A GitHub run is the GitHub client's work, so the guard is asked under the client's home project.
The environment's client files its conversations in the `github` project by default. Set `HUMAGEN_GITHUB_HOME` to use another project ([GitHub reference](../reference/github.md)).
Add a `github` entry under the tenant's `projects` in `policy.json`, and put each model destination in its `public` list. Without that entry, the guard refuses every GitHub model request.

```json
"github": {
  "public": ["https://api.anthropic.com/v1/messages", "https://api.openai.com/v1/responses"],
  "categories": {}
}
```

A GitHub review sends large requests full of public logins, hashes and links, which the model mislabels and can take longer to inspect than the workload waits. To inspect only secrets there, add `"inspect": "secrets"` to the `github` entry.

A GitHub run keeps that scope only while all of these are true for the client:

1. The client is enabled.
2. Its home is still the run's project.
3. The reason it took the run still holds: the asker is still allowed by its `askers`, the automation still exists and is not paused, or automatic review is still on for the repository.

A client homed at the workspace root sends no GitHub model request.
The project a client is homed in cannot be deleted. Change the client's home first.

Every conversation a GitHub run keeps is keyed by its project, so what an agent was told under one project never reaches a request under another:

- An issue or pull request keeps one session in each project. The next mention continues it.
- Another agent answering in that session keeps its own conversation, also per project.
- A run that cannot be filed in its session (for example, because the home channel is archived) keeps its project's conversation of the issue or pull request.
- A person's turn in the console to an agent other than the session's owner is a conversation of its own. A GitHub run does not continue it.
- A message through the API that names the issue or pull request goes to its session in the GitHub client's current home, for someone who reads it.

A session opened before this keying, including one in the workspace root from before the client had a home, stays where it is with what it holds. No GitHub run continues it. The API posts to it only while no keyed session has been opened for that issue or pull request.
After an upgrade, the next mention on each issue or pull request starts its project's conversation with no earlier history. Later mentions in the same project continue it.

Session titles use the session's project, while the person who started the session is active.

## Verify with the actual detector

```sh
python3.12 -m venv /tmp/humagen-guard
/tmp/humagen-guard/bin/pip install --only-binary=:all: --require-hashes -r deploy/data-guard/requirements.txt
HUMAGEN_TEST_GUARD_PYTHON=/tmp/humagen-guard/bin/python \
HUMAGEN_TEST_GUARD_MODEL=/path/to/model \
go test -race -count=1 ./internal/dataguard ./internal/platform -run 'Test(OnlyExplicitGuard|OfflinePrivacyFilter|ChatGuardOnSDKRequests|GuardedFactories)'
```

The test exercises the provider call, the pinned model, mutual TLS, audit output, and a guard outage. The synthetic recall set covers selected examples. Production claims about missed PII require a representative labeled evaluation. Creator-only cryptography still needs integration. The application and detector currently see raw inputs in memory.

Protected deployments block voice recordings, spoken answers, live voice, and browser dictation across all projects. Administrators can remove a saved voice credential while the policy blocks its use. Voice requires local recognition and guarded text before it can be enabled here.

## Creator device vault

The device vault is available to trusted clients through `@humagen/client/device-vault`. The deployed console and guard still process plaintext.
Deliver the client independently of the deployment operator. An operator who controls its JavaScript can read plaintext during use.

1. Obtain the tenant and person ID from the verified primary sign-in.
2. Enroll a device-bound passkey on the trusted client's origin. Its authenticator must support user verification and the WebAuthn PRF extension.
3. Call `createDeviceEnvelope` with the verified owner and enrolled credential ID. Keep the returned envelope in device-local storage.
4. Call `sealVaultValue` with the envelope, category, full HMAC token and value. Send only the sealed row to storage.
5. Use `openVaultValue` for a local reveal. Each reveal requires a fresh passkey assertion.

Use `storeSealedValue` to upload a sealed row. Retry with the same seal after a connection failure.
Use `readDeviceValue` to fetch that row and open it with the creator's passkey.
Both endpoints require the person's primary sign-in and the corresponding run permission.
The API derives the storage owner from that sign-in. A different ciphertext for an existing row returns HTTP 409.

AES-256-GCM authenticates the origin, tenant, person, category and token for each value. Use fewer than 2³² seals per person key.
The passkey PRF and HKDF-SHA-256 protect the random person key. [WebAuthn PRF extension](https://www.w3.org/TR/webauthn-3/#prf-extension)

For two-passkey recovery, enroll two recovery passkeys on separate authenticators.
Call `createPasskeyPairRecovery` with the local envelope and both credential IDs. Keep the returned record outside the deployment.
Call `restorePasskeyPairRecovery` with that record and a replacement passkey. Both recovery passkeys require user verification.
The client checks that their credential IDs differ. The creator chooses separate physical authenticators.

For optional paper recovery, call `createPaperRecovery` after the creator requests a copy. Anyone holding the printed key can recover this vault.
Keep the printout and its print job outside deployment storage, logs and backups.
Use `restorePaperRecovery` with the original owner, trusted origin and a replacement device-bound passkey.
Verify an existing row before replacing the local envelope.
Erasure requires destroying all usable device envelopes, two-passkey recovery records and printed recovery copies.

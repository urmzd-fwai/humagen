# API contract

This page is for people who change the API. To call it, read
[Use the API](../api/index.md) and the [API reference](../api/reference/).

The backend is Go. The surfaces that call it (the web console and the Slack app)
may be TypeScript. They share one contract:
[`api/openapi.yaml`](https://github.com/urmzd/humagen/blob/main/api/openapi.yaml), an OpenAPI 3.2 description of every
route `internal/httpapi` serves. The TypeScript client in
[`packages/client`](https://github.com/urmzd/humagen/tree/main/packages/client) is generated from it, and the
[API reference](../api/reference/) is rendered from it.

## How the contract stays true

The spec is written by hand, from the code. The tests in
[`internal/httpapi/openapi_test.go`](https://github.com/urmzd/humagen/blob/main/internal/httpapi/openapi_test.go) run
with `go test ./...` and fail when the two disagree:

| Test | Fails when |
|------|------------|
| `TestSpecListsExactlyTheRegisteredRoutes` | A route is registered and not in the spec, or the reverse. A route under `/api` is neither under `/api/v1` nor a stable route. An operation has no `operationId` or tag, or its `x-permission` (and `x-permission-or`) is not what `Server.Handler` checks for the route. A legacy route is in the spec, or its successor is not. Routes are read with `go/types`, so any call of `(*http.ServeMux).Handle` or `HandleFunc`, or of the server's `routes` (`HandleFunc`, `Legacy`), counts, whatever its receiver is called, and one the reader cannot resolve to a constant pattern and permission fails the test. |
| `TestEveryLegacyRouteSaysItIsDeprecated`, `TestALegacyRouteAnswersAsItsSuccessor` | A legacy route (`internal/httpapi/legacy_routes.go`) answers without `Deprecation`, `Sunset` and its successor `Link`, or answers a sample of each family with another status or body than its v1 successor. |
| `TestSpecPermissionsAreTheOnesTheServerEnforces` | The running server enforces a different permission than `x-permission` says. |
| `TestSpecSchemasHaveTheFieldsTheGoTypesMarshal` | For the named Go types it lists (about 75), the type marshals a field the schema lacks, or the schema has one the type lacks, or `required` disagrees with `omitempty`. The event union is not the catalog: `EventType` is not exactly `event.Types()`, or `RunEvent`'s `type` mapping lacks a type, has one more, or maps a type to a variant whose `data` is not the body that type decodes to. `TestEventUnionParityCatchesAMissingVariant` proves a missing mapping entry fails. |
| `TestResponsesMatchTheSpec`, `TestEventStreamMatchesTheSpec` | A real response, including 4xx and the event stream, does not validate against its schema, or answers with a status the spec does not list. Every JSON operation must be exercised. |
| `TestResponsesMatchTheSpec` | A documented status code is never produced by a test, unless it is in `unexercised` with the reason. `401`, `403`, `413` and `500` are covered once for every route. |

Validation in these tests is stricter than the published spec: every object
schema refuses properties it does not name. So a key added to a response built
from a map or an inline struct (`getMe`, `getStorage`, a refusal, a manifest)
fails as soon as a test sees it. What is not guaranteed: a property that is
optional in the spec and that no test makes the server send can drift without
notice, and so can a field of a response shape no test reaches.

An operation that is offered as a tool over the humagen MCP (`POST /api/mcp`)
says what a call does with three markers beside `x-permission`:
`x-readonly: true` for a call that changes nothing, `x-destructive: true` for
one that removes something, and `x-idempotent: true` for a change that is safe
to repeat. An MCP client is given them as the tool's hints. They are read from
the contract and never from the HTTP verb: `getMessageContext` is a `POST`
because it takes a body, and it is a read. An unmarked operation is listed as
a change that is neither destructive nor safe to repeat, and
`TestAnOperationsHintsComeFromTheContract` fails for a `GET` that is offered as
a tool and not marked `x-readonly`. `TestTheMCPListsExactlyItsTools` pins the
tools the MCP lists.

So a change to a route, a handler's answer or a type's JSON fields is a change
to `api/openapi.yaml` in the same commit, followed by `make client`. A new
event type registered in orchestration's catalog needs its variant in `RunEvent` and
`EventType` too.

Validation uses [`santhosh-tekuri/jsonschema`](https://github.com/santhosh-tekuri/jsonschema),
a JSON Schema 2020-12 validator with no dependencies of its own, which is the
schema dialect of OpenAPI 3.1 and 3.2. The spec is read with `go.yaml.in/yaml/v4`,
which was already in the module graph.

## The rendered reference

The documentation build copies `api/openapi.yaml` to `/api/openapi.yaml` (the
link at `docs/api/openapi.yaml`), and `docs/api/reference/index.html` renders
it with [Scalar](https://github.com/scalar/scalar), pinned by version and
integrity hash. Each tag's `x-displayName` names it in the reference's
sidebar, and `x-tagGroups` groups the tags. A new tag needs both.

## Commands

| Task | Command |
|------|---------|
| Regenerate the client after changing the spec | `make client` |
| Build, typecheck and test the client | `make client-check` |
| Lint the spec with Redocly | `make spec-lint` |
| Check the spec against the server | `go test ./internal/httpapi` |
| Write the problem types page after adding a code to `problemKinds` | `go test ./internal/httpapi -run TestProblemCodesAreDocumented -update-problems` |

`make client` needs oag at the version pinned in the `Makefile`.
`make oag-install` downloads that release for this machine into
`~/.local/bin` (or `OAG_DIR`) and refuses it unless its sha256 matches the one
pinned beside the version, because oag publishes no checksums of its own.

CI installs oag the same way, regenerates the client and fails if the result
differs from what is committed.

## Lint rules

`api/redocly.yaml` adds rules to Redocly's `recommended` set:

| Rule | Checks |
|------|--------|
| `operation-operationId` | Every operation has an operationId (an error, not a warning) |
| `rule/operation-tag` | Every operation has a tag |
| `rule/path-kebab-case` | Path segments are lowercase kebab-case, except path parameters |
| `rule/no-verb-under-api` | The segment under `/api/` is a noun, not a verb |
| `rule/path-depth` | A warning for a path deeper than 7 segments |
| `rule/problem-json-body` | Every 4xx, 5xx, `4XX`, `5XX` and `default` response has a body |
| `rule/problem-json-media` | That body is `application/problem+json`, never `application/json` |
| `rule/problem-json-schema` | A problem body is `Problem`, or `Refusal`, which builds on it |

A place where the API breaks a rule on purpose goes in
`api/.redocly.lint-ignore.yaml`, with a comment that says why.

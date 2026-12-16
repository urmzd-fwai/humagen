.PHONY: all init build release-build kind test integration load lint fmt check start dev dev-live dev-signin web tilt screens showcase showcase-frames up down chart-check image client client-check spec-lint oag-install slack-manifest slack-diff slack-push distribution

BIN := humagenctl

# The generator that writes packages/client from api/openapi.yaml, and the one
# version of it whose output is committed. CI regenerates with the same version
# and fails on any difference.
OAG ?= oag
OAG_VERSION := 0.20.6
# sha256 of each v$(OAG_VERSION) release asset, computed from the downloads.
# oag publishes no checksums (urmzd/oag#37), so they are pinned here and the
# download is refused on any mismatch.
OAG_SHA256_x86_64-unknown-linux-musl := 61ab4f13f49a32191ea3783ab05708cfd571192b7ea4c6f61420f4c53b10ae3e
OAG_SHA256_aarch64-unknown-linux-musl := 4e4610685960dd7d2885b11d24be5a6e70e39f61e9096fa72f93d522ce13fafe
OAG_SHA256_aarch64-apple-darwin := 347a29cde8f0a6e5be042ac8af2d17980c55a663e996deef3424a0337c7803a5
OAG_SHA256_x86_64-apple-darwin := f4a94758b6b3c4b955973349efde46ff1f5e41b19da2e133391f76d86ee1d701
OAG_DIR ?= $(HOME)/.local/bin
REDOCLY := npx --yes @redocly/cli@2.63.0

all: check

init:
	git config core.hooksPath .githooks
	go mod download && go mod tidy

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/$(BIN) ./cmd/$(BIN)

# A binary that carries the web console (internal/console) and the Slack app
# bundled into one file (internal/slackapp), as releases ship it: no checkout,
# no -web directory and no node_modules needed. VERSION and COMMIT name the
# build; GOOS and GOARCH cross-compile.
VERSION ?= dev
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
release-build:
	pnpm --filter @humagen/console --filter humagen-slack build
	rm -rf internal/console/dist && cp -R apps/console/dist internal/console/dist
	rm -rf internal/slackapp/dist && mkdir -p internal/slackapp/dist && cp apps/slack/dist/main.mjs internal/slackapp/dist/
	CGO_ENABLED=0 go build -trimpath -tags "embedconsole embedslack" \
	  -ldflags="-s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(shell date -u +%Y-%m-%dT%H:%M:%SZ)" \
	  -o bin/$(BIN) ./cmd/$(BIN)

test:
	go test ./... -race

# The orchestration upgrade test against Postgres (pgvector) from the compose
# integration profile. Without this variable it skips. flow's own backend
# suites run in github.com/urmzd/humagen-sdk.
integration:
	$(COMPOSE) --profile integration up -d --wait orchestration-postgres
	HUMAGEN_RUNS_POSTGRES_TEST_URL=postgres://orchestration:orchestration@localhost:$${HUMAGEN_RUNS_POSTGRES_PORT:-5433}/orchestration?sslmode=disable \
	go test -race -count=1 ./internal/legacy/...

# The load test (docs/guides/develop.md#load-test): REPLICAS servers on one
# Postgres in Docker with a fake model, PEOPLE people each driving one open
# console, for DURATION. Writes bin/load-report.md and fails when a threshold
# is passed. STATE=memory REPLICAS=1 runs without Docker.
PEOPLE ?= 20
REPLICAS ?= 2
DURATION ?= 2m
load:
	PEOPLE=$(PEOPLE) REPLICAS=$(REPLICAS) DURATION=$(DURATION) scripts/load.sh

lint:
	golangci-lint run

fmt:
	gofmt -w .

check: fmt lint test

# The whole platform with zero configuration: console, seeded agents, and
# the first-run questions on a terminal.
start: build
	pnpm install && pnpm --filter @humagen/console build
	./bin/$(BIN) start

# Local preview: no sign-in, loopback only, an example project. Agents need a
# model provider: add one in Settings, or use `make dev-live`.
dev: build
	./bin/$(BIN) serve -auth=dev -seed -sandbox-runtime=runc -sandbox-insecure-development-runtime

# Local preview on real models: Anthropic, then OpenAI, then Gemini, each
# with its key from the shell (examples/dev/humagen.yaml). Use with `make web`.
dev-live: build
	./bin/$(BIN) serve -auth=dev -sandbox-runtime=runc -sandbox-insecure-development-runtime -f examples/dev/humagen.yaml

# Local preview with sign-in: a development identity provider on loopback
# (127.0.0.1:8081) and personas to pick from, no passwords. Use with `make web`
# and open http://127.0.0.1:5173/auth/login.
dev-signin: build
	./bin/$(BIN) serve -auth=mock -seed -sandbox-runtime=runc -sandbox-insecure-development-runtime -public-url http://127.0.0.1:5173

# The web console, proxying /api and /auth to the server from `make dev`.
web:
	pnpm install
	pnpm --filter @humagen/console dev

# The API, the console with hot reload and Postgres in Docker under Tilt, each
# restarted only when its own sources change (docs/guides/develop.md). Stop
# with `tilt down -f dev.Tiltfile`; the database is kept.
tilt:
	tilt up -f dev.Tiltfile

# Every console screen at phone (390x844) and desktop (1280x800) width, from a
# humagen seeded with example data, with the layout checks that fail the run
# (scripts/screens). Uses an installed Chromium or Chrome and downloads none.
# Screenshots and index.html, which shows them side by side, go to .screens/.
screens: build
	pnpm install --frozen-lockfile
	pnpm --filter @humagen/console build
	pnpm --filter @humagen/screens screens

# Record the original release-handoff film. Start a fresh `make dev-live`
# with the console built first. Needs Chrome and ffmpeg.
showcase:
	pnpm --filter @humagen/screens showcase

# Capture the four real sessions named in SHOWCASE_SESSIONS, then run anyshot.
showcase-frames:
	pnpm --filter @humagen/screens showcase-frames

# The container image, from the Dockerfile at the root.
IMAGE ?= humagen:local
image:
	docker build -t $(IMAGE) .

# humagen on a local Kubernetes cluster through its Helm chart, from this
# checkout: builds the image, loads it into a kind cluster (created when
# missing), installs the chart with deploy/kind/values.yaml (development
# sign-in on the pod's loopback, memory stores) and forwards
# http://127.0.0.1:8080. Needs Docker, kind, helm and kubectl. Your own
# overrides go in deploy/kind/values.local.yaml, which git ignores.
KIND_CLUSTER ?= humagen
kind: image
	kind get clusters | grep -qx '$(KIND_CLUSTER)' || kind create cluster --name '$(KIND_CLUSTER)'
	@set -eu; \
	  image_id=$$(docker image inspect --format '{{.Id}}' '$(IMAGE)'); \
	  tag=local-$${image_id#sha256:}; \
	  docker tag '$(IMAGE)' "humagen:$$tag"; \
	  kind load docker-image "humagen:$$tag" --name '$(KIND_CLUSTER)'; \
	  helm upgrade --install humagen deploy/helm/humagen --kube-context 'kind-$(KIND_CLUSTER)' \
	    -f deploy/kind/values.yaml $(if $(wildcard deploy/kind/values.local.yaml),-f deploy/kind/values.local.yaml) \
	    --set-string image.repository=humagen --set-string image.tag="$$tag" \
	    --wait --timeout 5m
	kubectl --context 'kind-$(KIND_CLUSTER)' port-forward deploy/humagen 8080:8080

# humagen, Postgres and the profiles in deploy/compose/.env (COMPOSE_PROFILES), built
# from this checkout. Copy deploy/compose/.env.example to .env first.
COMPOSE := docker compose --project-directory deploy/compose -f deploy/compose/compose.yaml
up:
	$(COMPOSE) up -d --build

# Stops the stack and keeps its volumes. `make down V=1` removes them too.
down:
	$(COMPOSE) down $(if $(V),-v)

# Lint and render the Helm chart, and run `humagenctl config check` on the spec each
# render produces, and on the compose stack's. Needs helm; kubeconform is used
# when it is on PATH.
chart-check:
	deploy/helm/check.sh
	go run ./cmd/humagenctl config check -f deploy/compose/config
	go run ./cmd/humagenctl config check -f deploy/compose/dev

# Regenerate the TypeScript client from the API contract. The output under
# packages/client/src/generated is committed.
client:
	@$(OAG) version | grep -qx 'oag v$(OAG_VERSION)' || { \
		echo "make client needs oag v$(OAG_VERSION), found: $$($(OAG) version 2>&1 | head -1)"; \
		echo "install it with: make oag-install, then put $(OAG_DIR) on PATH"; \
		exit 1; }
	cd packages/client && $(OAG) generate

# Build, typecheck and test the client package.
client-check:
	pnpm install --frozen-lockfile
	pnpm welcome-copy:check
	pnpm api-paths:check
	pnpm --filter @humagen/client typecheck
	pnpm --filter @humagen/client test

# Lint the API contract.
spec-lint:
	$(REDOCLY) lint api/openapi.yaml --config api/redocly.yaml

# Download the pinned oag release for this machine into $(OAG_DIR), checking
# its sha256 before it is made executable.
oag-install:
	@case "$$(uname -s)-$$(uname -m)" in \
		Linux-x86_64) target=x86_64-unknown-linux-musl ;; \
		Linux-aarch64) target=aarch64-unknown-linux-musl ;; \
		Darwin-arm64) target=aarch64-apple-darwin ;; \
		Darwin-x86_64) target=x86_64-apple-darwin ;; \
		*) echo "no pinned oag build for $$(uname -s)-$$(uname -m)"; exit 1 ;; \
	esac; \
	case "$$target" in \
		x86_64-unknown-linux-musl) want=$(OAG_SHA256_x86_64-unknown-linux-musl) ;; \
		aarch64-unknown-linux-musl) want=$(OAG_SHA256_aarch64-unknown-linux-musl) ;; \
		aarch64-apple-darwin) want=$(OAG_SHA256_aarch64-apple-darwin) ;; \
		x86_64-apple-darwin) want=$(OAG_SHA256_x86_64-apple-darwin) ;; \
	esac; \
	tmp=$$(mktemp); \
	curl -fsSL -o "$$tmp" "https://github.com/urmzd/oag/releases/download/v$(OAG_VERSION)/oag-$$target" || { rm -f "$$tmp"; exit 1; }; \
	got=$$( (command -v sha256sum >/dev/null && sha256sum "$$tmp" || shasum -a 256 "$$tmp") | cut -d' ' -f1); \
	if [ "$$got" != "$$want" ]; then echo "oag-$$target: sha256 $$got, want $$want"; rm -f "$$tmp"; exit 1; fi; \
	mkdir -p "$(OAG_DIR)" && mv "$$tmp" "$(OAG_DIR)/oag" && chmod +x "$(OAG_DIR)/oag"; \
	echo "installed oag v$(OAG_VERSION) ($$target, sha256 verified) to $(OAG_DIR)/oag"

# The Slack app's manifest is generated by `humagenctl slack manifest` (internal/app/slack.go).
# deploy/slack is the Slack CLI project that pushes it; see deploy/slack/README.md.
slack-manifest:
	go run ./cmd/humagenctl slack manifest > apps/slack/manifest.json

slack-diff:
	@test -n "$$SLACK_APP_ID" || { echo "set SLACK_APP_ID"; exit 1; }
	@set -eu; dir=$$(mktemp -d); trap 'rm -f "$$dir/local" "$$dir/remote" "$$dir/local.json" "$$dir/remote.json"; rmdir "$$dir"' EXIT; \
	go run ./cmd/humagenctl slack manifest -require-redirect-url -redirect-url "$$SLACK_REDIRECT_URL" > "$$dir/local"; \
	(cd deploy/slack && slack manifest info --app "$$SLACK_APP_ID" --source remote) > "$$dir/remote"; \
	for side in local remote; do \
		python3 -c 'import json,sys; t=sys.stdin.read(); m=json.loads(t[t.index("{"):t.rindex("}")+1]); m["oauth_config"]["scopes"]["bot"].sort(); m["settings"]["event_subscriptions"]["bot_events"].sort(); json.dump(m, sys.stdout, indent=2, sort_keys=True)' < "$$dir/$$side" > "$$dir/$$side.json"; \
	done; \
	diff -u "$$dir/remote.json" "$$dir/local.json" && echo "the live app matches the generated manifest"

slack-push:
	@test -n "$$SLACK_APP_ID" && test -n "$$SLACK_TEAM_ID" || { echo "set SLACK_APP_ID and SLACK_TEAM_ID"; exit 1; }
	@go run ./cmd/humagenctl slack manifest -require-redirect-url -redirect-url "$$SLACK_REDIRECT_URL" > /dev/null
	cd deploy/slack && slack manifest validate --app "$$SLACK_APP_ID" && slack install --app "$$SLACK_APP_ID" --team "$$SLACK_TEAM_ID"

# The template distribution (examples/distribution), checked and built the way
# a program in another module builds: it can name no package under internal/.
# Its go.mod stays as committed. The go command reads a copy in bin/, beside a
# copy of the sums this repository already has. Its spec selects kinds only it
# has, so its own binary checks that spec.
distribution:
	@mkdir -p bin && cp examples/distribution/go.mod bin/distribution.mod && cp go.sum bin/distribution.sum
	cd examples/distribution && go vet -mod=mod -modfile=../../bin/distribution.mod ./...
	cd examples/distribution && go test -race -mod=mod -modfile=../../bin/distribution.mod ./...
	cd examples/distribution && go build -mod=mod -modfile=../../bin/distribution.mod -o ../../bin/distribution .
	./bin/distribution config check -f examples/distribution/humagen.yaml

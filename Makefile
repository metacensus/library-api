# The MetaCensus API contract. Run from the repository root; see README.md
# for the three-module layout and the GOWORK/GOTOOLCHAIN pinning.

.PHONY: all gen fresh generated-paths lint format format-check breaking test test-integration check clean seal-testdata registration-testdata deps tools \
        shared release-guard release list delete-tag

# Lists targets (from the `## name — what it does` comments below) instead of
# running the whole suite; see `help`.
.DEFAULT_GOAL := help

GO_DIR   := go
TS_DIR   := ts
PROTO    := proto
ROUTEGEN := routegen
BIN      := $(CURDIR)/bin

BUF := $(BIN)/buf
GOLANGCI := $(BIN)/golangci-lint

# Every path `gen` writes, named once so `gen`, `clean`, `fresh` and the
# pre-commit hook agree. Paths, not directories: go/server and ts/src hold both
# generated and hand-written code, so only the generated paths are named.
GENERATED := $(GO_DIR)/metacensus $(GO_DIR)/server/routes $(GO_DIR)/server/routes_gen.go \
             $(TS_DIR)/src/metacensus $(TS_DIR)/src/client.ts $(TS_DIR)/src/route-manifest.ts routes.md

# Read out of go.mod so this can't drift from what CI's setup-go uses.
# GOTOOLCHAIN= with an empty value is silently accepted, so guard and fail
# loudly rather than build unpinned.
GOTOOLCHAIN_PIN ?= $(shell awk '/^toolchain /{t=$$2} /^go /{if (g == "") g = "go" $$2} END{print (t != "" ? t : g)}' go.mod)
ifeq ($(GOTOOLCHAIN_PIN),)
$(error could not read the Go toolchain from go.mod; refusing to build the generators unpinned)
endif
TOOLENV := GOWORK=off GOTOOLCHAIN=$(GOTOOLCHAIN_PIN)

# What `breaking` compares against: the newest commit since the latest release
# tag whose message carries a `Breaking-Change:` trailer, else that tag.
LATEST_TAG = $(shell git tag -l 'v*' --sort=v:refname | tail -1)
BREAKING_AGAINST ?= $(or $(and $(LATEST_TAG),$(shell git log -1 --format=%H --grep='^Breaking-Change: ' $(LATEST_TAG)..HEAD)),$(LATEST_TAG))

# help, hooks and latest come from metacensus/skills' make/release.mk at this
# commit; make fetches it into the gitignored .shared/ when it is missing.
# release stays its own recipe: it dispatches release.yml instead of tagging.
SHARED_REF  := 7e91843ab5a55d55c1b59f9fd2898996aa083c40
SHARED      := .shared/$(SHARED_REF)
HOOKS_DIR   := .githooks
RELEASE_OWN := 1
# No default: a release names its TYPE or VERSION.
TYPE        ?=
-include $(SHARED)/release.mk

## shared — fetch the shared make fragment at SHARED_REF
shared: $(SHARED)/release.mk

$(SHARED)/release.mk:
	mkdir -p $(@D) && curl -fsSL https://raw.githubusercontent.com/metacensus/skills/$(SHARED_REF)/make/release.mk -o $@.tmp && mv $@.tmp $@

## all — an alias for check
all: check

## tools — build the pinned code generators out of routegen/, and golangci-lint out of tools/
tools: $(BIN)/buf $(BIN)/protoc-gen-go $(GOLANGCI)

$(BIN)/buf: $(ROUTEGEN)/go.mod $(ROUTEGEN)/go.sum
	@echo "building buf from source (~1 min the first time)..."
	cd $(ROUTEGEN) && $(TOOLENV) go build -o $(BIN)/buf github.com/bufbuild/buf/cmd/buf

$(BIN)/protoc-gen-go: $(ROUTEGEN)/go.mod $(ROUTEGEN)/go.sum
	cd $(ROUTEGEN) && $(TOOLENV) go build -o $(BIN)/protoc-gen-go google.golang.org/protobuf/cmd/protoc-gen-go

$(GOLANGCI): tools/go.mod tools/go.sum
	cd tools && $(TOOLENV) go build -o $(GOLANGCI) github.com/golangci/golangci-lint/v2/cmd/golangci-lint

## deps — reinstall the TypeScript toolchain from the lockfile
deps:
	cd $(TS_DIR) && pnpm install --frozen-lockfile

# A prerequisite so a fresh clone's `make gen` doesn't fail on a missing plugin.
TS_PLUGIN := $(TS_DIR)/node_modules/.bin/protoc-gen-ts_proto

$(TS_PLUGIN): $(TS_DIR)/pnpm-lock.yaml
	cd $(TS_DIR) && pnpm install --frozen-lockfile

## gen — clear the generated paths, then regenerate Go and TypeScript from the .proto sources
gen: $(BIN)/buf $(BIN)/protoc-gen-go $(TS_PLUGIN)
	rm -rf $(GENERATED)
	$(BUF) generate --template $(PROTO)/buf.gen.yaml
	cd $(ROUTEGEN) && $(TOOLENV) go run .

## lint — buf's STANDARD rules, and .golangci.yml over both Go modules
lint: $(BIN)/buf $(GOLANGCI)
	$(BUF) lint $(PROTO)
	$(TOOLENV) $(GOLANGCI) run ./...
	cd $(ROUTEGEN) && $(TOOLENV) $(GOLANGCI) run ./...

## format — rewrite the .proto sources canonically
format: $(BIN)/buf
	$(BUF) format -w $(PROTO)

## format-check — fail if the sources are not canonically formatted
format-check: $(BIN)/buf
	$(BUF) format --diff --exit-code $(PROTO)

## breaking — compare the schema against the latest release, or the commit recording a break since
breaking: $(BIN)/buf
	@if [ -z '$(BREAKING_AGAINST)' ]; then \
		echo "no release tag found; fetch tags (git fetch --tags) or set BREAKING_AGAINST"; \
		exit 1; \
	fi; \
	echo "comparing against $(BREAKING_AGAINST)"; \
	$(BUF) breaking $(PROTO) --against '.git#ref=$(BREAKING_AGAINST),subdir=$(PROTO)' || { \
		echo "A deliberate break is recorded with a Breaking-Change: commit trailer; see AGENTS.md, Compatibility and versioning."; \
		exit 1; }

## test — the contract's own invariants, then the generator's
#
# routegen is its own module, so ./... above misses it; run separately.
test:
	go test ./...
	cd $(ROUTEGEN) && $(TOOLENV) go test ./...

## test-integration — go/valkey against a Valkey container and its Sentinel (needs Docker)
test-integration:
	go test -tags=integration -race -count=1 ./go/valkey/...

## seal-testdata — rebuild the sealed run in go/contract/testdata/run from its records, after a field joins one
seal-testdata:
	go test ./go/contract -run 'TestRunSeal_Update$$' -update

## registration-testdata — rebuild the protocol registrations in go/contract/testdata/protocol from its draft, after a field joins a protocol
registration-testdata:
	go test ./go/contract -run 'TestProtocolRegistration_Update$$' -update

## fresh — fail if `gen` changes a tracked file or the tree holds an untracked one; stage changes first
#
# The whole tree is read, not the generated paths alone, so a stray file or a
# drift outside them fails here too. The untracked check runs before `gen`,
# which deletes a file under a generated path.
fresh:
	@untracked="$$(git ls-files --others --exclude-standard)"; \
	if [ -n "$$untracked" ]; then \
		echo "Untracked files:"; echo "$$untracked"; \
		echo "Stage them or remove them."; exit 1; \
	fi
	@$(MAKE) --no-print-directory gen
	@if ! git diff --exit-code; then \
		echo; echo "The tree does not match the .proto sources."; \
		echo "Run 'make gen' and commit the result."; exit 1; \
	fi
	@untracked="$$(git ls-files --others --exclude-standard)"; \
	if [ -n "$$untracked" ]; then \
		echo "Generation produced files that are not committed:"; echo "$$untracked"; exit 1; \
	fi

## check — lint, formatting, fresh generated output, the Go and TypeScript tests and builds, go/valkey against a Valkey container; stage changes first; `breaking` runs beside it in CI
check: lint format-check fresh test test-integration $(TS_PLUGIN)
	go build ./... && go vet -tags=integration ./...
	cd $(TS_DIR) && pnpm -s check
	cd $(TS_DIR) && pnpm -s test

## clean — remove generated output and built tools; `make gen` puts them back
clean:
	rm -rf $(GENERATED) $(BIN)

## generated-paths — print what `gen` writes; the pre-commit hook reads this
generated-paths:
	@echo $(GENERATED)

# ---------------------------------------------------------------------------
# Release
#
# `set -e` matters: without it a failing version.sh still tags and pushes a
# bare `v`.
# ---------------------------------------------------------------------------

DRY_RUN ?=

## release-guard — fetch origin's tags, then refuse a release while the tree is dirty or HEAD is off origin/main
release-guard:
	@set -e; \
	git fetch -q --tags origin main; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "Error: working tree is dirty; commit or clean it before releasing"; \
		exit 1; \
	fi; \
	if ! git merge-base --is-ancestor HEAD origin/main; then \
		echo "Error: HEAD is not an ancestor of origin/main."; \
		echo "release.yml refuses a commit outside main: its tag would publish"; \
		echo "a version that sits on no branch, which the proxy keeps serving."; \
		exit 1; \
	fi

## release — dispatch release.yml for HEAD and watch it; prompts, and refuses a dirty tree
release: release-guard
	@set -e; \
	VERSION=$$(./scripts/version.sh "$(VERSION)" "$(TYPE)"); \
	TAG="v$$VERSION"; \
	SHA=$$(git rev-parse HEAD); \
	if [ "$(DRY_RUN)" = "1" ]; then \
		DRY=true; echo "Dry run: checking $$TAG at $$SHA; no tag is created."; \
	else \
		DRY=false; \
		echo "About to release $$TAG at $$SHA."; \
		echo "That publishes @metacensus/library-api@$$VERSION to public npm and"; \
		echo "github.com/metacensus/library-api@$$TAG to proxy.golang.org."; \
		echo "Neither can be withdrawn: npm unpublish is limited to 72 hours and"; \
		echo "the Go module proxy is an immutable cache. Deleting the tag is not"; \
		echo "enough — that version stays served."; \
		if [ "$(YES)" != "1" ]; then \
			if [ -t 0 ]; then \
				printf "Proceed? [y/N] "; read -r reply; \
				case "$$reply" in y|Y|yes|YES) ;; *) echo "Aborted."; exit 1;; esac; \
			else \
				echo "Refusing to release non-interactively; pass YES=1 if you mean it."; \
				exit 1; \
			fi; \
		fi; \
	fi; \
	SINCE=$$(date -u +%Y-%m-%dT%H:%M:%SZ); \
	gh workflow run release.yml -f version="$$VERSION" -f sha="$$SHA" -f dry_run="$$DRY"; \
	RUN=; \
	for i in 1 2 3 4 5 6 7 8 9 10; do \
		RUN=$$(gh run list --workflow release.yml --event workflow_dispatch --user "$$(gh api user --jq .login)" \
			--limit 5 --json databaseId,createdAt --jq "[.[] | select(.createdAt >= \"$$SINCE\")] | first | .databaseId // empty"); \
		[ -n "$$RUN" ] && break; sleep 3; \
	done; \
	if [ -z "$$RUN" ]; then echo "Error: dispatched, but found no run to watch; see gh run list --workflow release.yml"; exit 1; fi; \
	gh run watch "$$RUN" --exit-status

## list — print every version tag
list:
	@git tag -l "v*" | grep -E "^v[0-9]" | sort -V

## delete-tag — delete TAG=vX.Y.Z locally and on the remote
delete-tag:
	@if [ -z "$(TAG)" ]; then \
		echo "Usage: make delete-tag TAG=v1.2.3"; \
		exit 1; \
	fi; \
	git tag -d "$(TAG)" 2>/dev/null || true; \
	git push origin ":refs/tags/$(TAG)"

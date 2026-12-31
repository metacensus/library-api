# Working on the contract

Cross-cutting decisions with no single declaration to sit beside. Per-declaration detail is a comment beside the code; the [README](README.md) orients a consumer.

## Compatibility and versioning

**A release keeps the previous release's schema** unless a commit records the break, below.

**Wire version and release tag are independent.** The `v1` in `metacensus.v1` and in its prefix versions the schema; the release tag versions the repository — one `v*` tag, one npm version, one Go module version.

**`make breaking`** asks whether the schema breaks **what was released**, against the latest tag (what a module consumer holds), not the PR's merge base. The rule set is buf's `FILE` — the strictest there is; breaks invisible to any schema (a narrowed cap, a newly-required field, a value that changes meaning) are held by review. CI runs it as the last step of Verify on every pull request, merge group and push to `main`, and a release tags only on main's green run of it at the commit, running it again only where main has none.

**A deliberate break is recorded in a commit.** Add an empty commit after the breaking ones, on the same branch: `git commit --allow-empty -m "Record the break of <what>" --trailer "Breaking-Change: <why>"`. Until the next release, the check compares against the newest such commit instead of the tag, so the break, the pull requests after it and the release carrying it pass, and every later change is still checked. The next tag moves the baseline past the record, so nothing is removed. The baseline is that commit's tree, so merge `main` into the branch first when `main` has gained a break or an unreleased removal since it was cut. Two deliberate breaks from parallel branches in one release window cost the second branch a merge of `main` and a new record on top.

## How a store.Store change reaches the services

**Both backends implement first** and merge: a method `store.Store` does not declare yet is harmless in service-api-chain and service-api-standard alike, and each one's implementation passing `storetest` is the only proof that backend can support it. Write each against the unmerged library-api with `go mod edit -replace github.com/metacensus/library-api=<your library-api checkout>`, locally.

**Then library-api adds it to `Store`** with its `storetest` cases. The **Backends** check builds each backend's `main` against the pull request and runs its `make api-check`, as `service-api-chain api-check` and `service-api-standard api-check` ([#94](https://github.com/metacensus/library-api/issues/94)); the merge queue reruns them against each backend's `main` as it stands at merge time ([#95](https://github.com/metacensus/library-api/issues/95)). `service-api-chain api-check` is required in the merge queue, so no library-api merge breaks chain's `main`; `service-api-standard api-check` runs beside it on every pull request and in the queue, and is advisory. Each backend's own pull requests run against library-api's `main` the same way. library-api and service-api-chain merge only through a merge queue ("Merge when ready"); only organization owners can bypass it.

**A method that needs new types takes two library-api pull requests.** Each backend builds against library-api's release and `main`, so it cannot write against a message neither holds: the first adds the protos and routes (served 501) and is released; both backends then implement against that release; the second adds the methods to `Store`, as above. Changing an existing method's signature stays expand/contract by hand ([#92](https://github.com/metacensus/library-api/issues/92)).

## The request standard

Every route in `metacensus.v1` is measured against this table. It stands with the README's "Routes", "JSON is the wire" and "The signing chain", and this file's "Errors" and "Compatibility and versioning". A rule marked review has no test yet; [#72](https://github.com/metacensus/library-api/issues/72) tracks each that could have one.

| Rule | Enforced by |
|---|---|
| `List*`/`Get*`/`Lookup*` and `HealthRoutes.Healthcheck` use `GET`; every other RPC uses `POST`, so a read must carry one of those names. `Lookup*` finds one record by a scalar query field that is not its id, where `Get*` takes the id. | `TestNonConformingRoutes` |
| Paths are resource nouns nested by ownership (`/topic/{topicId}/prop/{propId}/vote`), params `{lowerCamelCase}`, no verbs (`POST /topic`, not `POST /topic/create`); a resource scoped to the caller takes no id (`GET /self`). The session verbs on `AuthRoutes` (`/login`, `/signup`, `/refresh`, `/logout`) are the one exception. | `TestNonConformingRoutes` (verbs); review |
| Lists are `{ items: [...] }`; a list whose records are large answers a summary of each (`ResultSummary`), read whole by its `Get*`. A list of id-less, unsigned items may add a singular field about the whole answer (`HitList.searched`); routegen's client unwraps any other list to its items. A list that pages takes `page_size` (uint32, 0 the server's default page) and `page_token` (string) on its request and answers `next_page_token` (string, empty on the last page) beside `items`. No route pages yet. | `TestListResponsesWrapItems`, `TestPaginationShape` |
| Server-minted ids are `<kind>:<UUIDv7>` (`go/store`). | `TestJourney` |
| An id a client mints as a secret (`KeyRequest.id`, which an add-a-key link carries) is 32 random bytes, base64url without padding, and carries no `<kind>:` prefix; in a path, one not of that form answers 404 `not_found`, as an unknown one does. | `TestValidKeyRequestID`; review |
| A secret a client later proves it holds (`KeyRequestSessionCreateRequest.session_secret`) is 32 random bytes, posted first as its SHA-256 verifier, base64url without padding, which the service keeps and no read serves; a proof that does not hash to it answers 401 `unauthenticated`. | review |
| A path-bound id repeated in `content` equals the one in the path. | `TestPathAndSignedContentMustAgree` |
| A composite key, like `Vote`'s `(propId, userId)` or `Answer`'s `(questionId, paperId, criterionId, userId)`, addresses one live value per key, written with `Set*`: the parent's id travels in the path, the rest of the key in the body, and the actor is the caller. Any other writable record gets a minted id, as does an append-only act (`Judgment`), whose latest per key stands; one keyed by its parent and a server-assigned `seq` mints none. | review |
| A read's filter is a scalar query field whose zero value means no filter (`GET /topic?memberId=`, `GET /topic/{topicId}/vote?userId=`). | review |
| A read of one record across a parent names that scope (`ListTopicVotes`, `TopicVoteListRequest`) and answers the record's list (`VoteList`). | `TestRecordMessageNames` |
| Fields the server owns (`id`, `recorded`, `authorId`) never go in the object the client posts. | `TestContentHasNoServerOwnedFields` |
| An unsigned record edited part by part (`Protocol`) names each part by a server-minted `<kind>Id`; an edit echoes the ids of the parts it keeps and posts new parts with an empty id. | `go/service`'s protocol tests |
| Handlers resolve the caller through `go/auth.Sessions`, never inline. | review |
| Record messages are `{Resource}`, `{Resource}Signed`, `{Resource}{Action}Request` and `{Resource}List`; the session and health routes are the exceptions. | `TestRecordMessageNames` |
| Every record a route answers with declares its form, `option (form) = …;` (common.proto's `Form`), and only a record does; `formlessRecords` in go/contract/form_test.go lists the exceptions, each with its reason. The manifest carries each route's. | `TestEveryRecordNamesAForm`, `TestManifestCarriesEachRecordsForm` |
| An unsigned or sealed record carries no `Signature`; a signed or anchored one is `{Resource}Signed`; only an anchored one carries `removal`. | `TestRecordsKeepTheirForm` |
| A stored record with a `user_signature` names its signer: `authorId`, set by the server to the owner its `keyId` resolves to, unless its content names them (`Vote`, `Key`) or it is their own user record (`UserSigned`). | `TestSignedRecordsNameTheirSigner` |
| A route that serves bytes returns `google.api.HttpBody` over a bodiless `GET`, and its client method returns the URL. | `TestDescribeRejects` (routegen), `every manifest route is sent by its flat method` (ts) |
| An unsigned record with revisions (`AnalysisSpec`, `ApprovedRun`) carries a server-owned `revision`, 1 and then one more per write; an update posts the content whole with `expected_revision`, refused 409 `stale_revision` when it is not the latest; its `Get*` reads an earlier revision by a `revision` query field, 0 the latest. | review |
| A read that needs no session of a record a session guards (`GetUserPreview`) is a `GET` of its `/preview` beneath the record's path, answers a message of its own holding only what a caller with no session may see, and counts against the caller's address. | review |
| A preview (`PreviewPaperFilter`) is a `POST` to `/<noun>-preview` that stores nothing and answers the record a save would store. | review |
| Work that runs after its request (`Analysis`) is created `Running`; the worker the service bound to it posts its result once, through the record's update route, refused 403 `not_runner` for any other caller and 409 `finished` once it has. | review |
| A record written once (`Result`, `Vocabulary`, `ReviewSet`) has a `Create*` and no update or delete; a second for the same key is refused 409 `already_exists`. | review |
| Output posted after its work ran elsewhere (`Run`'s) is written by the run's recorder alone: the member who created the run, or a worker the service bound to it, which `not_member` does not refuse. Any other caller is refused 403 `not_recorder`. It reads the run as a member does. Its last write (the run-wide `ReviewSet`) completes it, refused 422 `incomplete` until every paper's result and review set and every vocabulary a frame names are in; every write by its recorder after it is refused 409 `finished`. | review |
| A digest of bytes the contract does not hold is a `sha256` field written `sha256:<hex>`, as `AnalysisReceipt.manifest` is. | review |
| An incremental read is a `List*` with a scalar `after`. It answers every item whose server-assigned `seq` is greater than `after`, in order, and is never capped. | review |
| A list private to each member (`RunChatMessage`'s conversation) is a `List*` with a scalar `user_id`: empty means the caller's own, another member's is refused 403 `not_member`, and the agent the service bound names the member whose list it reads. | review |
| A search at an external provider is a `List*` read of hits nested under the resource it is matched against (`GET /topic/{topicId}/hit?term=`), its input scalar query fields. It is typed, never a passthrough, records nothing on the resource, and answers a capped list, not a page; the server may store the provider's answers (`service.Answers`); each hit names the stored records it matches. | review |

**Extending it.** A shape with no precedent here — bulk writes, filtering, async work — starts from the closest existing pattern and adds no structure until a second consumer needs it. The same PR adds the rule to this table, with a test where one is possible. A file travels in `metacensus.v1`: an upload carries its bytes as the request's one `bytes` field, base64 in the JSON body, on a signed write beside its signed record and on an unsigned one beside the rest of the request, and the bytes are read back from a route that serves them.

## Why /healthz and /readyz are not in the contract

`Serve` answers `GET /healthz` and `GET /readyz`, and the manifest declares neither: every route in the manifest is relative to a prefix, and each is relative to nothing. A container runtime probes a service directly rather than through a proxy, which is why neither may move. Including them would mean an absolute path in an otherwise-relative manifest, or a second, empty prefix that makes "prefix" meaningless — and nothing would consume them (their caller is a runtime, not a type importer). `metacensus.v1` already declares `HealthRoutes` at `/healthcheck`, under a prefix; a second prefixless shape would leave two meaning different things. `TestEveryRouteHangsOffADeclaredPrefix` records this. Revisit only if something starts consuming them programmatically.

## Errors

A refusal a handler returns has a **`Failure`** body (common.proto), `{"error": "<text for a person>", "code": "<snake_case>"}`, which `go/server`'s `WriteError` marshals. The HTTP status is the machine-readable signal; `code` is what a client branches on where refusals share a status, such as 403 `not_member` and `not_holder`. `Failure` lists those codes, one entry per status and code (`- 400 \`run_invalid\`: <meaning>`), and a second list of the ones every route can answer, which a route's comment leaves out. A route's comment ends in a `Refuses:` paragraph of the same entries, ordered by status then code; an entry with no condition means `Failure`'s meaning, and a condition is written only where the route's reason is narrower. `go/contract`'s `refusal_test.go` holds the grammar and the references between the lists. routegen generates the code types from the two lists: Go's `routes.Code`, a constant per code and `routes.Codes`, and TypeScript's `FailureCode`, `failureCodes` and `isFailure`. A handler names a code by its constant, which `refusal_code_test.go` holds outside the session code in `go/auth` and `go/service/auth_routes.go`. It is `Failure`, not `Error`: `Error` shadows the TS global and breaks `throw new Error(...)` in an importing module.

## Dependencies

**Skeptical curiosity**: a dependency is weighed, not banned. No test pins a count — this module already rests on protobuf and genproto, so "zero" was never the position, and reimplementing a well-scoped library is often the lower-quality choice. Weigh: cost of ownership; opportunity cost of *not* using it; whether this is the best one available; whether it clears the bar in the abstract.

Two costs weigh heaviest: a requirement in the root `go.mod` reaches every consumer (why generation's heavy graph lives in `routegen`), and a runtime dependency in the npm package ships to the browser. Importing the package's own modules is neither, and always fine.

## Toolchain, pinning, and generation traps

- **buf and protoc-gen-go are `tool` deps of `routegen`, not the root** — in the published module they'd add ~90 indirect requirements (Docker CLI, quic-go, the buf server graph) to every consumer. **Do not `go mod tidy` `routegen`**: it moves the pins and can't complete anyway (something in buf's graph wants a newer Go than the generators are pinned to). Add a requirement by hand.
- **`make gen` and `make test` run `routegen` with `GOWORK=off` and the pinned `GOTOOLCHAIN`** — a `go.work` above the checkout resolves tool versions against the union of its members and lifts the pins; the `go` directive is a floor not a ceiling, so an unpinned toolchain builds plugins against whatever stdlib is present. `protoc-gen-go` stamps its version into every `.pb.go`, so either surfaces as generated-code drift in a PR that never touched a `.proto`.
- **buf runs from the repository root** — every relative path in `buf.gen.yaml` and `routegen` is relative to it. `routegen` finds the root by walking up for the contract's `go.mod` and refuses to run outside the repository.

| Thing | Pinned in | Read by |
|---|---|---|
| Go (module, generator build, consumer floor) | `go` directive in `go.mod`; `routegen/go.mod` matches | CI `setup-go`, Makefile `GOTOOLCHAIN_PIN` |
| `buf`, `protoc-gen-go` | `routegen/go.mod` `tool` directives | `make tools` |
| `golangci-lint` | `tools/go.mod` `tool` directive | `make tools`, `make lint` |
| `ts-proto`, `typescript` (the TypeScript 6 API), `@typescript/native` (`tsc`), pnpm | `ts/package.json` + `pnpm-lock.yaml` | `pnpm install --frozen-lockfile` |
| Node | `ts/.nvmrc` + `engines` floor | `nvm use`, CI `setup-node` |
| `chi` (conformance test only) | `routegen/go.mod` | `make test`; never the contract module |

## Two one-way doors in the layout

Both are part of the module's API once a tag exists, so both are settled deliberately (README, "Layout").

- **The Go packages sit under `go/`**, so imports read `github.com/metacensus/library-api/go/metacensus/v1`. Hoisting `metacensus/` to the root would read better at the call site, but the root is shared with `ts/`, `proto/`, `internal/` and `scripts/`, and a generated `metacensus/` tree there would be the only directory whose name says nothing about which language reads it.
- **`go.mod` is at the repository root, not in `go/`.** A module whose `go.mod` sits in `go/` is versioned by `go/v1.2.3` tags: a plain `v1.2.3` would publish nothing, and `go/v1.2.3` isn't a version `make release` can mint. Rooted here, one plain semver tag does the job, and `routegen` is deliberately unversioned.

## Releasing

A release is dispatched, not a tag push: `make release TYPE=patch|minor|major` or `VERSION=1.4.0` (`DRY_RUN=1` checks without tagging), `make latest`. It validates semver with `scripts/version.sh`, prompts (`YES=1` skips; no TTY refuses without it), dispatches `release.yml` for `HEAD` and exits with the run's result. The workflow refuses a commit not on `main` or an existing tag, trusts main's green `ci.yml` run at the commit (re-running it there only when main has none), then the release-bot App tags it, and the package is packed with pnpm and published with npm; the Go module needs nothing but the tag. Last, it opens a `deps/library-api-vX.Y.Z` bump pull request in each service, as the App with a token scoped to that service, and turns on auto-merge; a service already at or past the version gets none, and a bump that fails CI waits for a person ([#97](https://github.com/metacensus/library-api/issues/97)). Only the App can create a `v*` tag (a tag ruleset), so a pushed tag is refused. There is no conformance gate and no approval step: every commit on `main` has passed service-api-chain's `make api-check` in the merge queue, with service-api-standard's run beside it ([#92](https://github.com/metacensus/library-api/issues/92)), so a release needs no one's sign-off beyond the merge that put the commit there.

**Retracting a release.** No version can be deleted — the Go module proxy keeps it for good — only marked bad and superseded:

1. Open a pull request that reverts the bad change and adds `retract vX.Y.Z // <reason>` to `go.mod`; merge it through the queue.
2. `make release TYPE=patch`. The new version's `go.mod` carries the retraction, so `go get` skips vX.Y.Z for `@latest` and `go list -m -u` flags it, and its bump pull requests move both services past it (an open bump to vX.Y.Z is closed as superseded).
3. npm: within 72h of publishing, `npm unpublish @metacensus/library-api@X.Y.Z`; after that, `npm deprecate @metacensus/library-api@X.Y.Z "<reason>"`. Either needs an npm owner of the package, and the number can never be reused.
4. Leave the tag: deleting it removes nothing from the proxy, and only the App can recreate it. Edit the GitHub release's notes to say it is retracted.

**Licensing** is in the README ("License"). v0.6.0 and earlier shipped unlicensed, and the Go proxy and npm keep them so.

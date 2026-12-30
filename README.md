# The MetaCensus API contract, in Protocol Buffers

Every request and response under `/metacensus/api/v1`, defined once in `.proto` and generated into Go and TypeScript — types, a route manifest, a Go server and a TypeScript client, and the signing chain. The public, unauthenticated surface (`/metacensus/public`) is library-api-public: the Go module `github.com/metacensus/library-api-public` and the npm package [`@metacensus/library-api-public`](https://www.npmjs.com/package/@metacensus/library-api-public).

**Consumers pin a release of the Go module or the npm package**, so a change here ends with a release and a bump in each. Not production-ready ([#87](https://github.com/metacensus/library-api/issues/87)).

Policy and rationale for changing the contract — compatibility, versioning, dependencies, the toolchain, releasing — are in [AGENTS.md](AGENTS.md).

## The signing chain

Two identities answer different questions. A **login token** says who is *connected* — it grants access and permits no write on its own. A **signing key** says who *authored* a record. A signed record's `author_id` is the server's record of the owner the signature's key resolves to, set from the caller outside every signature; the signature carries authorship.

The signing mechanism is **WebAuthn/passkeys** — the enterprise-grade, widely-adopted way to hold a non-extractable private key on a device and prove possession. The object design follows that standard rather than a hand-rolled raw-ECDSA scheme, and **one format serves both layers**: the participant signs with a passkey, the institution countersigns headless (server/HSM), and both are the same `Signature` — a WebAuthn assertion whose challenge is the record's digest. One decoder, one primitive (**ECDSA P-256 / ES256**, WebAuthn's default), the whole chain down.

**No silent assertion is needed, because MetaCensus doesn't sign every request.** The mutable working surface (data extraction, drafts) is unsigned records, off the ledger (common.proto's `Form`); ledger writes are deliberate, bulk, scoped attestations — submitting votes and props for a paper. A passkey gesture at the moment a participant vouches is the correct semantic for "who vouches for this content," and the assertion even carries proof a human was verified. Non-interactive participant signing (curl, CI) has no story and isn't meant to — see [Open questions](#open-questions).

Every write on `metacensus.v1` carries `content`, an `interpretation`, and a `userSignature` over them (`TestEveryWriteCarriesASignature`; exceptions are `unsignedWrites` in `go/contract/signing_test.go`). A stored record is the signed content wrapped, never modified:

```json
{
  "id": "...", "recorded": "2023-11-14T22:13:20Z",
  "content": { "topicId": "...", "type": "Statement", "description": "..." },
  "interpretation": { "spec": "metacensus.sig/2", "contentType": "metacensus.v1.Prop" },
  "userSignature": {
    "keyId": "...", "time": "...",
    "assertion": { "authenticatorData": "...", "clientDataJson": "...", "signature": "..." }
  },
  "institutionalSignature": { "keyId": "...", "time": "...", "assertion": { "...": "..." } }
}
```

WebAuthn doesn't sign arbitrary bytes — it signs `authenticatorData ‖ SHA-256(clientDataJSON)`, with the content digest carried inside `clientDataJSON.challenge`. So the chain is a **digest** and a **wrapper around it**:

```
challenge = SHA-256( JCS( {"content": C, "interpretation": I, "keyId": K, "time": T} ) )
assertion.signature = ECDSA( authenticatorData ‖ SHA-256(clientDataJSON) ),  clientDataJSON.challenge = challenge
```

`C` is the content as the contract's JSON, `I` the interpretation, `K`/`T` the signature's own `keyId`/`time`. **`signing.VerifyUser` is the one to call — do not write a second implementation of this digest.** The **verify procedure** is:

1. **Resolve the key.** `keyId` selects the signer's enrolled key from persistence; that key is the trust anchor. The record never carries its own verification key (a `publicKey` on a general record is a footgun — forge content, key and signature and it "verifies"). The exceptions are sign-up's `user_signature` and CreateKey's `possession`, each verified against a key its own request carries (below).
2. **Recompute the digest** from the record's own `content`, `interpretation`, `keyId` and `time`, and confirm it equals `clientDataJSON.challenge` (base64url). Nothing is reverse-engineered — the challenge is rebuilt from stored inputs.
3. **Verify the signature** over `authenticatorData ‖ SHA-256(clientDataJSON)` under the resolved key. `clientDataJSON` is hashed as stored and only parsed to read `challenge`/`type` — never re-serialised, so a passkey's browser-minted bytes are not a second canonicalization problem.
4. **Apply the layer's acceptance policy** — the *only* honest difference between the layers, a per-layer check, not a second code path. A participant requires `clientDataJSON.type` `webauthn.get`, a known `origin`, and the user-verified flag; the institution requires the countersign `type`, no browser origin, and honest flags. A headless signer must **never forge passkey metadata** — the flags and type are the custody signal a verifier reads (synced vs device-bound is readable from the `BE`/`BS` flags).
5. **The institution nests over the participant.** `institutionalSignature` is the same `Signature`, but its challenge is `SHA-256( JCS( {"signature": userSignature, "interpretation": I, "keyId": K, "time": T} ) )` — it vouches for the whole `userSignature`, so altering the participant's signature invalidates the countersignature.

The **interpretation** is why a record self-describes: append-only, it can be neither re-signed nor allowed to assume the surrounding schema holds still, so it carries the signing scheme (`spec`, an atomic version of canonicalization + digest + curve + encoding) and the payload type (`contentType`). Deriving the type from the current envelope would fail the moment that schema drifts. It is a record property, identical for both signatures, and sealed by both digests.

**Enrollment is verified against a key the request carries, in two writes.** Sign-up is trust-on-first-use: no key is enrolled yet, so `SignUpRequest` carries the enrolling `public_key` — on the request, not on every `Signature` — and the store binds it under `user_signature.key_id`, which must thumbprint it. `CreateKey` enrols a further key: a key the account holds vouches in `user_signature`, resolved from persistence, and the new key proves it is held in `possession`, whose `key_id` must thumbprint `KeyCreateRequest.content.public_key`. `possession` is checked for possession and not held to the window, as one a device link carried is as old as the link; the link's possession meets the window when it is posted. The field comments and `signing.EnrolledKey` carry the rest.

Two more facts reach the schema. **Every id the path binds is inside the signed content**; server-minted ids are not, and can't be — an id that changes what the content *means* is covered, one that is merely its *address* need not be, and `routegen` refuses a signed route that omits a path-bound id. And **no 64-bit number crosses the digest**: JCS prints numbers as ECMAScript would, so `TestNoWideNumbersCrossJCS` holds the "JSON is the wire" rule below to what both languages print identically.

**A user signature attests that its key's owner stated `content`, read under `interpretation`, at `time`.** Its challenge covers exactly those and `keyId`, and every id the path binds sits inside `content`. It does not cover the record's `id`, `recorded`, `authorId`, `removal` or `institutionalSignature`, which the server sets. `time` is the signer's claim, held to `recorded`: the store contract requires every store to answer `signature_stale` once a verified signature's `time` lies more than `store.SignatureWindow`, five minutes, from it, and storetest enforces that, so a captured write cannot be posted again past the window. Nothing orders by `time`: `recorded`, the server's observation, does, or a participant could order their own writes.

**Each store verifies a signature at its write boundary, never the API edge** — the signature travels in the body so it reaches the store intact. **Authorship binds to the key, resolved below the store seam**: the owner of `keyId` is not a client claim, so a signed record's `authorId` is set by the server from the caller; the service fast-fails only that a caller is present and that a vote's `user_id` is the caller. A stored record carries an `institutionalSignature` and reserves the field after it, so the next signature layer is a pure addition (`TestSignedRecordsReserveTheNextField`).

**A finished run is sealed.** A record of form `Sealed` (a run, and the results, vocabularies and review sets it holds) is written by a member and signed by no one; when the run-wide review set lands, the server signs one `Seal` over the run and stores it as `Run.seal`. Its content, a `SealSet`, lists the run first and then each other record by `content_type` and `id`, each with its `Leaf`: `signing.Leaf`, SHA-256 of the record's canonical JSON, a run's `seal` unset. The signature is the participant's digest over that set, under `SealPolicy` (`clientDataJSON.type` `metacensus.seal`, no origin), by a key `GET /institution/key` serves. A reader recomputes each record's leaf, finds it in the set, and calls `signing.VerifyUser(pub, seal.content, seal.interpretation, seal.institutionalSignature, signing.SealPolicy())`. A member's judgments stay outside the seal. `contract.MarshalOptions` writes a field without presence, a scalar, enum or repeated field, even when unset, so one added to a sealed record changes a stored record's leaf, as it changes a user signature's digest, and seals taken before it stop verifying until a reseed seals the records again; an unset message-typed field is omitted and changes neither. `store.Runs.CompleteRun` stores the run-wide set and the seal in one step and refuses a seal that does not commit to exactly the run's records (`store.CheckSeal`); the signing key stays in the service. Approving a run (`UpdateApprovedRun`) checks its seal again, over the records the run holds then and under the keys `GET /institution/key` serves.

**A paper is unsigned, and a file is sealed.** A topic takes a publication up as a `Paper`, form `Unsigned`: adding or importing papers asks for no passkey, and the server sets `author_id` to the member who added it. A member uploads a file's bytes and the server hashes them, builds the `PublicationFile` with its own `sha256`, and seals it as it stores the bytes: one `Seal` over a `SealSet` whose single entry is the record's `Leaf`, with the institution key, as a finished run is sealed. A reader recomputes the leaf, verifies the seal against `GET /institution/key`, then hashes the bytes. A file is never removed. `store.Files` stores the record and refuses a seal that does not commit to it (`store.CheckFileSeal`).

**A protocol's draft is registered, not signed.** `Protocol` stays `Unsigned` and editable; `CreateProtocolRegistration` stores an `Anchored` `ProtocolRegistration` whose `protocol_sha256` is `signing.Leaf` of the draft as `GetProtocol` answers it, so the member signs the digest of the whole draft. An edit changes the draft's leaf, `recorded` included, and a field added to `Protocol` changes every draft's, so a draft registered before it is registered again. The server keeps only the live draft: after an edit a registration shows that its author registered a draft with its digest, which a reader checks against a copy they kept. Registering again adds a registration, and the last one `ListProtocolRegistrations` answers that still has its content stands.

**`ts/test/wire.test.mjs` pins the wire and the cross-language chain:** protojson and ts-proto must emit the same document, and a signature Go makes must verify in TypeScript — the DER assertion Go writes, TypeScript recomputes the challenge for and verifies. Cross-language signing across the full write path is not tested ([#31](https://github.com/metacensus/library-api/issues/31)); the signing module's own behaviour is unit-tested in `ts/test/signing.test.mjs`. How to sign in each language is in [ts/README.md](ts/README.md), "Signing", and the [`go/signing`](go/signing/signing.go) package comment.

## JSON is the wire

Protobuf binary is not used, supported, or a fallback — protobuf is here for the schema, code generation and breaking-change detection.

- **Marshal with `protojson`, never `encoding/json`** — `go/` exports `Marshal`, `Unmarshal`, `MarshalOptions`. Under `encoding/json` the generated types produce enums as integers and timestamps as `{"seconds","nanos"}`.
- **Field names are `lowerCamelCase` on the wire** (protojson converts; no `json_name` overrides). **Enum values are PascalCase**, nested in their message, zero value `Unspecified`. **All ids are strings.**
- **No 64-bit integer, float or double** — use `int32`/`uint32` or a string (see the signing chain).
- **Presence is expressed only through message-typed fields.** `EmitDefaultValues` + ts-proto's `useOptionals=messages` makes scalars/enums/repeated always present and message fields `?: T | undefined`; a proto3 `optional` scalar is a third case the two sides would disagree about — use `google.protobuf.Int32Value` and friends.

## Routes

Each resource file declares its routes (`topic.proto` → `TopicRoutes`); **to read the whole table, read the generated manifest** — [`go/server/routes`](go/server/routes/manifest.go) or `ts/src/route-manifest.ts`; to review it, read [routes.md](routes.md), the same table grouped by form with an example of each message on the wire. `params`, `query` and `body` account for every field of a request message, so a request message models the whole request, not only its body.

The prefix (`routes.Prefix`) is part of the contract and generated from `model.Packages`; every `path` is relative to it, and each route carries its own `prefix`. `TestPrefix` pins its invariants (absolute, no trailing slash, none nested); `TestNonConformingRoutes` holds the route conventions of [the request standard](AGENTS.md#the-request-standard) at zero exceptions. They are route declarations, not a gRPC commitment — nothing generates or serves gRPC.

## Layout

**Three Go modules.** The contract, which consumers import, and the generator and the linter, which nobody does.

```
proto/            .proto sources and buf config
go/               the contract in Go (go/metacensus/v1)
go/contract/      the wire encoder and the whole-contract schema tests
go/server/        generated handler interfaces + registration, hand-written runtime
go/server/routes/ the generated route manifest (routes.Prefix, routes.Routes)
go/kit/           what every Go service shares over HTTP: logger, request id, access log, health, error write, outbound client, bounded reads
go/kit/propagate/ the request id carried through Temporal, from a client into its workflows and activities
go/kit/env/       a worker's environment at startup: its Temporal connection, its health address and its own fields, read once with every problem reported together
go/kit/githubapp/ the JWT a GitHub App authenticates with, signed RS256 over the standard library
go/signing/       the signing chain: JCS, the digest, sign and verify, key recovery
go/analysis/      the rules by which an analysis's selection reads a run's results
go/store/         the persistence port a backend implements
go/auth/          the session and login-challenge ports + in-memory ones for tests and local runs
go/service/       the handlers: store + auth + minting, behind the server interfaces
go/pubmed/        a service.Resolver and service.Searcher over NCBI E-utilities
go/doi/           a service.Resolver over doi.org's content negotiation
go/valkey/        auth.Sessions, auth.Challenges, service.Counters and a shared Pacer in Valkey, through Sentinel
ts/               the contract in TypeScript — the npm package
                  (ts/index.ts the contract, ts/signing.ts the signing chain,
                  ts/analysis.ts the analysis rules)
internal/         protoscan (the .proto tree scan both modules check against), memstore (an in-memory store.Store, store.Unsigned, store.Bytes, store.Protocols, store.Reviews, store.Analyses, store.Runs and store.RunChats)
routegen/         module 2: the generator, renderers, templates, pinned tools,
                  and the suites that exercise what it emits (chitest, wireserver)
tools/            module 3: golangci-lint, pinned, which make lint runs over modules 1 and 2
scripts/          version.sh, which make release uses to mint tags
```

| | Holds | May require | Imported by |
|---|---|---|---|
| `github.com/metacensus/library-api` | the contract | little, each addition weighed | consumers |
| `github.com/metacensus/library-api/routegen` | generation and its tests | anything — chi, buf, protoc-gen-go | nobody, ever |
| `github.com/metacensus/library-api/tools` | the linter | golangci-lint | nobody, ever |

The split has one reason: a `tool` directive is a real module requirement, so buf's ~90 transitive requirements and chi would land on every consumer. Both are generation, so both live in module 2, which is `replace`d onto the working tree. golangci-lint's graph is the same weight, kept apart in module 3 so it cannot move generation's pins. **The Go packages sit under `go/`** (imports read `github.com/metacensus/library-api/go/metacensus/v1`) and **`go.mod` is at the repository root** — both one-way doors once a tag exists, both explained in [AGENTS.md](AGENTS.md).

## Consuming it

```bash
go get github.com/metacensus/library-api          # import github.com/metacensus/library-api/go/...
npm install @metacensus/library-api               # types, route manifest, a client
```

```go
import v1 "github.com/metacensus/library-api/go/metacensus/v1" // the contract
import "github.com/metacensus/library-api/go/server/routes"    // the route table
import "github.com/metacensus/library-api/go/signing"          // the signing chain
import "github.com/metacensus/library-api/go/analysis"         // the analysis rules
```

```ts
import type { Topic } from "@metacensus/library-api";   // the contract
import { sign } from "@metacensus/library-api/signing"; // the signing chain
import { refusal } from "@metacensus/library-api/analysis"; // the analysis rules
```

**`@metacensus/library-api/signing` is an entry point of its own**, so a consumer who only wants `Topic` needn't resolve a pile of WebCrypto, and `@metacensus/library-api/analysis` beside it mirrors `go/analysis`; `check-entry-points.mjs` derives the set from `package.json`. Go's packages are separate already. A consumer's Go must satisfy the `go` directive in the root `go.mod`. Client usage is in [ts/README.md](ts/README.md).

## Working on it

```bash
make          # list every target
make gen      # regenerate Go, TypeScript, the manifest, the server and the client
make check    # lint, formatting, fresh generated output, tests; stage changes first
make hooks    # optional: lint, format and freshness checks on commit
```

From a fresh clone nothing has to be installed first — `gen` and `check` build the pinned generators and install the TypeScript toolchain as prerequisites. **Generated code is committed, and `make gen` is the only way to write it** — `make gen` clears those paths before it writes, and `make check` fails on a diff or a stray file under them. The written paths are named once in the Makefile's `GENERATED`; `routegen` refuses to run outside the repository root, since its output paths are relative. The toolchain pins, and the traps around them, are in [AGENTS.md](AGENTS.md).

## The generated server

`routegen` writes `go/server/routes_gen.go` per service: a handler interface with one method per rpc (path, query and body already bound), an `Unimplemented<Service>` answering 501, and a `Register<Service>` that binds and dispatches. **`go/server`'s own comments are the account of itself** — `runtime.go` for the package, `Mux`'s doc comment for what it leaves to the router. `Unimplemented<Service>` is the whole default; persistence is entirely the implementer's. Two facts decide how you mount:

- **`Runtime.Prefix` is literal, and `""` means no prefix.** A router already mounted at the contract's prefix wants the zero value; one at the origin root wants `routes.Prefix`.
- **`Runtime.OnError` is how a service sees the error behind a 5xx.** Set, it is called for every 5xx a generated route answers with the route's name (`"TopicRoutes.GetTopic"`) and the error, never the request or its body, and not for a 4xx; unset, nothing is reported.
- **Any `Mux` that is not a `StdMux` must set `PathValue`**, and a `chi.Router` wants `server.EscapedPathValue` — `ServeMux` percent-decodes a segment, chi does not, and the client percent-encodes every one. `Register<Service>` panics until it's set.

```go
type topics struct{ server.UnimplementedTopicRoutes }

func (topics) GetTopic(ctx context.Context, req *v1.TopicGetRequest) (*v1.Topic, error) {
	t, err := store.Lookup(ctx, req.TopicId) // your persistence, your choice
	if err != nil {
		return nil, server.Errorf(http.StatusNotFound, "not_found", "no such topic")
	}
	return t, nil
}

mux := http.NewServeMux()
server.RegisterTopicRoutes(server.StdMux{ServeMux: mux}, &server.Runtime{Prefix: routes.Prefix}, topics{})
```

On a `chi.Router`, set `PathValue: server.EscapedPathValue` and register inside whatever it's mounted under. `routegen/chitest` pins both routers' behaviour.

A route that serves bytes is handled by a method returning `*httpbody.HttpBody`, written as it is under its `content_type`. A request whose `bytes` field uploads a file is read under `Runtime.MaxFileBytes` in base64 plus `MaxBodyBytes`, and its file held to `MaxFileBytes`; every other body to `MaxBodyBytes`.

## The service layer

`go/service` implements those handler interfaces over two ports, so a backend supplies persistence and nothing else — no routing, no request handling. `service.New(service.Config{Store: …, Sessions: …, Challenges: …})` returns the handlers; `h.Serve(ctx, port, logger)` runs them as a backend's whole HTTP process, or `h.Register(mux, rt)` mounts them on the backend's own mux. Either way the content routes sit behind the bearer middleware and the auth routes (login challenge, login, sign-up, refresh, logout) behind the refresh-cookie adapter — none of the auth routes can require a live session, since each comes before one, establishes one or ends one. `CreateLoginChallenge` and `Login` are rate-limited per address, and `SignUp` per address and per email, and `SendRunChatMessage` per member (the address is the X-Forwarded-For entry `RateLimits.TrustedProxyHops` from the right), refused with 429 `rate_limited` and a `Retry-After` header; `Config.RateLimits` sets each rate or turns the limits off, and its `TrustedProxyHops` must be set behind a proxy, or every caller is counted as the proxy. `Config.Counters` counts them across replicas, and without it, or call by call while it errors, each replica counts in its own memory; the limits keyed by a value a caller chooses freely (an email, a device link) count in memory always.

- **`go/store`** is the persistence port, `Store` for signed and anchored records, `Unsigned` for unsigned ones, papers among them, `Files` for publications' files, each sealed, `Protocols` for topics' protocols, `Reviews` for methodologies, questions and their holds, answers and grades, `Analyses` for analysis specs, their confirmations and analyses, `Runs` for topics' runs and their results, vocabularies, review sets, judgments and approved versions, which seals a finished run, `RunChats` for each member's conversation with an agent about a run, beside `Runs`, whose approved version a proposal is checked against, and `Bytes` for files' bytes, by their SHA-256: a write takes a fully-minted record and returns only an error, in a closed vocabulary (`store.KindOf`) the service maps to an HTTP status, and `store.Wrap` sorts a backend's error into it; every implementation proves itself with [`go/store/storetest`](go/store/storetest/storetest.go); the service's tests run against an in-memory store, `internal/memstore`, that passes the same suite.
- **`go/auth`** is the session port: a short-lived access token the bearer middleware resolves to a `callerID` per request, a long-lived, rotating refresh token that mints a fresh one at `/refresh` and is revoked at logout, the single-use challenge a login's passkey assertion signs, and the code that verifies a new account's email address. A backend supplies a persistent `Sessions`, `Challenges` and `Verifications`, each proven with [`go/auth/sessiontest`](go/auth/sessiontest/sessiontest.go), [`go/auth/challengetest`](go/auth/challengetest/challengetest.go) and [`go/auth/verificationtest`](go/auth/verificationtest/verificationtest.go); `MemorySessions`, `MemoryChallenges` and `MemoryVerifications` serve tests and local runs, and `go/valkey` holds both in Valkey. A `Sessions` that is also an `AccountSessions` ends every session of an account, which `CreateKeyRevocation` needs and answers 501 without; `MemorySessions` and `go/valkey`'s are each one. A store that cannot answer wraps `ErrUnavailable`, which the middleware and the auth routes answer 503, so a client keeps its tokens. How the refresh token stays out of a browser's JavaScript, is in the package doc, and what a reverse proxy setting the refresh cookie needs in `CookieAdapter`'s. The credentialed-CORS configuration the browser posture needs, and whether the refresh cookie is set here or by a reverse proxy, are the operator's.

Per request it resolves the caller, mints the `id` and `recorded` (record-level, outside the signed content, so a signature survives assembly), calls the store once, and maps its `Kind` to a status. It verifies no signature, and fails fast only on checks the store re-enforces — a caller is present, and a vote's `user_id` is that caller. It sets a topic's, a prop's, a paper's and a file's `authorId` from the caller, and seals a file's record with the institution key; holding the caller to the owner `keyId` resolves to needs the key history, so it is the store's, below the seam. `go/service`'s package comment is the account of itself.

## The generated client

The same walk writes `ts/src/client.ts`: a **batteries-included** `Client`, and an `UnsignedClient` for the routes whose manifest `form` is `Unsigned` or `Sealed` (it takes no signer and never signs; `client.unsigned` is one over `Client`'s session). Constructed with `{ baseUrl, fetch?, signer?, token? }`, `Client` owns its HTTP — it builds the path, holds the session token across `login`/`logout` (adding `Authorization` itself), and signs writes through the injected `signer`. Reads return flat records (`getTopic` → `TopicRecord`, `{id, recorded, authorId, ...content}`, `authorId` where the record names one); a signed-envelope read also gets a `getTopicSigned` twin returning the raw envelope, for verifying authorship. Writes take flat content, never an envelope. A 2xx is parsed and cast; a non-2xx throws `ApiError` (status, url, raw text, `failure`). An upload takes its file as a `Uint8Array` and sends it in base64; a route that serves bytes gets a method returning its URL, which the caller fetches with the session's `Authorization`. Usage is in [ts/README.md](ts/README.md).

## Open questions

- **A member revokes their own keys; marking what a compromised key signed is open.** Per-device and synced passkeys mean several keys per participant over time, which the key-history-by-timestamp model already allows — a record stays verifiable forever by resolving the key in force at signing time. `CreateKey` enrols a further key, a key the account holds vouching for it, and `CreateKeyRevocation` ends keys, signed by a live key of the account: once the revocation is stored, a revoked key signs no write, opens no session and vouches for no key, every session of the account ends, and what it signed before still verifies. An account keeps at least two live keys (409 `too_few_keys`), so recovery is: log in with a live key, revoke the lost one, enrol a new one. Still open (#158): `suspect_since`, the owner's claim of when a compromise began, which every service refuses (422 `suspect_since_set`), and an operator's revocation for an account with no live key to sign one. Synced-vs-device-bound is a custody distinction readable from the assertion's `BE`/`BS` flags, recorded honestly rather than as a field.
- **Non-interactive participant signing has no story.** A passkey assertion needs a user gesture and a browser authenticator, so curl, CI and any headless *participant* cannot produce one — deliberately (see "The signing chain"). The institutional layer is headless by design; a headless participant would need a different enrolled key type, which nothing defines.
- **The browser passkey ceremony lives in the consumer.** `go/signing` and `ts/src/signing.ts` expose the format primitives — build the digest, verify an assertion, sign headless — but `navigator.credentials.create()/get()` is the consumer's. The generated TypeScript client's `Signer` is the seam it plugs into.
- **Should the client be split out?** `sideEffects: false` already lets a bundler drop it, so it is not urgent. A query field at its zero value is left out of the query string, which the server reads as that zero value. Refs [#4](https://github.com/metacensus/library-api/issues/4).
- **Cross-language wire agreement is checked for the shapes the contract has, not the ones it could grow** — a 64-bit integer, a map, a `oneof` are untested, so the pairing in `proto/buf.gen.yaml` is only checked where a route exercises it.

## License

AGPL-3.0-only ([LICENSE](LICENSE)), except `ts/`, which is BSD-3-Clause ([ts/LICENSE](ts/LICENSE)).

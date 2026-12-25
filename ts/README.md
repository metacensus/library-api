# @metacensus/library-api

TypeScript interfaces for the MetaCensus API contract — every request and
response under `/metacensus/api/v1`, generated from the `.proto` sources that
also generate the Go side. The public, unauthenticated surface is
[`@metacensus/library-api-public`](https://www.npmjs.com/package/@metacensus/library-api-public).

What ships is the generated interfaces, the route manifest, `protobufPackage`, a
batteries-included client, and the signing chain. How dependencies
are weighed is in the repository's AGENTS.md, under "Dependencies".

```bash
npm install @metacensus/library-api
```

```ts
import { Client, ApiError, type Signer } from "@metacensus/library-api";

const client = new Client({ baseUrl: "https://api.example.com", signer });
const { challenge } = await client.createLoginChallenge({});
await client.login({ assertion });                // a passkey's assertion over challenge; token stored internally
const topic = await client.getTopic({ topicId }); // TopicRecord: { id, recorded, name, description }
```

`Client` is batteries-included: it owns its `fetch`, holds the session token
across `login`/`logout`, and signs writes with the `signer` you inject. It is the
client to reach for. Construct it with:

- `baseUrl` — the origin; the client adds `/metacensus/api/v1` and the route.
- `fetch?` — a `fetch` to use instead of the global, for tests or instrumentation
  (wrap the global to add retries, a 401 policy, or logging).
- `signer?` — signs writes; see "Writes", below. Omit it for a read-only client. (`UnsignedClient` has no such option.)
- `token?` — an initial bearer token, to resume a session without logging in.
- `credentials?` — the fetch credentials mode; set `"include"` in a browser so
  the `HttpOnly` refresh cookie rides `refresh()` and `logout`. See "Auth", below.

A non-2xx response throws `ApiError` (`method`, `url`, `status`, the raw
`body`, and `failure`, the body decoded as a `Failure`, `{ error, code }`, which
a handler's refusal carries: switch on `failure.code`, a `FailureCode`, or test
one with `isFailure(error, code)`. A 404 or 405 comes from
the router, not a handler, so its `failure` is `undefined`), the response's
`headers`, and `retryAfter`, its `Retry-After` in whole seconds from now, which
a 429 `rate_limited` carries.

Every scalar is required, which is what makes Go's `EmitDefaultValues`
and these types describe the same document: `client.createTopic({ content: { name } })`
does not type-check, `{ content: { name, description: "" } }` does.

## Which client for which record

A record has a form (`Anchored`, `Sealed` or `Unsigned`; see the repository README), and the form says which client carries it:

| Client | Records | Signs |
| --- | --- | --- |
| `Client` | the auth, health and member routes, a publication file's bytes, and every anchored record: topic, prop, vote, user, key, protocol registration | writes, through `signer` |
| `UnsignedClient` | every unsigned or sealed record, which no caller signs: a run and what it holds (`getRun`, `listResults`), its approved version (`getApprovedRun`, `updateApprovedRun`) and a member's conversation with an agent about it (`sendRunChatMessage`, `listRunChatMessages`), the institution's keys (`listInstitutionKeys`), publication (`createPublication`, `getPublication`), its versions (`listPublicationVersions`, `createPublicationVersion`), its files (`listPublicationFiles`, `createPublicationFile`), a topic's papers (`listPapers`, `createPaper`) and the search hits matched against a topic (`listHits`) | never; it takes no `signer` |

`client.unsigned` is an `UnsignedClient` over the same session as `client`, so a `login` or `logout` on `client` is already in effect for it. `new UnsignedClient({ baseUrl, fetch?, prefix?, token?, credentials? })` also stands alone, for a caller that writes only unsigned records.

```ts
import { Identifier_Scheme } from "@metacensus/library-api";

const publication = await client.unsigned.createPublication({ identifier: { scheme: Identifier_Scheme.Pmid, value: pmid } });
const { items, searched } = await client.unsigned.listHits({ topicId, term });
```

## Reads: flat record or signed envelope

A read returns the **flat record** — the domain object with the server's `id`
and `recorded` folded in, and the `{content, userSignature}` envelope gone:

```ts
const topic = await client.getTopic({ topicId }); // { id, recorded, name, description }
topic.name; // not topic.content.name
```

The envelope isn't uniform, so the record isn't either:

| Response shape | `getX` / `listX` returns |
| --- | --- |
| id-bearing envelope (topic, prop, user) | `TopicRecord` — `{ id, recorded, ...content }` — / `TopicRecord[]` |
| a vote — envelope with **no `id`** | `VoteRecord` (no `id`) / `VoteRecord[]` |
| a member — already flat | `Member`, unchanged / `Member[]` |

When you need the signature itself — verifying authorship, comparing `recorded`
against the signer's `time`, or re-checking the assertion — each signed-envelope
read has a **`getXSigned`** twin that returns the raw envelope:

```ts
import { verifyUser, participantPolicy } from "@metacensus/library-api/signing";

const signed = await client.getTopicSigned({ topicId }); // { id, recorded, content, interpretation, userSignature }
// Your key directory: the author's `listUserKeys` items, and their sign-up key.
// That key is the one of `candidateKeys` over the assertion of the
// `userSignature` on the author's own `getUserSigned` record whose `keyId`
// equals that `userSignature.keyId`. Never recover a key from the record being
// checked: any signature matches the key it was made with.
const pub = await resolveEnrolledKey(signed.userSignature.keyId);
await verifyUser(pub, signed.content, signed.interpretation, signed.userSignature, participantPolicy(origin));
```

`getXSigned` exists only where there's a signature to see; `Member` has none. A user read answers `email` empty, so only the caller's own record, through `/self`, verifies.

## Writes and the signer

A write takes **flat content** — never the envelope — and the `signer` returns
the record's `interpretation`, the `Signature` over it, and (sign-up only) the
enrolling `publicKey`; the client assembles the body. The signer is set once on
the constructor, because the key it signs with is identical for a session. The
signing mechanism is a **passkey (WebAuthn)**: the signer runs the ceremony and
packages its assertion — the private key never enters the client, and cannot,
because a passkey's key is non-extractable in the authenticator.

`createKey` enrols a further key: the signer signs `userSignature` with a key the account holds, and the caller supplies `possession`, which the key being enrolled signs over the same `content` and `interpretation` (`metacensus.v1.Key`).

```ts
import {
  interpretation, signingTime, userChallenge, keyId, participantPolicy,
} from "@metacensus/library-api/signing";

const signer: Signer = async (content, contentType) => {
  const interp = interpretation(contentType); // { spec, contentType } — the client names contentType
  const kid = await keyId(publicKey);
  const time = signingTime(); // never toISOString(): its .000Z fails on the server

  // The digest the assertion must commit to, carried as the WebAuthn challenge.
  const challenge = await userChallenge(content, interp, kid, time);
  const cred = await navigator.credentials.get({
    publicKey: { challenge, allowCredentials: [/* this device's passkey */] },
  });

  const r = cred.response as AuthenticatorAssertionResponse;
  return {
    interpretation: interp,
    signature: {
      keyId: kid,
      time,
      assertion: {
        authenticatorData: toBase64Url(r.authenticatorData),
        clientDataJson: toBase64Url(r.clientDataJSON), // its challenge === base64url(challenge)
        signature: toBase64Url(r.signature),           // DER, verified as-is
      },
    },
  };
};

const client = new Client({ baseUrl, signer });
const created = await client.createTopic({ content: { name: "A review", description: "" } });
// TopicRecord, flattened like a read
```

The client supplies `content` and the exact `contentType` (the one thing left to
the caller, and the easiest to get wrong); the signer builds the interpretation
and the assertion. A headless signer (a server or a test) builds the same shape
with `assert()` instead of a browser ceremony — one format, both layers. A write
on a client built without a signer throws. **The browser ceremony above is a
sketch; the package ships none.**

## Files

A file is uploaded without a signature: `createPublicationFile` takes the PDF's
bytes as a `Uint8Array` and sends them in base64, and the server hashes them,
builds the record and seals it. A route that serves bytes answers no record:
its method returns the URL, and the caller fetches it with the session's
token.

```ts
import { PublicationVersion_Stage } from "@metacensus/library-api";

const bytes = new Uint8Array(await pdf.arrayBuffer());
const version = await client.unsigned.createPublicationVersion({ publicationId, stage: PublicationVersion_Stage.VersionOfRecord, identifiers: [], published: "2018 Nov" });
const file = await client.unsigned.createPublicationFile({ publicationVersionId: version.id, bytes, name: "paper.pdf" });

const url = client.getPublicationFile({ publicationId, publicationFileId: file.id });
const res = await fetch(url, { headers: { Authorization: `Bearer ${client.token}` } });
```

## Auth and the session token

There are two tokens. The **access token** is short-lived: `login` and `signUp`
store the one they return, the client adds `Authorization: Bearer <token>` to
every later request, and `session.expiresIn` (seconds) says how long it lasts.
`token` (a getter) exposes the current one, to persist and restore a session via
the `token` option. `signUp` signs its `User` content through the same signer;
the signer returns the enrolling `publicKey`, which the client sends on the
request (not on the signature — no record carries its own verification key) and
the store binds under the signature's `keyId`.

`login` takes a passkey assertion over a challenge `createLoginChallenge`
minted: `navigator.credentials.get` with that challenge, its response encoded
base64url as `Signature.Assertion`. It names no key; the server recovers the
candidates from the signature, as `candidateKeys` in
`@metacensus/library-api/signing` does, and the account holding one logs in. A
challenge serves one login, succeeding or not, for five minutes.

The **refresh token** is long-lived and never touches JavaScript. In a browser
the server keeps it in an `HttpOnly` cookie, so `refresh()` sends an empty body
and lets the cookie speak — construct the client with `credentials: "include"`
so the browser attaches that cookie (and the deployment must answer credentialed
CORS for your origin). `refresh()` returns a fresh `Session` and stores its new
access token, exactly as `login` does; the refresh token is rotated on each use
and `logout` revokes it. A non-browser caller with no cookie can instead pass the
token in `RefreshRequest.refreshToken` (and `LogoutRequest.refreshToken`) — the
contract is cookie-agnostic; the cookie is a transport the server adds.

The client keeps no refresh policy of its own: a 401 on an expired access token
is an ordinary `ApiError`, and the consumer decides when to call `refresh()` and
retry (react-query, say). Refresh at or before `expiresIn` to avoid the round
trip.

## Signing

Every write carries a `content` message, an `interpretation`, and a
`userSignature` over both. A session token says who is connected; the signature says who authored the record, and the API server does
not check it — it is verified by the persistence layer, behind the edge.
`@metacensus/library-api/signing` is what your `Signer` uses, and what a verifier calls:

```ts
import {
  SPEC, interpretation, userChallenge, assert, verifyUser,
  authenticatorData, participantPolicy, keyId, generateKeyPair, FLAG_UP, FLAG_UV,
} from "@metacensus/library-api/signing";

const { privateKey, publicKey } = await generateKeyPair(); // ECDSA P-256 (ES256)
```

The mechanism is **WebAuthn/passkeys**, one format for both the participant and
the institution (ECDSA P-256 / ES256). This module is the toolkit: `interpretation`,
`signingTime` and `userChallenge` build the digest, `assert` makes a headless assertion,
`verifyUser`/`verifyCountersign` check one under a `participantPolicy` or
`institutionPolicy`. `routes` carries a `signed` flag per route, so "which routes
need a key?" is a lookup rather than a guess.

The scheme, the digest, and the verify procedure are the repository README's
"The signing chain"; `go/signing` is the other half that computes the same digest
and whose DER assertions this module verifies.

## The wire

The wire format is JSON, not protobuf binary. Field names are `lowerCamelCase`
on the wire, enum values are PascalCase, and all ids are strings.

Source, the derivation of every field, and the Go module:
<https://github.com/metacensus/library-api>

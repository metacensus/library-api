// Client is batteries-included: it owns fetch, holds the token, and signs
// writes through an injected signer. These drive it against a fake fetch and
// check the request that goes out, the token lifecycle, and the two shapes a
// read comes back in — flat view or signed envelope.
import { test } from "node:test";
import assert from "node:assert/strict";
import { Client, UnsignedClient, ApiError, isFailure } from "../dist/src/client.js";
import { failureCodes } from "../dist/src/failure.js";
import { requestIdHeader } from "../dist/src/route-manifest.js";

const BASE = "https://api.test";

// A fake fetch that records each call and replies with a canned response.
// reply is a {status, body} object, or a function of (url, init).
function fetcher(reply = { status: 200, body: "{}" }) {
  const calls = [];
  const fetch = async (url, init) => {
    calls.push({ url, method: init.method, headers: init.headers, body: init.body, credentials: init.credentials });
    const r = typeof reply === "function" ? reply(url, init) : reply;
    return { status: r.status ?? 200, headers: new Headers(r.headers), text: async () => r.body ?? "" };
  };
  return { calls, fetch };
}

const json = (body) => ({ status: 200, body: JSON.stringify(body) });

// --- reads: flat view vs signed envelope --------------------------------

test("a read flattens the envelope to {id, recorded, authorId, ...content}", async () => {
  const env = { id: "t1", recorded: "2023-01-01T00:00:00Z", authorId: "u1", content: { name: "N", description: "d" }, userSignature: { signerId: "u1" } };
  const { calls, fetch } = fetcher(json(env));
  const topic = await new Client({ baseUrl: BASE, fetch }).getTopic({ topicId: "t1" });

  assert.deepEqual(topic, { id: "t1", recorded: "2023-01-01T00:00:00Z", authorId: "u1", name: "N", description: "d" });
  assert.equal("userSignature" in topic, false);
  assert.equal("content" in topic, false);
  assert.equal(calls[0].method, "GET");
  assert.equal(calls[0].url, `${BASE}/metacensus/api/v1/topic/t1`);
  assert.equal(calls[0].body, undefined);
});

test("a read of removed content flattens to {id, recorded, authorId, removal}", async () => {
  const removal = { userId: "u1", recorded: "2023-02-01T00:00:00Z" };
  const env = { id: "t1", recorded: "2023-01-01T00:00:00Z", authorId: "u1", removal, userSignature: { keyId: "k1" } };
  const topic = await new Client({ baseUrl: BASE, fetch: fetcher(json(env)).fetch }).getTopic({ topicId: "t1" });

  assert.deepEqual(topic, { id: "t1", recorded: "2023-01-01T00:00:00Z", authorId: "u1", removal });
});

test("the getXSigned variant returns the raw envelope, unchanged", async () => {
  const env = { id: "t1", recorded: "r", content: { name: "N", description: "d" }, userSignature: { signerId: "u1", value: "SIG" } };
  const signed = await new Client({ baseUrl: BASE, fetch: fetcher(json(env)).fetch }).getTopicSigned({ topicId: "t1" });
  assert.deepEqual(signed, env);
});

test("a vote envelope has no id, in either shape", async () => {
  const items = [{ recorded: "r", content: { topicId: "t1", propId: "p1", userId: "u1", position: "For", explanation: "", citations: [] }, userSignature: {} }];
  const c = new Client({ baseUrl: BASE, fetch: fetcher(json({ items })).fetch });

  const flat = await c.listVotes({ topicId: "t1", propId: "p1" });
  assert.equal("id" in flat[0], false);
  assert.equal(flat[0].position, "For");

  const signed = await c.listVotesSigned({ topicId: "t1", propId: "p1" });
  assert.deepEqual(signed, items);
});

test("a Member is already flat and has no signed variant", () => {
  assert.equal(typeof Client.prototype.getMember, "function");
  assert.equal(Client.prototype.getMemberSigned, undefined);
});

test("getMember returns the record unchanged", async () => {
  const member = { id: "u1", joined: "j" };
  const got = await new Client({ baseUrl: BASE, fetch: fetcher(json(member)).fetch }).getMember({ topicId: "t1", userId: "u1" });
  assert.deepEqual(got, member);
});

test("a list flattens per item; the signed list keeps the envelopes", async () => {
  const items = [
    { id: "t1", recorded: "r1", authorId: "u1", content: { name: "A", description: "" }, userSignature: {} },
    { id: "t2", recorded: "r2", authorId: "u1", content: { name: "B", description: "" }, userSignature: {} },
  ];
  const c = new Client({ baseUrl: BASE, fetch: fetcher(json({ items })).fetch });
  assert.deepEqual(await c.listTopics({}), [
    { id: "t1", recorded: "r1", authorId: "u1", name: "A", description: "" },
    { id: "t2", recorded: "r2", authorId: "u1", name: "B", description: "" },
  ]);
  assert.deepEqual(await c.listTopicsSigned({}), items);
});

test("listTopics puts memberId in the query, and leaves it off when unset", async () => {
  const { calls, fetch } = fetcher(json({ items: [] }));
  const c = new Client({ baseUrl: BASE, fetch });
  await c.listTopics({ memberId: "u 1" });
  await c.listTopics({});
  assert.equal(calls[0].url, `${BASE}/metacensus/api/v1/topic?memberId=u+1`);
  assert.equal(calls[1].url, `${BASE}/metacensus/api/v1/topic`);
});

test("listTopicVotes puts userId in the query, and leaves it off when unset", async () => {
  const { calls, fetch } = fetcher(json({ items: [] }));
  const c = new Client({ baseUrl: BASE, fetch });
  await c.listTopicVotes({ topicId: "t1", userId: "u1" });
  await c.listTopicVotes({ topicId: "t1" });
  assert.equal(calls[0].url, `${BASE}/metacensus/api/v1/topic/t1/vote?userId=u1`);
  assert.equal(calls[1].url, `${BASE}/metacensus/api/v1/topic/t1/vote`);
});

// --- writes: flat content in, signer drives the envelope ----------------

// A fake signer, standing in for a passkey ceremony: it returns the record's
// interpretation and a Signature (contents unimportant to the client), plus, on
// sign-up, the enrolling public key.
const fakeSigner = (record = {}) => async (content, contentType) => ({
  interpretation: { spec: "metacensus.sig/2", contentType },
  signature: { keyId: "k1", assertion: { authenticatorData: "a", clientDataJson: "c", signature: "S" } },
  ...record,
});

test("createTopic signs under its contentType, sends the envelope, returns the flat view", async () => {
  let signedWith;
  const signer = async (content, contentType) => {
    signedWith = { content, contentType };
    return (await fakeSigner()(content, contentType));
  };
  const created = { id: "t9", recorded: "r", authorId: "u1", content: { name: "N", description: "" }, userSignature: {} };
  const { calls, fetch } = fetcher(json(created));

  const view = await new Client({ baseUrl: BASE, fetch, signer }).createTopic({ content: { name: "N", description: "" } });

  assert.deepEqual(signedWith, { content: { name: "N", description: "" }, contentType: "metacensus.v1.Topic" });
  const body = JSON.parse(calls[0].body);
  assert.deepEqual(body.content, { name: "N", description: "" });
  assert.deepEqual(body.interpretation, { spec: "metacensus.sig/2", contentType: "metacensus.v1.Topic" });
  assert.equal(body.userSignature.keyId, "k1");
  assert.equal(calls[0].url, `${BASE}/metacensus/api/v1/topic`);
  assert.deepEqual(view, { id: "t9", recorded: "r", authorId: "u1", name: "N", description: "" });
});

test("createProp keeps the path id out of the body and signs under Prop", async () => {
  let contentType;
  const signer = async (c, ct) => {
    contentType = ct;
    return fakeSigner()(c, ct);
  };
  const created = { id: "p1", recorded: "r", authorId: "u1", content: { topicId: "t1", type: "Statement", description: "d" }, userSignature: {} };
  const { calls, fetch } = fetcher(json(created));

  const view = await new Client({ baseUrl: BASE, fetch, signer }).createProp({
    topicId: "t1",
    content: { topicId: "t1", type: "Statement", description: "d" },
  });

  assert.equal(contentType, "metacensus.v1.Prop");
  assert.equal(calls[0].url, `${BASE}/metacensus/api/v1/topic/t1/prop`);
  const body = JSON.parse(calls[0].body);
  assert.equal(body.topicId, undefined);
  assert.deepEqual(body.content, { topicId: "t1", type: "Statement", description: "d" });
  assert.ok(body.userSignature);
  assert.ok(body.interpretation);
  assert.deepEqual(view, { id: "p1", recorded: "r", authorId: "u1", topicId: "t1", type: "Statement", description: "d" });
});

test("setVote binds both path ids and signs under Vote", async () => {
  let contentType;
  const signer = async (c, ct) => {
    contentType = ct;
    return fakeSigner()(c, ct);
  };
  const set = { recorded: "r", content: { topicId: "t1", propId: "p1", userId: "u1", position: "Against", explanation: "", citations: [] }, userSignature: {} };
  const { calls, fetch } = fetcher(json(set));

  const view = await new Client({ baseUrl: BASE, fetch, signer }).setVote({ topicId: "t1", propId: "p1", content: set.content });

  assert.equal(contentType, "metacensus.v1.Vote");
  assert.equal(calls[0].url, `${BASE}/metacensus/api/v1/topic/t1/prop/p1/vote`);
  assert.equal("id" in view, false);
  assert.equal(view.position, "Against");
});

test("createPublicationFile sends the bytes in base64 and signs nothing", async () => {
  const file = { publicationVersionId: "v1", sha256: "ab", name: "paper.pdf", id: "f1", recorded: "r", authorId: "u1", seal: {} };
  const { calls, fetch } = fetcher(json(file));

  const view = await new UnsignedClient({ baseUrl: BASE, fetch }).createPublicationFile({
    publicationVersionId: "v1",
    bytes: new TextEncoder().encode("%PDF-1.7"),
    name: "paper.pdf",
  });

  assert.equal(calls[0].url, `${BASE}/metacensus/api/v1/publication-version/v1/file`);
  const body = JSON.parse(calls[0].body);
  assert.equal(body.bytes, "JVBERi0xLjc=");
  assert.equal(body.name, "paper.pdf");
  assert.equal("userSignature" in body, false);
  assert.deepEqual(view, file);
});

test("a route that serves bytes answers its URL and fetches nothing", () => {
  const { calls, fetch } = fetcher();
  const url = new Client({ baseUrl: BASE, fetch }).getPublicationFile({ publicationId: "p/1", publicationFileId: "f1" });

  assert.equal(url, `${BASE}/metacensus/api/v1/publication/p%2F1/file/f1`);
  assert.equal(calls.length, 0);
});

test("a write with no signer throws, naming the fix", async () => {
  const { fetch } = fetcher(json({}));
  await assert.rejects(
    new Client({ baseUrl: BASE, fetch }).createTopic({ content: { name: "N", description: "" } }),
    /needs a signer/,
  );
});

// --- auth: the token lifecycle ------------------------------------------

/** A login's body; the server, not the client, reads the assertion. */
const LOGIN = { assertion: { authenticatorData: "AD", clientDataJson: "CD", signature: "SIG" } };

test("login stores the token, and later requests carry it", async () => {
  const { calls, fetch } = fetcher((url) =>
    url.endsWith("/login") ? json({ token: "TK" }) : json({ id: "t1", content: { name: "", description: "" }, userSignature: {} }),
  );
  const client = new Client({ baseUrl: BASE, fetch });

  const session = await client.login(LOGIN);
  assert.equal(session.token, "TK");
  assert.equal(client.token, "TK");
  assert.equal(calls[0].headers["Authorization"], undefined); // none before login resolves

  await client.getTopic({ topicId: "t1" });
  assert.equal(calls[1].headers["Authorization"], "Bearer TK");
});

test("signUp carries the enrolling key and signature, then stores the token", async () => {
  let signedWith;
  const signer = async (content, contentType) => {
    signedWith = { content, contentType };
    return fakeSigner({ publicKey: "PK" })(content, contentType);
  };
  const { calls, fetch } = fetcher(json({ token: "TK2" }));
  const client = new Client({ baseUrl: BASE, fetch, signer });

  const session = await client.signUp({ content: { name: "Ada" } });

  assert.deepEqual(signedWith, { content: { name: "Ada" }, contentType: "metacensus.v1.User" });
  const body = JSON.parse(calls[0].body);
  assert.deepEqual(body.content, { name: "Ada" });
  assert.equal(body.publicKey, "PK");
  assert.ok(body.userSignature);
  assert.ok(body.interpretation);
  assert.equal(session.token, "TK2");
  assert.equal(client.token, "TK2");
});

test("logout clears the token", async () => {
  const { fetch } = fetcher({ status: 200, body: "" });
  const client = new Client({ baseUrl: BASE, fetch, token: "TK" });
  assert.equal(client.token, "TK");
  await client.logout({});
  assert.equal(client.token, undefined);
});

test("refresh stores the fresh access token, like login", async () => {
  const { calls, fetch } = fetcher(json({ token: "FRESH", expiresIn: 900 }));
  const client = new Client({ baseUrl: BASE, fetch, token: "STALE" });

  const session = await client.refresh({ refreshToken: "" });

  assert.equal(session.token, "FRESH");
  assert.equal(session.expiresIn, 900);
  assert.equal(client.token, "FRESH");
  assert.equal(calls[0].url, `${BASE}/metacensus/api/v1/refresh`);
  assert.equal(calls[0].method, "POST");
});

test("the credentials option rides every fetch, so the refresh cookie is sent", async () => {
  const { calls, fetch } = fetcher(json({ token: "TK", expiresIn: 900 }));
  const client = new Client({ baseUrl: BASE, fetch, credentials: "include" });
  await client.refresh({ refreshToken: "" });
  assert.equal(calls[0].credentials, "include");
});

test("credentials is undefined by default, so a server-side client sends no cookie", async () => {
  const { calls, fetch } = fetcher(json({ token: "TK", expiresIn: 900 }));
  await new Client({ baseUrl: BASE, fetch }).refresh({ refreshToken: "r" });
  assert.equal(calls[0].credentials, undefined);
});

// --- errors, encoding, headers, prefix ----------------------------------

test("a non-2xx throws ApiError carrying status, url and raw body", async () => {
  const { fetch } = fetcher({ status: 404, body: '{"error":"no such topic"}' });
  await assert.rejects(new Client({ baseUrl: BASE, fetch }).getTopic({ topicId: "x" }), (e) => {
    assert.ok(e instanceof ApiError);
    assert.equal(e.status, 404);
    assert.equal(e.body, '{"error":"no such topic"}');
    assert.equal(e.url, `${BASE}/metacensus/api/v1/topic/x`);
    return true;
  });
});

test("a refusal whose body is a Failure carries it decoded, beside the raw body", async () => {
  const body = '{"error":"not a member","code":"not_member"}';
  const { fetch } = fetcher({ status: 403, body });
  await assert.rejects(new Client({ baseUrl: BASE, fetch }).getTopic({ topicId: "x" }), (e) => {
    assert.ok(e instanceof ApiError);
    assert.deepEqual(e.failure, { error: "not a member", code: "not_member" });
    assert.equal(e.body, body);
    return true;
  });
});

test("isFailure matches a refusal by its code alone", () => {
  const e = new ApiError("GET", "u", 409, '{"error":"stale","code":"stale_revision"}');
  assert.equal(isFailure(e, "stale_revision"), true);
  assert.equal(isFailure(e, "finished"), false);
  assert.equal(isFailure(new ApiError("GET", "u", 404, "404 page not found\n"), "not_found"), false);
  assert.equal(isFailure(new Error("stale_revision"), "stale_revision"), false);
});

test("failureCodes holds each code's statuses, a code shared by two statuses under both", () => {
  assert.deepEqual(failureCodes.stale_revision, [409]);
  assert.deepEqual(failureCodes.incomplete, [400, 422]);
});

test("a refusal whose body is not a Failure has no failure and keeps its raw text", async () => {
  for (const body of ["404 page not found\n", "", "null", '{"error":"x"}', '{"error":1,"code":"c"}', "[]"]) {
    const { fetch } = fetcher({ status: 404, body });
    await assert.rejects(new Client({ baseUrl: BASE, fetch }).getTopic({ topicId: "x" }), (e) => {
      assert.ok(e instanceof ApiError);
      assert.equal(e.failure, undefined);
      assert.equal(e.body, body);
      return true;
    });
  }
});

test("a refusal carries the response's headers, and Retry-After as seconds", async () => {
  const cases = [
    [{ "Retry-After": "120" }, 120],
    [{ "Retry-After": new Date(Date.now() + 30_500).toUTCString() }, 30],
    [{ "Retry-After": "soon" }, undefined],
    [{ "Retry-After": "-5" }, undefined],
    [{ "Retry-After": "5.5" }, undefined],
    [{ "Retry-After": "0" }, 0],
    [{ "Retry-After": " 7 " }, 7],
    [{ "Retry-After": new Date(Date.now() - 60_000).toUTCString() }, 0],
    [{}, undefined],
  ];
  for (const [headers, seconds] of cases) {
    const { fetch } = fetcher({ status: 429, body: '{"error":"slow down","code":"rate_limited"}', headers });
    await assert.rejects(new Client({ baseUrl: BASE, fetch }).refresh({ refreshToken: "r" }), (e) => {
      assert.ok(e instanceof ApiError);
      assert.equal(e.headers.get("Retry-After"), headers["Retry-After"]?.trim() ?? null);
      if (headers["Retry-After"]?.includes("GMT") && seconds > 0) assert.ok(e.retryAfter >= seconds && e.retryAfter <= seconds + 1);
      else assert.equal(e.retryAfter, seconds);
      return true;
    });
  }
});

test("a refusal carries the response's request id, and none when it names none", async () => {
  for (const [headers, requestId] of [[{ [requestIdHeader]: "req-1" }, "req-1"], [{}, undefined]]) {
    const { fetch } = fetcher({ status: 500, body: "internal error\n", headers });
    await assert.rejects(new Client({ baseUrl: BASE, fetch }).getTopic({ topicId: "x" }), (e) => {
      assert.equal(e.requestId, requestId);
      return true;
    });
  }
});

test("an ApiError built without headers has empty ones and no retryAfter", () => {
  const e = new ApiError("GET", "u", 500, "");
  assert.equal([...e.headers].length, 0);
  assert.equal(e.retryAfter, undefined);
});

test("path params are percent-encoded per segment", async () => {
  const { calls, fetch } = fetcher(json({ id: "u1", joined: "j" }));
  await new Client({ baseUrl: BASE, fetch }).getMember({ topicId: "a/b c", userId: "ü?#&" });
  assert.equal(calls[0].url, `${BASE}/metacensus/api/v1/topic/a%2Fb%20c/member/%C3%BC%3F%23%26`);
});

test("a query field travels in the query string, and is left out at its zero value", async () => {
  const hit = { publication: { pmid: "1", title: "T" }, paperId: "" };
  const list = { items: [hit], searched: "2026-11-18T00:00:00Z" };
  const { calls, fetch } = fetcher(json(list));
  const client = new UnsignedClient({ baseUrl: BASE, fetch });
  assert.deepEqual(await client.listHits({ topicId: "t1", term: "cannabis[tiab] AND sleep & rest" }), list);
  assert.equal(calls[0].url, `${BASE}/metacensus/api/v1/topic/t1/hit?term=cannabis%5Btiab%5D+AND+sleep+%26+rest`);
  await client.listHits({ topicId: "t1", term: "" });
  assert.equal(calls[1].url, `${BASE}/metacensus/api/v1/topic/t1/hit`);
});

test("an unsigned write sends the request as given and never signs", async () => {
  const identifier = { scheme: "Pmid", value: "1" };
  const pub = { id: "publication:1", identifiers: [identifier] };
  const { calls, fetch } = fetcher(json(pub));
  const got = await new UnsignedClient({ baseUrl: BASE, fetch }).createPublication({ identifier });
  assert.deepEqual(got, pub);
  assert.equal(calls[0].url, `${BASE}/metacensus/api/v1/publication`);
  assert.deepEqual(JSON.parse(calls[0].body), { identifier });
  assert.equal(calls[0].headers["Authorization"], undefined);
});

test("a login through Client authenticates client.unsigned, and a logout drops it", async () => {
  const { calls, fetch } = fetcher((url) => (url.endsWith("/login") || url.endsWith("/logout") ? json({ token: "TK" }) : json({ items: [] })));
  const client = new Client({ baseUrl: BASE, fetch });

  await client.unsigned.listHits({ topicId: "t1", term: "" });
  await client.login(LOGIN);
  await client.unsigned.listHits({ topicId: "t1", term: "" });
  await client.logout({});
  await client.unsigned.listHits({ topicId: "t1", term: "" });

  assert.equal(calls[0].headers["Authorization"], undefined);
  assert.equal(calls[2].headers["Authorization"], "Bearer TK");
  assert.equal(calls[4].headers["Authorization"], undefined);
});

test("client.unsigned follows Client's baseUrl, prefix and credentials", async () => {
  const { calls, fetch } = fetcher(json({ items: [] }));
  await new Client({ baseUrl: BASE, fetch, prefix: "/other", token: "TK" }).unsigned.listHits({ topicId: "t", term: "" });
  assert.equal(calls[0].url, `${BASE}/other/topic/t/hit`);
  assert.equal(calls[0].headers["Authorization"], "Bearer TK");
});

test("a standalone UnsignedClient takes a token", async () => {
  const { calls, fetch } = fetcher(json({ items: [] }));
  await new UnsignedClient({ baseUrl: BASE, fetch, token: "TK" }).listHits({ topicId: "t", term: "" });
  assert.equal(calls[0].headers["Authorization"], "Bearer TK");
});

test("an empty 2xx body becomes {}", async () => {
  const { fetch } = fetcher({ status: 200, body: "" });
  assert.deepEqual(await new Client({ baseUrl: BASE, fetch }).logout({}), {});
});

test("Content-Type is set only when there is a body", async () => {
  const { calls, fetch } = fetcher((url) =>
    url.endsWith("/login") ? json({ token: "TK" }) : json({ id: "t", content: {}, userSignature: {} }),
  );
  const client = new Client({ baseUrl: BASE, fetch });
  await client.login(LOGIN);
  await client.getTopic({ topicId: "t" });
  assert.equal(calls[0].headers["Content-Type"], "application/json"); // POST body
  assert.equal(calls[1].headers["Content-Type"], undefined); // GET, no body
});

test("prefix can be overridden", async () => {
  const { calls, fetch } = fetcher(json({ id: "t", content: {}, userSignature: {} }));
  await new Client({ baseUrl: BASE, fetch, prefix: "/other" }).getTopic({ topicId: "t" });
  assert.equal(calls[0].url, `${BASE}/other/topic/t`);
});

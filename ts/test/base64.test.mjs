// base64.ts uses Uint8Array's own codec where the runtime has it and falls back
// to btoa/atob elsewhere; the two must write and read the same text. These
// delete the native methods to run the fallback in a runtime that has them.
import { test } from "node:test";
import assert from "node:assert/strict";
import { decodeBase64, encodeBase64 } from "../dist/src/base64.js";
import { Client } from "../dist/src/client.js";

// fn may be async: the methods stay deleted until its promise settles.
async function withoutNative(fn) {
  const toBase64 = Object.getOwnPropertyDescriptor(Uint8Array.prototype, "toBase64");
  const fromBase64 = Object.getOwnPropertyDescriptor(Uint8Array, "fromBase64");
  delete Uint8Array.prototype.toBase64;
  delete Uint8Array.fromBase64;
  try {
    return await fn();
  } finally {
    Object.defineProperty(Uint8Array.prototype, "toBase64", toBase64);
    Object.defineProperty(Uint8Array, "fromBase64", fromBase64);
  }
}

// Every byte value, past one fromCharCode chunk, at each padding length.
const samples = [0, 1, 2, 3, 256, 0x8000 + 1].map((n) => Uint8Array.from({ length: n }, (_, i) => (i * 7 + 3) % 256));

test("the fallback encodes as Uint8Array's own codec does", async () => {
  for (const bytes of samples) {
    for (const url of [false, true]) {
      const native = encodeBase64(bytes, url);
      assert.equal(await withoutNative(() => encodeBase64(bytes, url)), native, `${bytes.length} bytes, url ${url}`);
    }
  }
});

test("the fallback decodes what either codec writes", async () => {
  for (const bytes of samples) {
    for (const url of [false, true]) {
      const text = encodeBase64(bytes, url);
      assert.deepEqual(await withoutNative(() => decodeBase64(text, url)), bytes, `${bytes.length} bytes, url ${url}`);
    }
  }
});

test("the fallback refuses what the native codec refuses", async () => {
  for (const [text, url] of [["+/8", true], ["-_8", false], ["QQ=", false], ["QQ=", true]]) {
    assert.throws(() => decodeBase64(text, url), SyntaxError, `native: ${text}, url ${url}`);
    await assert.rejects(withoutNative(() => decodeBase64(text, url)), SyntaxError, `fallback: ${text}, url ${url}`);
  }
});

test("an upload sends its bytes where the runtime has no toBase64", async () => {
  const calls = [];
  const fetch = async (url, init) => {
    calls.push(init.body);
    return { status: 200, text: async () => JSON.stringify({ id: "f1", content: { publicationVersionId: "v1", sha256: "ab" } }) };
  };
  const signer = async () => ({ interpretation: {}, signature: {} });
  const client = new Client({ baseUrl: "https://api.test", fetch, signer });

  await withoutNative(() =>
    client.createPublicationFile({
      publicationVersionId: "v1",
      content: { publicationVersionId: "v1", sha256: "ab" },
      bytes: new TextEncoder().encode("%PDF-1.7"),
    }),
  );

  assert.equal(JSON.parse(calls[0]).bytes, "JVBERi0xLjc=");
});

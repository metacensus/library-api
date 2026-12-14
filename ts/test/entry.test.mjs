// The package entry re-exports every flat `…Record` read the generated client
// declares, so a consumer never reaches into ./src for the type a read returns.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");

test("the entry exports every Record type the client declares", () => {
  const declared = [...read("../src/client.ts").matchAll(/^export type (\w+Record)\b/gm)].map((m) => m[1]);
  assert.ok(declared.length > 0, "the client declares no Record types");
  const entry = read("../index.ts");
  for (const name of declared) {
    assert.match(entry, new RegExp(`\\btype ${name}\\b`), `index.ts does not export ${name}`);
  }
});

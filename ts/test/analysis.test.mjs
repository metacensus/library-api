// go/analysis/testdata/rules.json holds the analysis rules to the same answers
// in both languages; go/analysis/analysis_test.go says what it holds.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { derived, rowsAt, refusal } from "../dist/analysis.js";

const vectors = JSON.parse(readFileSync(new URL("../../go/analysis/testdata/rules.json", import.meta.url), "utf8"));

for (const c of vectors.derived.cases) {
  test(`derived: ${c.name}`, () => {
    assert.equal(derived(vectors.derived.frame, c.entity, c.field), c.derived);
  });
}

// The same rows at another version would hold every key twice.
const { rows } = vectors.refusal;
const byKey = rowsAt(
  [
    { schemaVersion: "1", rows },
    { schemaVersion: "2", rows },
  ],
  "1",
);

for (const c of vectors.refusal.cases) {
  test(`refusal: ${c.name}`, () => {
    assert.equal(refusal(c.selection, byKey, c.key, c.role), c.refusal);
  });
}

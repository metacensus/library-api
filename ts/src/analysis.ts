// The rules by which an AnalysisSelection reads a run's results: which fields
// it calls derived, and which rows its clauses and filters keep. go/analysis is
// the Go twin, and go/analysis/testdata/rules.json holds both to the same
// answers (test/analysis.test.mjs); neither may be edited alone.

import { AnalysisFilter_Operator, type AnalysisFilter, type AnalysisSelection } from "./metacensus/v1/analysis.js";
import type { Result, ResultRow, RunFrame } from "./metacensus/v1/run.js";

/** Whether the frame calls a field of an entity derived, as `AnalysisSelection.includeDerived` defines it. A field the
 *  frame does not hold is not derived. */
export function derived(frame: RunFrame, entity: string, field: string): boolean {
  for (const e of frame.entities) {
    if (e.name !== entity) continue;
    const f = e.fields.find((f) => f.name === field);
    if (f) return f.mode === "computed" || f.mode === "read" || f.computed !== undefined;
  }
  return false;
}

/** One paper's result rows at one schema version, by key; a key held more than once has more than one row. */
export type Rows = Map<string, ResultRow[]>;

/** The rows of a paper's results at a schema version. */
export function rowsAt(results: Result[], version: string): Rows {
  const rows: Rows = new Map();
  for (const r of results) {
    if (r.schemaVersion !== version) continue;
    for (const row of r.rows) rows.set(row.key, [...(rows.get(row.key) ?? []), row]);
  }
  return rows;
}

/** What a study names a row as: the study's own row, or its exposed or comparator arm. */
export type Role = "study" | "exposed" | "comparator";

/** Why the selection does not keep the row of `key` as `role`, and "" when it keeps it. `rows` is `rowsAt` of the key's
 *  paper at the selection's schema version. The outcome and every filter read each role; the exposure reads all but the
 *  comparator, the comparator all but the exposed arm; a clause left unset keeps every row. The reason names a clause
 *  and its field, never a value. */
export function refusal(selection: AnalysisSelection, rows: Rows, key: string, role: Role): string {
  const held = rows.get(key) ?? [];
  if (held.length !== 1) return "the results of the selection's schema version do not hold its key once";
  const row = held[0]!;
  const clauses: [string, AnalysisFilter | undefined][] = [["outcome", selection.outcome]];
  if (role !== "comparator") clauses.push(["exposure", selection.exposure]);
  if (role !== "exposed") clauses.push(["comparator", selection.comparator]);
  for (const f of selection.filters) clauses.push(["filter", f]);
  for (const [name, filter] of clauses) {
    if (!filter) continue;
    const kept = keeps(rows, row, filter);
    if (kept === undefined) {
      return `the ${name} on "${filter.field}" reads a parent key the results of the selection's schema version hold more than once`;
    }
    if (!kept) return `the ${name} on "${filter.field}" does not keep it`;
  }
  return "";
}

/** Whether a filter keeps a row of `rows`, as `AnalysisFilter` defines it; undefined when a parent key on the way up is
 *  held more than once, which no filter keeps. An operator other than `In`, `Unspecified` among them, keeps as `NotIn`
 *  does. */
export function keeps(rows: Rows, row: ResultRow, filter: AnalysisFilter): boolean | undefined {
  const held = values(rows, row, filter.field);
  if (held === undefined) return undefined;
  const hit = held.some((id) => filter.values.includes(id));
  return hit === (filter.operator === AnalysisFilter_Operator.In);
}

/** The term ids a row's cells name for a field, or else those of its nearest ancestor that names one. A `Missing` value,
 *  a pending term and a value that is not a term name none; a term names its id whether or not its vocabulary lists it.
 *  A parent key no row holds ends the climb with no value; undefined when a parent key on the way up is held more than
 *  once. */
function values(rows: Rows, row: ResultRow, field: string): string[] | undefined {
  // The row and its ancestors are no more than the paper's rows and itself.
  for (let i = 0; i <= rows.size; i++) {
    const ids = row.cells
      .filter((c) => c.field === field)
      .flatMap((c) => c.values.map((v) => v.term?.id ?? ""))
      .filter((id) => id !== "");
    if (ids.length > 0 || !row.parentKey) return ids;
    const parent = rows.get(row.parentKey) ?? [];
    if (parent.length > 1) return undefined;
    if (parent.length === 0) return [];
    row = parent[0]!;
  }
  return [];
}

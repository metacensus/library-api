// The rules by which an AnalysisSelection reads a run's results, giving the
// same answers as go/analysis. The runtime is src/analysis.ts.

export { derived, rowsAt, refusal, keeps } from "./src/analysis.js";

export type { Rows, Role } from "./src/analysis.js";

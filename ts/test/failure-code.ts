// `npm run check` compiles this file, so FailureCode stays a closed set: a
// code Failure does not list, compared or passed without an error, fails tsc.
import { isFailure, type ApiError } from "../index.js";

export function branch(e: ApiError): boolean {
  // @ts-expect-error "not_a_code" is no FailureCode, so the comparison has no overlap.
  if (e.failure?.code === "not_a_code") return true;
  return e.failure?.code === "stale_revision" || isFailure(e, "not_member");
}

// @ts-expect-error isFailure takes only a FailureCode.
isFailure(undefined, "not_a_code");

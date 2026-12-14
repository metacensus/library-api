// The authenticated MetaCensus API contract (/metacensus/api/v1): generated
// types, route manifest, and typed Client. Everything under ./src is
// generated; a new .proto file needs a line here.

export * from "./src/metacensus/v1/auth.js";
export * from "./src/metacensus/v1/common.js";
export * from "./src/metacensus/v1/paper.js";
export * from "./src/metacensus/v1/prop.js";
export * from "./src/metacensus/v1/publication.js";
export * from "./src/metacensus/v1/topic.js";
export * from "./src/metacensus/v1/user.js";
export * from "./src/route-manifest.js";

// `export *` can't pick one file's `protobufPackage` or `protobufFileName` over another's.
export { protobufPackage, protobufFileName } from "./src/metacensus/v1/common.js";

// `Client` is batteries-included; the `…Record` types are its flat reads and
// `Signer` its write seam. See ts/README.md.
export {
  Client,
  ApiError,
  type ClientOptions,
  type Signer,
  type TopicRecord,
  type PaperRecord,
  type PropRecord,
  type VoteRecord,
  type UserRecord,
} from "./src/client.js";

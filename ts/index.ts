// The authenticated MetaCensus API contract (/metacensus/api/v1): generated
// types, route manifest, and typed Client. Everything under ./src is
// generated; a new .proto file needs a line here.

export * from "./src/metacensus/v1/analysis.js";
export * from "./src/metacensus/v1/auth.js";
export * from "./src/metacensus/v1/common.js";
export * from "./src/metacensus/v1/device_link.js";
export * from "./src/metacensus/v1/institution.js";
export * from "./src/metacensus/v1/key_request.js";
export * from "./src/metacensus/v1/methodology.js";
export * from "./src/metacensus/v1/paper.js";
export * from "./src/metacensus/v1/paper_filter.js";
export * from "./src/metacensus/v1/prop.js";
export * from "./src/metacensus/v1/protocol.js";
export * from "./src/metacensus/v1/publication.js";
export * from "./src/metacensus/v1/question.js";
export * from "./src/metacensus/v1/run.js";
export * from "./src/metacensus/v1/run_chat.js";
export * from "./src/metacensus/v1/topic.js";
export * from "./src/metacensus/v1/user.js";
export * from "./src/route-manifest.js";
export * from "./src/failure.js";

// Base64 with a fallback where Uint8Array lacks its own codec: the encoding
// uploads and the signing chain use, for a caller that writes bytes itself.
export { encodeBase64, decodeBase64 } from "./src/base64.js";

// `export *` can't pick one file's `protobufPackage` or `protobufFileName` over another's.
export { protobufPackage, protobufFileName } from "./src/metacensus/v1/common.js";

// `Client` is batteries-included and `UnsignedClient` its unsigned records; the
// `…Record` types are the flat reads and `Signer` the write seam. See ts/README.md.
export {
  Client,
  UnsignedClient,
  ApiError,
  isFailure,
  type ClientOptions,
  type UnsignedClientOptions,
  type Signer,
  type TopicRecord,
  type PropRecord,
  type VoteRecord,
  type UserRecord,
  type KeyRecord,
  type KeyRevocationRecord,
  type ProtocolRegistrationRecord,
} from "./src/client.js";

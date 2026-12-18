// The MetaCensus signing chain, producing the same digest as go/signing. See
// ts/README.md, "Signing". The runtime half is src/signing.ts.

export {
  SPEC,
  TYPE_GET,
  TYPE_COUNTERSIGN,
  TYPE_SEAL,
  FLAG_UP,
  FLAG_UV,
  FLAG_BE,
  FLAG_BS,
  canonicalize,
  interpretation,
  signingTime,
  userSigningInput,
  countersignInput,
  userChallenge,
  countersignChallenge,
  authenticatorData,
  assert,
  verifyAssertion,
  verifyUser,
  verifyCountersign,
  participantPolicy,
  institutionPolicy,
  sealPolicy,
  leaf,
  generateKeyPair,
  encodePublicKey,
  decodePublicKey,
  keyId,
  enrolledKey,
  candidateKeys,
} from "./src/signing.js";

export type { ClientData, Policy } from "./src/signing.js";

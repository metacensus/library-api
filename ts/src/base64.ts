// Base64, standard or URL-safe, for the signing chain and the client's uploads.
// Uint8Array's own codec (toBase64/fromBase64) is used where the runtime has
// it; elsewhere, older browsers among them, btoa/atob over byte strings writes
// the same text and reads what it reads.

interface NativeCodec {
  toBase64?: (options?: { alphabet?: "base64" | "base64url"; omitPadding?: boolean }) => string;
}
interface NativeDecoder {
  fromBase64?: (s: string, options?: { alphabet?: "base64" | "base64url" }) => Uint8Array<ArrayBuffer>;
}

// Bytes per String.fromCharCode call: under every engine's argument limit.
const CHUNK = 0x8000;

// encodeBase64 writes bytes as base64; url selects the URL-safe alphabet with
// no padding, as the signing chain writes it.
export function encodeBase64(bytes: Uint8Array, url = false): string {
  const native = (bytes as unknown as NativeCodec).toBase64;
  if (typeof native === "function") {
    return native.call(bytes, url ? { alphabet: "base64url", omitPadding: true } : undefined);
  }
  let binary = "";
  for (let i = 0; i < bytes.length; i += CHUNK) {
    binary += String.fromCharCode(...bytes.subarray(i, i + CHUNK));
  }
  const s = btoa(binary);
  return url ? s.replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "") : s;
}

// decodeBase64 reads base64 in the alphabet url selects, padded or not, and
// refuses what Uint8Array.fromBase64 refuses: the other alphabet's characters
// and padding short of a whole quantum (SyntaxError).
export function decodeBase64(s: string, url = false): Uint8Array<ArrayBuffer> {
  const native = (Uint8Array as unknown as NativeDecoder).fromBase64;
  if (typeof native === "function") {
    return native.call(Uint8Array, s, url ? { alphabet: "base64url" } : undefined);
  }
  if ((url ? /[+/]/ : /[-_]/).test(s) || (s.includes("=") && s.length % 4 !== 0)) {
    throw new SyntaxError("not base64 in the expected alphabet");
  }
  let std = url ? s.replace(/-/g, "+").replace(/_/g, "/") : s;
  std += "=".repeat((4 - (std.length % 4)) % 4);
  const binary = atob(std);
  const out = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) out[i] = binary.charCodeAt(i);
  return out;
}

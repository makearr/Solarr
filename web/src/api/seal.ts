import { x25519 } from "@noble/curves/ed25519.js";
import { hkdf } from "@noble/hashes/hkdf.js";
import { sha256 } from "@noble/hashes/sha2.js";
import { gcm } from "@noble/ciphers/aes.js";

/** A secret sealed for the server (internal/api/auth/transport.go): X25519 with a fresh key per value, HKDF-SHA256,
 *  AES-256-GCM. Pure JavaScript, because WebCrypto is missing on plain-HTTP pages, the very case this is for. */
const SEALED_PREFIX = "encv1:";
const SEAL_INFO = "solarr:transport-seal:v1";

/** sealWith encrypts one value for the server's public key; the ephemeral key and nonce are only fixed by tests. */
export function sealWith(
  serverPublic: Uint8Array,
  plain: string,
  ephemeral: Uint8Array = x25519.utils.randomSecretKey(),
  nonce: Uint8Array = crypto.getRandomValues(new Uint8Array(12)),
): string {
  const shared = x25519.getSharedSecret(ephemeral, serverPublic);
  const key = hkdf(sha256, shared, undefined, new TextEncoder().encode(SEAL_INFO), 32);
  const ciphertext = gcm(key, nonce).encrypt(new TextEncoder().encode(plain));
  return `${SEALED_PREFIX}${base64(x25519.getPublicKey(ephemeral))}:${base64(nonce)}:${base64(ciphertext)}`;
}

const SECRET_NAMES: ReadonlySet<string> = new Set(["password", "api_key", "credential", "credentials", "secret"]);

/** An address that names a user, as a proxy's does: it carries their password. */
const URL_WITH_USER = /^[a-z][a-z0-9+.-]*:\/\/[^/?#\s]*@/i;

/** isSecret tells the values that carry a password, an API key or client credentials, by their field's name or as an address with a user. */
function isSecret(name: string, value: unknown): value is string {
  if (typeof value !== "string" || value === "" || value.startsWith(SEALED_PREFIX)) return false;
  return SECRET_NAMES.has(name) || name.endsWith("_api_key") || URL_WITH_USER.test(value);
}

/** hasSecret says whether a body holds anything to seal, so the key is only fetched for one that does. */
export function hasSecret(value: unknown): boolean {
  if (Array.isArray(value)) return value.some(hasSecret);
  if (typeof value !== "object" || value === null) return false;
  return Object.entries(value).some(([name, item]) => isSecret(name, item) || hasSecret(item));
}

/** sealSecrets returns the value with every non-empty secret field sealed, at any depth. */
export function sealSecrets(value: unknown, seal: (plain: string) => string): unknown {
  if (Array.isArray(value)) return value.map((item) => sealSecrets(item, seal));
  if (typeof value !== "object" || value === null) return value;
  return Object.fromEntries(
    Object.entries(value).map(([name, item]) => [name, isSecret(name, item) ? seal(item) : sealSecrets(item, seal)]),
  );
}

function base64(bytes: Uint8Array): string {
  let binary = "";
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary);
}

export function fromBase64(text: string): Uint8Array {
  return Uint8Array.from(atob(text), (char) => char.charCodeAt(0));
}

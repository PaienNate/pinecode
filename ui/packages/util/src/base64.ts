// The native codecs (Chromium 140, Firefox 133, Safari 18.2) run about 100 times faster than a string round trip. The
// type libraries declare them, but older web browsers lack them, so each is read as possibly missing first.
// Read as booleans: the methods are called on the receiver, so an unbound reference would lose `this`.
const hasNativeEncode = typeof Uint8Array.prototype.toBase64 === "function"
const hasNativeDecode = typeof Uint8Array.fromBase64 === "function"

/** Encodes bytes as standard base64. */
export function bytesToBase64(bytes: Uint8Array) {
  if (hasNativeEncode) return bytes.toBase64()

  const parts: string[] = []

  for (let index = 0; index < bytes.length; index += 0x8000) {
    parts.push(String.fromCharCode(...bytes.subarray(index, index + 0x8000)))
  }

  return btoa(parts.join(""))
}

/** Decodes standard base64 into bytes. */
export function base64ToBytes(value: string) {
  if (hasNativeDecode) return Uint8Array.fromBase64(value)

  const binary = atob(value)
  const bytes = new Uint8Array(binary.length)

  for (let index = 0; index < binary.length; index++) bytes[index] = binary.charCodeAt(index)

  return bytes
}

import { createHash } from "crypto"

// eslint-disable-next-line @typescript-eslint/no-namespace -- a value namespace groups this schema's event definitions under one name
export namespace Hash {
  export function fast(input: string | Buffer): string {
    return createHash("sha1").update(input).digest("hex")
  }

  export function sha256(input: string | Buffer): string {
    return createHash("sha256").update(input).digest("hex")
  }
}

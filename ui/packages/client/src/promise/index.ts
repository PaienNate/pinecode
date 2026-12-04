// Transitional entry point.
//
// Business code still imports this path while the screens adopt the generated
// contract client. Everything it names is ours: the types the heyapi SDK was
// generated with, and the client built on that SDK. Nothing here mirrors the
// OpenCode client this repository used to carry.

export * from "../heyapi/types.gen"
export { OpenCode } from "./client.js"
export { mediaHashFromUri, withMediaRefs, type MediaRequestOptions } from "./media.js"
export type { ClientOptions, RequestOptions } from "./client.js"

export type OpenCodeClient = ReturnType<(typeof import("./client.js"))["make"]>

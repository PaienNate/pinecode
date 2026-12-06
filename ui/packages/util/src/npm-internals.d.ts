// npm does not publish types for these internals. The declarations cover the
// parts `npm-config.ts` uses, so the dynamic imports stay typed.

declare module "@npmcli/config" {
  /** The npm config object: load it, then read `flat`. */
  export default class NpmConfig {
    constructor(options: Record<string, unknown>)
    load(): Promise<void>
    flat: Record<string, unknown>
  }
}

declare module "@npmcli/config/lib/definitions/index.js" {
  const definitions: {
    definitions: unknown
    flatten: unknown
    nerfDarts: unknown
    shorthands: unknown
  }
  export default definitions
}

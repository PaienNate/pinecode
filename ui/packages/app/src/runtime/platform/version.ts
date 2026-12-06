/**
 * The version of the binary that served this page. The server writes it into
 * the document head, so the UI carries no version number of its own: the page
 * and the binary that shipped it cannot disagree. Under `vite dev` no server
 * injects it, and the caller shows its own development label instead.
 */
const VERSION_META = 'meta[name="pinecode-version"]'

export function readBuildVersion(): string | undefined {
  if (typeof document === "undefined") return undefined

  const version = document.querySelector<HTMLMetaElement>(VERSION_META)?.content.trim()

  return version ? version : undefined
}
